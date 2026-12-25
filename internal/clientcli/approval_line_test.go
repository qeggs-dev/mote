package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// approvalLineHost is a minimal fake Host for driving the line-mode approval
// input end to end. A /messages request blocks until scripted approvals are
// decided, letting the CLI poll /approval and read y/yes/n/no from stdin.
type approvalLineHost struct {
	mu            sync.Mutex
	srv           *httptest.Server
	script        []*wire.ApprovalRequest
	pending       *wire.ApprovalRequest
	active        *approvalLineSend
	decisions     []wire.ApprovalDecisionRequest
	sends         int
	polls         int
	getFailures   int
	canceledSends int
	nextSession   int
}

type approvalLineSend struct {
	done  chan struct{}
	queue []*wire.ApprovalRequest
}

func newApprovalLineHost(t *testing.T, script ...*wire.ApprovalRequest) *approvalLineHost {
	t.Helper()
	h := &approvalLineHost{script: script}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *approvalLineHost) decisionLog() []wire.ApprovalDecisionRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]wire.ApprovalDecisionRequest(nil), h.decisions...)
}

func (h *approvalLineHost) stats() (sends, polls, canceled int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sends, h.polls, h.canceledSends
}

func (h *approvalLineHost) serve(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == "/version" && r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
		w.WriteHeader(http.StatusUnauthorized)
		_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "denied"))
		return
	}
	switch {
	case path == "/api/v1/status" && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(wire.StatusResponse{
			Status: "ok", PID: 4242, Version: "0.1.0-test", Protocol: version.Current,
			SchemaVersion: store.SchemaVersion, StartedAt: "2026-01-02T03:04:05Z", Workspace: "D:\\work\\repo",
		})
	case path == "/api/v1/config" && r.Method == http.MethodGet:
		_ = json.NewEncoder(w).Encode(wire.ConfigResponse{Model: "fake-model"})
	case path == "/api/v1/sessions" && r.Method == http.MethodPost:
		var in wire.CreateSessionRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		h.mu.Lock()
		h.nextSession++
		sess := store.Session{ID: fmt.Sprintf("ses_%04d", h.nextSession), Title: in.Title}
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(wire.SessionResponse{Session: sess})
	case strings.HasPrefix(path, "/api/v1/sessions/") && strings.HasSuffix(path, "/messages") && r.Method == http.MethodPost:
		h.handleSend(w, r)
	case strings.HasPrefix(path, "/api/v1/sessions/") && strings.HasSuffix(path, "/approval"):
		h.handleApproval(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h *approvalLineHost) handleSend(w http.ResponseWriter, r *http.Request) {
	var in wire.SendMessageRequest
	_ = json.NewDecoder(r.Body).Decode(&in)
	fs := &approvalLineSend{done: make(chan struct{})}
	h.mu.Lock()
	h.sends++
	fs.queue = append(fs.queue, h.script...)
	h.script = nil
	h.active = fs
	if len(fs.queue) > 0 {
		h.pending = fs.queue[0]
		fs.queue = fs.queue[1:]
	} else {
		h.pending = nil
		close(fs.done)
	}
	h.mu.Unlock()

	select {
	case <-fs.done:
		h.mu.Lock()
		if h.active == fs {
			h.active = nil
		}
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(wire.SendMessageResponse{
			Content: "flow-done: " + in.Text, Steps: 1,
		})
	case <-r.Context().Done():
		h.mu.Lock()
		h.canceledSends++
		if h.active == fs {
			h.active = nil
			h.pending = nil
		}
		h.mu.Unlock()
	}
}

func (h *approvalLineHost) handleApproval(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.mu.Lock()
		h.polls++
		fail := false
		if h.getFailures > 0 {
			h.getFailures--
			fail = true
		}
		var cp *wire.ApprovalRequest
		if h.pending != nil {
			c := *h.pending
			cp = &c
		}
		h.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			_ = failure.WriteJSON(w, failure.New(failure.Internal, "simulated poll failure"))
			return
		}
		_ = json.NewEncoder(w).Encode(wire.ApprovalResponse{Pending: cp})
	case http.MethodPost:
		var in wire.ApprovalDecisionRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		if strings.TrimSpace(in.ID) == "" || in.Approve == nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "id and approve are required"))
			return
		}
		h.mu.Lock()
		if h.active == nil || h.pending == nil {
			h.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			_ = failure.WriteJSON(w, failure.New(failure.Conflict, "no pending approval for this session"))
			return
		}
		if h.pending.ID != in.ID {
			h.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			_ = failure.WriteJSON(w, failure.New(failure.Conflict, "approval id is stale"))
			return
		}
		h.decisions = append(h.decisions, in)
		h.pending = nil
		if len(h.active.queue) > 0 {
			h.pending = h.active.queue[0]
			h.active.queue = h.active.queue[1:]
		} else {
			close(h.active.done)
		}
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(wire.ApprovalDecisionResponse{OK: true, ID: in.ID, Approve: *in.Approve})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func runLineApproval(t *testing.T, h *approvalLineHost, input string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			HostURL: h.srv.URL, Token: "tok", In: strings.NewReader(input),
			Out: &out, Err: &errOut, Mode: CLIModeANSI,
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v\nout=%s\nerr=%s", err, out.String(), errOut.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("line-mode approval flow hung:\nout=%s\nerr=%s", out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}

func TestLineModeApprovalApproveAndReject(t *testing.T) {
	h := newApprovalLineHost(t, approvalFixture("apr-line-1"))
	out, errOut := runLineApproval(t, h, "read the outside note\nmaybe\nYES\n/quit\n")
	for _, want := range []string{
		"=== APPROVAL REQUIRED ===", "Read the external release notes", "read_file",
		"D:\\outside\\notes.txt", "path resolves outside the workspace", "D:\\work\\repo",
		"y/yes", "n/no", "Approved, continuing", "flow-done: read the outside note",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("line approval output missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(errOut, "Invalid input") || !strings.Contains(errOut, "y/yes") {
		t.Errorf("invalid input hint missing from stderr: %q", errOut)
	}
	if strings.Contains(out, "\x1b[") || strings.Contains(errOut, "\x1b[") {
		t.Error("ANSI line mode emitted an escape sequence")
	}
	decisions := h.decisionLog()
	if len(decisions) != 1 || decisions[0].ID != "apr-line-1" || decisions[0].Approve == nil || !*decisions[0].Approve {
		t.Fatalf("decisions = %+v, want one approve for apr-line-1", decisions)
	}
	if sends, polls, _ := h.stats(); sends != 1 || polls == 0 {
		t.Errorf("host stats sends=%d polls=%d", sends, polls)
	}

	h2 := newApprovalLineHost(t, approvalFixture("apr-line-2"))
	out2, _ := runLineApproval(t, h2, "second try\nno\n/quit\n")
	if !strings.Contains(out2, "Rejected, waiting for the Agent") || !strings.Contains(out2, "flow-done: second try") {
		t.Fatalf("reject flow output:\n%s", out2)
	}
	if strings.Contains(out2, "Approved, continuing") {
		t.Error("rejected approval printed the approved notice")
	}
	d2 := h2.decisionLog()
	if len(d2) != 1 || d2[0].Approve == nil || *d2[0].Approve || d2[0].ID != "apr-line-2" {
		t.Fatalf("reject decisions = %+v", d2)
	}
}

func TestLineModeMultipleSerialApprovalsAndPollErrors(t *testing.T) {
	second := approvalFixture("apr-m2")
	second.Description = "Second external action"
	second.Tool = "shell"
	second.Action = "shell"
	second.Target = "dir C:\\Windows"
	h := newApprovalLineHost(t, approvalFixture("apr-m1"), second)
	h.getFailures = 2 // transient poll errors must not freeze the flow
	out, _ := runLineApproval(t, h, "do two things\nN\nyes\n/quit\n")
	for _, want := range []string{"Read the external release notes", "Second external action", "dir C:\\Windows", "Rejected, waiting", "Approved, continuing", "flow-done: do two things"} {
		if !strings.Contains(out, want) {
			t.Errorf("multi approval output missing %q:\n%s", want, out)
		}
	}
	decisions := h.decisionLog()
	if len(decisions) != 2 || *decisions[0].Approve || !*decisions[1].Approve {
		t.Fatalf("multi decisions = %+v, want reject then approve", decisions)
	}
	if _, polls, _ := h.stats(); polls < 3 {
		t.Errorf("polls = %d, want the failed polls retried", polls)
	}
}

func TestLineModeEOFWhileApprovalPendingCancelsWithoutDecision(t *testing.T) {
	h := newApprovalLineHost(t, approvalFixture("apr-eof"))
	out, errOut := runLineApproval(t, h, "only a message\n")
	if strings.Contains(out, "flow-done") {
		t.Error("turn completed without an approval decision")
	}
	if !strings.Contains(errOut, "input closed while an approval was pending") {
		t.Errorf("EOF notice missing from stderr: %q", errOut)
	}
	if decisions := h.decisionLog(); len(decisions) != 0 {
		t.Fatalf("EOF must not post a decision: %+v", decisions)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, _, canceled := h.stats()
		if canceled >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("EOF did not cancel the blocked SendMessage")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLineModeNormalChatWithoutApprovalStillWorks(t *testing.T) {
	h := newApprovalLineHost(t)
	out, errOut := runLineApproval(t, h, "plain message\n/quit\n")
	if !strings.Contains(out, "flow-done: plain message") {
		t.Fatalf("normal line-mode chat output:\n%s\n%s", out, errOut)
	}
	if strings.Contains(out, "APPROVAL REQUIRED") || strings.Contains(out, "需要审批") {
		t.Errorf("normal chat showed an approval prompt:\n%s", out)
	}
	if decisions := h.decisionLog(); len(decisions) != 0 {
		t.Errorf("normal chat posted approval decisions: %+v", decisions)
	}
	if !strings.Contains(out, "workspace: D:\\work\\repo") {
		t.Errorf("startup summary missing workspace:\n%s", out)
	}
	// A second message after an approval-handled turn still works: the script
	// is consumed by the first send and the second needs no approval.
	h2 := newApprovalLineHost(t, approvalFixture("apr-one"))
	out2, _ := runLineApproval(t, h2, "first\ny\nsecond\n/quit\n")
	if !strings.Contains(out2, "flow-done: first") || !strings.Contains(out2, "flow-done: second") {
		t.Fatalf("chat after approval output:\n%s", out2)
	}
}
