package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
	"github.com/qeggs-dev/mote/internal/workspace"
)

func waitForPending(t *testing.T, ac *apiclient.Client, sessionID string, timeout time.Duration) wire.ApprovalRequest {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		resp, err := ac.GetApproval(ctx, sessionID)
		cancel()
		if err == nil && resp.Pending != nil {
			return *resp.Pending
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for pending approval on %s (last err=%v)", sessionID, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitForNoPending(t *testing.T, ac *apiclient.Client, sessionID string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		resp, err := ac.GetApproval(ctx, sessionID)
		cancel()
		if err == nil && resp.Pending == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending approval on %s did not clear (last err=%v)", sessionID, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startApprovalHost starts a real loopback HTTP server for the API and
// configures a fake OpenAI-compatible provider script.
func startApprovalHost(t *testing.T, a *api) (*httptest.Server, *apiclient.Client) {
	t.Helper()
	ts := httptest.NewServer(a.Handler())
	t.Cleanup(ts.Close)
	return ts, apiclient.New(ts.URL, testToken)
}

func configureFakeProvider(t *testing.T, a *api, ac *apiclient.Client, providerURL string) {
	t.Helper()
	_, err := ac.UpdateConfig(context.Background(), wire.ConfigUpdateRequest{
		BaseURL: providerURL + "/v1", Model: "fake-model", APIKey: "sk-test",
	})
	if err != nil {
		t.Fatalf("configure fake provider: %v", err)
	}
}

type sendOutcome struct {
	res wire.SendMessageResponse
	err error
}

func newFakeProvider(t *testing.T, script func(n int, decoded map[string]any, w http.ResponseWriter)) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var mu sync.Mutex
	var requests []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		script(n, decoded, w)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestApprovalEndpointsNoPendingStaleAndDecisionOnce(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	sess, err := st.CreateSession(context.Background(), "approval api")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/sessions/" + sess.ID + "/approval"

	resp := jsonCall(t, h, http.MethodGet, path, nil)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "\"pending\":null") {
		t.Fatalf("GET no turn = %d %s", resp.Code, resp.Body.String())
	}
	if w := jsonCall(t, h, http.MethodGet, "/api/v1/sessions/missing-session/approval", nil); w.Code != http.StatusNotFound {
		t.Fatalf("GET missing session = %d %s", w.Code, w.Body.String())
	}

	// No pending request: 409 CONFLICT is explicit.
	for _, body := range []string{
		"{\"id\":\"apr-1\",\"approve\":true}",
	} {
		w := jsonRequest(t, h, http.MethodPost, path, body)
		if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict || !strings.Contains(w.Body.String(), "no pending approval") {
			t.Fatalf("POST no pending = %d %s", w.Code, w.Body.String())
		}
	}
	// Malformed decisions never resolve anything.
	for _, body := range []string{"{}", "{\"id\":\"apr-1\"}", "{\"approve\":true}", "{\"id\":\"\",\"approve\":true}", "not json"} {
		w := jsonRequest(t, h, http.MethodPost, path, body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST malformed %s = %d %s, want 400", body, w.Code, w.Body.String())
		}
	}
	if w := jsonCall(t, h, http.MethodDelete, path, nil); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("DELETE approval = %d allow=%q", w.Code, w.Header().Get("Allow"))
	}

	// Register a turn directly and make a request pending on its gate.
	turn := a.registerTurn(sess.ID)
	done := make(chan error, 1)
	go func() {
		done <- turn.gate.Ask(context.Background(), approval.Request{
			Tool: "read_file", Description: "Read the external report", Action: "read",
			Target: filepath.Join(t.TempDir(), "x.txt"), Reason: "path resolves outside the workspace",
		})
	}()
	deadline := time.Now().Add(3 * time.Second)
	for turn.gate.Pending() == nil {
		if time.Now().After(deadline) {
			t.Fatal("gate did not publish a pending request")
		}
		time.Sleep(time.Millisecond)
	}
	pending := turn.gate.Pending()

	resp = jsonCall(t, h, http.MethodGet, path, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("GET pending = %d %s", resp.Code, resp.Body.String())
	}
	var got wire.ApprovalResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil || got.Pending == nil {
		t.Fatalf("GET pending body = %s (%v)", resp.Body.String(), err)
	}
	if got.Pending.ID != pending.ID || got.Pending.Tool != "read_file" || got.Pending.Description != "Read the external report" ||
		got.Pending.Action != "read" || got.Pending.Target != pending.Target || got.Pending.Workspace != a.workdir || got.Pending.Reason == "" {
		t.Fatalf("pending DTO = %+v", got.Pending)
	}

	// Stale id: 409 and the pending request stays available.
	w := jsonRequest(t, h, http.MethodPost, path, "{\"id\":\"definitely-stale\",\"approve\":true}")
	if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict || !strings.Contains(w.Body.String(), "stale") {
		t.Fatalf("POST stale = %d %s", w.Code, w.Body.String())
	}
	if turn.gate.Pending() == nil || turn.gate.Pending().ID != pending.ID {
		t.Fatal("stale decision cleared the pending approval")
	}

	// First valid decision wins and unblocks Ask.
	w = jsonRequest(t, h, http.MethodPost, path, "{\"id\":\""+pending.ID+"\",\"approve\":true}")
	if w.Code != http.StatusOK {
		t.Fatalf("POST decision = %d %s", w.Code, w.Body.String())
	}
	var dec wire.ApprovalDecisionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &dec); err != nil || !dec.OK || dec.ID != pending.ID || !dec.Approve {
		t.Fatalf("decision response = %+v (%v)", dec, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Ask after approve = %v", err)
	}
	// Second decision, even with the same id, is 409.
	w = jsonRequest(t, h, http.MethodPost, path, "{\"id\":\""+pending.ID+"\",\"approve\":true}")
	if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict {
		t.Fatalf("second POST = %d %s, want 409", w.Code, w.Body.String())
	}
	resp = jsonCall(t, h, http.MethodGet, path, nil)
	if !strings.Contains(resp.Body.String(), "\"pending\":null") {
		t.Fatalf("GET after decision = %s", resp.Body.String())
	}
	a.unregisterTurn(sess.ID, turn)
}

func TestSendMessageBlocksOnApprovalAndApprovedReadSucceeds(t *testing.T) {
	a, st := newTestAPI(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a.workdir = root
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("OUTSIDE-NOTE-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	argsJSON, _ := json.Marshal(map[string]any{"description": "Read the external release note", "path": outside})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_ext_read", "read_file", string(argsJSON), 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("APPROVED_READ_OK", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "approval read")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "Read the external note")
		done <- sendOutcome{res, err}
	}()

	pending := waitForPending(t, ac, sess.ID, 10*time.Second)
	if pending.Tool != "read_file" || pending.Action != "read" || pending.Description != "Read the external release note" {
		t.Fatalf("pending = %+v", pending)
	}
	if !workspace.Same(pending.Target, outside) {
		t.Fatalf("pending target = %q, want %q", pending.Target, outside)
	}
	if !workspace.Same(pending.Workspace, root) || pending.Reason == "" || pending.ID == "" {
		t.Fatalf("pending workspace/reason/id = %+v", pending)
	}
	// The HTTP send request must still be hanging while approval is pending.
	select {
	case o := <-done:
		t.Fatalf("SendMessage completed before the approval decision: %+v", o)
	default:
	}

	// A stale id is rejected and keeps the pending request alive.
	_, err = ac.DecideApproval(ctx, sess.ID, "stale-id", true)
	if err == nil || failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("stale decision err = %v, want CONFLICT", err)
	}
	still := waitForPending(t, ac, sess.ID, 2*time.Second)
	if still.ID != pending.ID {
		t.Fatalf("stale decision changed pending id: %+v", still)
	}

	dec, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true)
	if err != nil || !dec.OK || !dec.Approve {
		t.Fatalf("approve = %+v, %v", dec, err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("SendMessage after approval: %v", out.err)
	}
	if out.res.Content != "APPROVED_READ_OK" || out.res.ToolCalls != 1 {
		t.Fatalf("SendMessage result = %+v", out.res)
	}
	joined := ""
	for _, m := range out.res.Messages {
		joined += m.Content + "\n"
	}
	if !strings.Contains(joined, "OUTSIDE-NOTE-CONTENT") {
		t.Fatalf("model-visible messages lack the outside file content: %q", joined)
	}
	if len(*requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(*requests))
	}
	// After the turn finishes there is no pending approval and the same id is stale.
	waitForNoPending(t, ac, sess.ID, 2*time.Second)
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true); err == nil || failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("decision after completion = %v, want CONFLICT", err)
	}
}

func TestSendMessageApprovalDeniedBecomesToolErrorModelCanContinue(t *testing.T) {
	a, st := newTestAPI(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a.workdir = root
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	argsJSON, _ := json.Marshal(map[string]any{"description": "Read the external secret file", "path": outside})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_denied_read", "read_file", string(argsJSON), 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("REVISED_PLAN_OK", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "approval deny")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "Try to read outside")
		done <- sendOutcome{res, err}
	}()
	pending := waitForPending(t, ac, sess.ID, 10*time.Second)
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, false); err != nil {
		t.Fatalf("deny: %v", err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("SendMessage after denial: %v", out.err)
	}
	if out.res.Content != "REVISED_PLAN_OK" {
		t.Fatalf("final content = %q, want REVISED_PLAN_OK", out.res.Content)
	}
	foundError := false
	for _, m := range out.res.Messages {
		if m.Role == "tool" && m.ToolCallID == "call_denied_read" {
			if !strings.Contains(m.Content, "approval denied by user") || !strings.Contains(m.Content, "Read the external secret file") || !strings.Contains(m.Content, outside) {
				t.Errorf("denied tool result text = %q", m.Content)
			}
			foundError = true
		}
	}
	if !foundError {
		t.Fatalf("denied tool result not present in messages: %+v", out.res.Messages)
	}
	// The tool result log entry is marked is_error=true.
	var sawErrResult bool
	for _, entry := range out.res.Entries {
		if entry.Type != "tool/result" {
			continue
		}
		var data struct {
			CallID  string `json:"call_id"`
			Name    string `json:"name"`
			Content string `json:"content"`
			IsError bool   `json:"is_error"`
		}
		if err := json.Unmarshal(entry.Data, &data); err == nil && data.CallID == "call_denied_read" {
			sawErrResult = true
			if !data.IsError || !strings.Contains(data.Content, "approval denied") {
				t.Errorf("denied result entry = %+v", data)
			}
		}
	}
	if !sawErrResult {
		t.Error("no tool/result entry for denied call")
	}
	if len(*requests) != 2 {
		t.Fatalf("provider requests = %d, want 2 (model continues after denial)", len(*requests))
	}
}

func TestSendMessageCancelClearsPendingApproval(t *testing.T) {
	a, st := newTestAPI(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a.workdir = root
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("X"), 0o644); err != nil {
		t.Fatal(err)
	}
	argsJSON, _ := json.Marshal(map[string]any{"description": "Read an external path while canceled", "path": outside})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_cancel_read", "read_file", string(argsJSON), 10, 5))
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "approval cancel")
	if err != nil {
		t.Fatal(err)
	}
	sendCtx, cancelSend := context.WithCancel(context.Background())
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(sendCtx, sess.ID, "Read outside then cancel")
		done <- sendOutcome{res, err}
	}()
	pending := waitForPending(t, ac, sess.ID, 10*time.Second)
	cancelSend()
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("canceled SendMessage returned a successful result")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceled SendMessage did not return")
	}
	waitForNoPending(t, ac, sess.ID, 5*time.Second)
	// Once the turn is unregistered, the old id is a 409, not a late decision.
	decCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := ac.DecideApproval(decCtx, sess.ID, pending.ID, true); err == nil || failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("decision after cancel = %v, want CONFLICT", err)
	}
	time.Sleep(50 * time.Millisecond)
	if len(*requests) != 1 {
		t.Fatalf("provider requests after cancel = %d, want 1", len(*requests))
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.currentTurn(sess.ID) != nil {
		if time.Now().After(deadline) {
			t.Fatal("turn was not unregistered after cancellation")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHostShellInsideRunsAndOutsideRequiresApproval(t *testing.T) {
	a, st := newTestAPI(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a.workdir = root
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("SHELL-OUTSIDE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	insideArgs, _ := json.Marshal(map[string]any{"description": "Echo inside the workspace", "command": "echo inside-ok"})
	var outsideCmd string
	if runtime.GOOS == "windows" {
		outsideCmd = `type "` + outside + `"`
	} else {
		outsideCmd = "cat " + outside
	}
	outsideArgs, _ := json.Marshal(map[string]any{"description": "Read an external file with shell", "command": outsideCmd})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_shell_inside", "shell", string(insideArgs), 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_shell_outside", "shell", string(outsideArgs), 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("SHELL_FLOW_DONE", 30, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "shell approval")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "Run the shell checks")
		done <- sendOutcome{res, err}
	}()
	pending := waitForPending(t, ac, sess.ID, 15*time.Second)
	if pending.Tool != "shell" || pending.Action != "shell" || pending.Description != "Read an external file with shell" || pending.Target != outsideCmd {
		t.Fatalf("shell pending = %+v", pending)
	}
	if !strings.Contains(pending.Reason, "outside the workspace") {
		t.Fatalf("shell pending reason = %q", pending.Reason)
	}
	// The inside command already ran without asking: provider got its result and
	// made the next request before we saw this pending approval.
	if len(*requests) < 2 {
		t.Fatalf("inside shell command did not run before the approval: requests=%d", len(*requests))
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true); err != nil {
		t.Fatalf("approve shell: %v", err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("SendMessage: %v", out.err)
	}
	if out.res.Content != "SHELL_FLOW_DONE" || out.res.ToolCalls != 2 {
		t.Fatalf("shell result = %+v", out.res)
	}
	var insideResult, outsideResult string
	for _, m := range out.res.Messages {
		if m.Role != "tool" {
			continue
		}
		switch m.ToolCallID {
		case "call_shell_inside":
			insideResult = m.Content
		case "call_shell_outside":
			outsideResult = m.Content
		}
	}
	if !strings.Contains(insideResult, "inside-ok") || !strings.Contains(insideResult, "exit_code: 0") {
		t.Fatalf("inside shell tool result = %q", insideResult)
	}
	if !strings.Contains(outsideResult, "SHELL-OUTSIDE-DATA") {
		t.Fatalf("outside shell tool result = %q", outsideResult)
	}
}

func TestSubagentApprovalSurfacesOnParentSession(t *testing.T) {
	a, st := newTestAPI(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	a.workdir = root
	outside := filepath.Join(parent, "sub-outside.txt")
	if err := os.WriteFile(outside, []byte("CHILD-OUTSIDE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	parentArgs, _ := json.Marshal(map[string]any{
		"description": "Delegate an external read to a subagent",
		"prompt":      "Read the external note and report its content",
		"name":        "external-reader",
	})
	childArgs, _ := json.Marshal(map[string]any{"description": "Child reads the external note", "path": outside})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_delegate", "subagent", string(parentArgs), 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_child_ext_read", "read_file", string(childArgs), 100, 10))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CHILD_REPORT_OK", 50, 10))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("PARENT_DONE", 30, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "parent with subagent approval")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "Delegate the external read")
		done <- sendOutcome{res, err}
	}()

	pending := waitForPending(t, ac, sess.ID, 15*time.Second)
	if pending.Tool != "read_file" || pending.Description != "Child reads the external note" || !workspace.Same(pending.Target, outside) {
		t.Fatalf("parent-routed child approval = %+v", pending)
	}
	// The child session exists but has no approval endpoint pending state of its own.
	sessions, err := st.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var childID string
	for _, s := range sessions {
		if s.ID != sess.ID {
			childID = s.ID
		}
	}
	if childID == "" {
		t.Fatal("no child session found while subagent approval pending")
	}
	childCtx, cancelChild := context.WithTimeout(context.Background(), 2*time.Second)
	childResp, err := ac.GetApproval(childCtx, childID)
	cancelChild()
	if err != nil || childResp.Pending != nil {
		t.Fatalf("child session approval = %+v, %v; want no pending", childResp, err)
	}
	if _, err := ac.DecideApproval(ctx, childID, pending.ID, true); err == nil || failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("decision on child session = %v, want CONFLICT", err)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true); err != nil {
		t.Fatalf("parent approval decision: %v", err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("parent SendMessage: %v", out.err)
	}
	if out.res.Content != "PARENT_DONE" {
		t.Fatalf("parent final content = %q", out.res.Content)
	}
	// Both sessions recorded the approved read and the child's report.
	parentLog, _ := st.ListLog(context.Background(), sess.ID)
	childLog, _ := st.ListLog(context.Background(), childID)
	parentJSON, _ := json.Marshal(parentLog)
	childJSON, _ := json.Marshal(childLog)
	if !strings.Contains(string(parentJSON), "CHILD_REPORT_OK") || !strings.Contains(string(childJSON), "CHILD-OUTSIDE-DATA") {
		t.Fatalf("parent/child logs missing child read/report: parent=%s child=%s", parentJSON, childJSON)
	}
	waitForNoPending(t, ac, sess.ID, 3*time.Second)
}

func TestStatusReportsCanonicalWorkspace(t *testing.T) {
	db := filepath.Join(t.TempDir(), "ws.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir := t.TempDir()
	resolved, err := workspace.Canonical(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := newAPIWithWorkdir(st, testToken, time.Now().UTC(), dir)
	w := jsonCall(t, a.Handler(), http.MethodGet, "/api/v1/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	var stResp wire.StatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &stResp); err != nil {
		t.Fatal(err)
	}
	if !workspace.Same(stResp.Workspace, resolved) {
		t.Fatalf("status workspace = %q, want %q", stResp.Workspace, resolved)
	}
	if stResp.Workspace == "" {
		t.Fatal("status workspace is empty")
	}
}
