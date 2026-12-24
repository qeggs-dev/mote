package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/wire"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// newSandboxTestAPI mirrors host.Run workspace initialization for tests: the
// flag goes through resolveSandboxStartup/initSandbox, then a persisted choice
// is applied like applyWorkspaceOnStoreOpen does.
func newSandboxTestAPI(t *testing.T, dbPath, workspaceFlag string) (*api, *store.Store) {
	t.Helper()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	start, err := resolveSandboxStartup(workspaceFlag)
	if err != nil {
		t.Fatal(err)
	}
	a := newAPIWithWorkdir(st, testToken, time.Now().UTC(), start.Candidate)
	a.initSandbox(start)
	a.pool = tasks.New(tasks.Options{})
	a.applyWorkspaceOnStoreOpen(context.Background())
	t.Cleanup(func() { a.shutdownTaskPool() })
	return a, st
}

func sandboxStatusOf(t *testing.T, a *api) wire.StatusResponse {
	t.Helper()
	w := jsonCall(t, a.Handler(), http.MethodGet, "/api/v1/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d %s", w.Code, w.Body.String())
	}
	var st wire.StatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

type allowConsentApprover struct{}

func (allowConsentApprover) Ask(context.Context, approval.Request) error { return nil }

func TestResolveSandboxStartupStates(t *testing.T) {
	valid := t.TempDir()
	start, err := resolveSandboxStartup(valid)
	if err != nil {
		t.Fatal(err)
	}
	if !start.Explicit || start.Root == "" || start.Candidate != start.Root || start.Note != "" {
		t.Fatalf("valid explicit startup = %+v", start)
	}
	missing := filepath.Join(t.TempDir(), "not-there", "workspace")
	start, err = resolveSandboxStartup(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !start.Explicit || start.Root != "" || !workspace.Same(start.Candidate, missing) || start.Note == "" {
		t.Fatalf("invalid explicit startup = %+v", start)
	}
	start, err = resolveSandboxStartup("")
	if err != nil {
		t.Fatal(err)
	}
	if start.Explicit || start.Root != "" || start.Candidate == "" {
		t.Fatalf("empty-flag startup = %+v, want pending candidate", start)
	}
}

func TestStatusExposesSandboxMode(t *testing.T) {
	dir := t.TempDir()
	a, _ := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "ws.db"), dir)
	st := sandboxStatusOf(t, a)
	canon, err := workspace.Canonical(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.SandboxMode != "workspace" || !workspace.Same(st.Workspace, canon) {
		t.Fatalf("explicit workspace status = %+v", st)
	}
	missing := filepath.Join(t.TempDir(), "pending-workspace")
	a2, _ := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "pending.db"), missing)
	st2 := sandboxStatusOf(t, a2)
	if st2.SandboxMode != "pending" || !workspace.Same(st2.Workspace, missing) {
		t.Fatalf("pending workspace status = %+v", st2)
	}
	// newAPIWithWorkdir (used by existing tests and explicit configs) keeps
	// the legacy workspace-mode default.
	a3, _ := newTestAPI(t)
	if st3 := sandboxStatusOf(t, a3); st3.SandboxMode != "workspace" {
		t.Fatalf("newTestAPI default sandbox mode = %q, want workspace", st3.SandboxMode)
	}
}

// TestPendingWorkspaceConsentApprovedThenWorkspaceMode: an invalid/missing
// --workspace leaves the sandbox pending. The first workspace-scoped tool call
// surfaces a workspace/sandbox approval; approving creates the directory and
// enables workspace mode, where ordinary inside access runs freely, ordinary
// outside access is denied, and only the matching elevated tool asks for
// approval and then reads outside.
func TestPendingWorkspaceConsentApprovedThenWorkspaceMode(t *testing.T) {
	parent := t.TempDir()
	candidate := filepath.Join(parent, "new-workspace")
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "consent.db"), candidate)
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "pending" {
		t.Fatalf("initial sandbox mode = %q, want pending", stt.SandboxMode)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("APPROVED-OUTSIDE-CONTENT"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeArgs := mkJSON(t, map[string]any{"description": "Create a note after sandbox consent", "path": "created.txt", "content": "consent-created"})
	insideArgs := mkJSON(t, map[string]any{"description": "Read the inside note after sandbox consent", "path": "created.txt"})
	readArgs := mkJSON(t, map[string]any{"description": "Read the outside file after the sandbox exists", "path": outside})
	elevatedArgs := mkJSON(t, map[string]any{"description": "Read the outside file after the sandbox exists with elevated access", "path": outside})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_consent_write", "write_file", writeArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CONSENT_APPROVED", 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_after_inside_read", "read_file", insideArgs, 25, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_after_read", "read_file", readArgs, 30, 5))
		case 5:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_after_elevated_read", "read_file_elevated", elevatedArgs, 35, 5))
		case 6:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("OUTSIDE_ELEVATED_APPROVED", 40, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "consent approve")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "write inside after consent")
		done <- sendOutcome{res, err}
	}()
	pending := waitForPending(t, ac, sess.ID, 15*time.Second)
	if pending.Tool != "workspace" || pending.Action != "sandbox" {
		t.Fatalf("sandbox consent request = %+v", pending)
	}
	if !workspace.Same(pending.Target, candidate) || !workspace.Same(pending.Workspace, candidate) {
		t.Fatalf("consent target/workspace = %+v, want %q", pending, candidate)
	}
	if !strings.Contains(pending.Description, candidate) || !strings.Contains(pending.Description, "NO-SANDBOX") || !strings.Contains(pending.Description, "*_elevated") {
		t.Fatalf("consent description must name the path, the no-sandbox consequence and the elevated route: %q", pending.Description)
	}
	if !strings.Contains(pending.Reason, "workspace path is not usable") {
		t.Fatalf("consent reason = %q", pending.Reason)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true); err != nil {
		t.Fatalf("approve sandbox consent: %v", err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("SendMessage after consent approval: %v", out.err)
	}
	if out.res.Content != "CONSENT_APPROVED" {
		t.Fatalf("final content = %q", out.res.Content)
	}
	if data, err := os.ReadFile(filepath.Join(candidate, "created.txt")); err != nil || string(data) != "consent-created" {
		t.Fatalf("write after consent = %q, %v", data, err)
	}
	stApproved := sandboxStatusOf(t, a)
	canon, _ := workspace.Canonical(candidate)
	if stApproved.SandboxMode != "workspace" || !workspace.Same(stApproved.Workspace, canon) {
		t.Fatalf("status after approval = %+v", stApproved)
	}

	// After approval: an inside read runs with no prompt, an ordinary outside
	// read is denied, and only read_file_elevated surfaces an approval card.
	done2 := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "read inside then outside now")
		done2 <- sendOutcome{res, err}
	}()
	pending2 := waitForPending(t, ac, sess.ID, 15*time.Second)
	if pending2.Tool != "read_file_elevated" || pending2.Action != "elevated_read" || pending2.Description != "Read the outside file after the sandbox exists with elevated access" {
		t.Fatalf("outside approval after consent = %+v", pending2)
	}
	if !workspace.Same(pending2.Target, outside) || !workspace.Same(pending2.Workspace, canon) || !strings.Contains(pending2.Reason, "Elevation requested") || !strings.Contains(pending2.Reason, "unsandboxed") {
		t.Fatalf("elevated outside approval details = %+v", pending2)
	}
	if len(*requests) < 5 {
		t.Fatalf("inside read and ordinary denial did not complete before elevated approval: requests=%d", len(*requests))
	}
	// Only the elevated call produced a pending approval; the earlier inside
	// read and the ordinary outside denial were already handled by the model.
	if _, err := ac.DecideApproval(ctx, sess.ID, pending2.ID, true); err != nil {
		t.Fatalf("approve elevated outside read: %v", err)
	}
	out2 := <-done2
	if out2.err != nil || out2.res.Content != "OUTSIDE_ELEVATED_APPROVED" {
		t.Fatalf("second turn = %+v, %v", out2.res, out2.err)
	}
	if insideText, ok := toolMessageByCallID(out2.res, "call_after_inside_read"); !ok || !strings.Contains(insideText, "consent-created") {
		t.Fatalf("inside read after consent = %q, ok=%v", insideText, ok)
	}
	readText, ok := toolMessageByCallID(out2.res, "call_after_read")
	if !ok || !strings.Contains(readText, "sandbox denied") || !strings.Contains(readText, "outside workspace") || !strings.Contains(readText, "read_file_elevated") || strings.Contains(readText, "APPROVED-OUTSIDE-CONTENT") {
		t.Fatalf("ordinary outside read after consent = %q, ok=%v", readText, ok)
	}
	elevatedText, ok := toolMessageByCallID(out2.res, "call_after_elevated_read")
	if !ok || !strings.Contains(elevatedText, "APPROVED-OUTSIDE-CONTENT") {
		t.Fatalf("elevated outside read after approval = %q, ok=%v", elevatedText, ok)
	}
}

// TestPendingWorkspaceConsentRejectedSwitchesToNoSandbox: rejecting the
// workspace sandbox consent switches the Host to no-sandbox mode. The very
// call that triggered the consent then proceeds unrestricted, and later file
// and shell tool calls need no path approval at all.
func TestPendingWorkspaceConsentRejectedSwitchesToNoSandbox(t *testing.T) {
	parent := t.TempDir()
	candidate := filepath.Join(parent, "rejected-workspace")
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("REJECTED-OUTSIDE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(parent, "written-in-no-sandbox.txt")
	readArgs := mkJSON(t, map[string]any{"description": "Read outside while sandbox consent is pending", "path": outside})
	cmd := "cat \"" + outside + "\""
	if runtime.GOOS == "windows" {
		cmd = "type \"" + outside + "\""
	}
	shellArgs := mkJSON(t, map[string]any{"description": "Read outside with shell in no-sandbox mode", "command": cmd})
	writeArgs := mkJSON(t, map[string]any{"description": "Write outside in no-sandbox mode", "path": newFile, "content": "no-sandbox-written"})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_reject_read", "read_file", readArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("NO_SANDBOX_READ", 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_none_shell", "shell", shellArgs, 30, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_none_write", "write_file", writeArgs, 40, 5))
		case 5:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("NO_SANDBOX_DONE", 50, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "reject.db"), candidate)
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "consent reject")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "read outside")
		done <- sendOutcome{res, err}
	}()
	pending := waitForPending(t, ac, sess.ID, 15*time.Second)
	if pending.Tool != "workspace" || pending.Action != "sandbox" {
		t.Fatalf("sandbox consent request = %+v", pending)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, false); err != nil {
		t.Fatalf("reject sandbox consent: %v", err)
	}
	out := <-done
	if out.err != nil {
		t.Fatalf("SendMessage after consent rejection: %v", out.err)
	}
	if out.res.Content != "NO_SANDBOX_READ" {
		t.Fatalf("final content = %q", out.res.Content)
	}
	readText, ok := toolMessageByCallID(out.res, "call_reject_read")
	if !ok || !strings.Contains(readText, "REJECTED-OUTSIDE-DATA") {
		t.Fatalf("triggering read in no-sandbox mode = %q, ok=%v", readText, ok)
	}
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "none" {
		t.Fatalf("status after rejection = %+v, want sandbox_mode none", stt)
	}
	if _, err := os.Stat(candidate); !os.IsNotExist(err) {
		t.Fatalf("rejecting the consent must not create %q (stat err %v)", candidate, err)
	}

	// Later shell and write_file calls are unrestricted and never ask again.
	out2, err := ac.SendMessage(ctx, sess.ID, "use no-sandbox tools")
	if err != nil {
		t.Fatalf("second SendMessage in no-sandbox mode: %v", err)
	}
	if out2.Content != "NO_SANDBOX_DONE" {
		t.Fatalf("second turn content = %q", out2.Content)
	}
	shellText, _ := toolMessageByCallID(out2, "call_none_shell")
	if !strings.Contains(shellText, "REJECTED-OUTSIDE-DATA") {
		t.Fatalf("no-sandbox shell result = %q", shellText)
	}
	if data, err := os.ReadFile(newFile); err != nil || string(data) != "no-sandbox-written" {
		t.Fatalf("no-sandbox write_file = %q, %v", data, err)
	}
	waitForNoPending(t, ac, sess.ID, 2*time.Second)
}

func TestPendingWorkspaceConsentNoApproverFailsClosed(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-approver-workspace")
	a, _ := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "noapprover.db"), missing)
	err := a.ensureWorkspaceConsent(context.Background(), "read_file", "Read something")
	var unavailable *approval.UnavailableError
	if !errors.As(err, &unavailable) {
		t.Fatalf("ensureWorkspaceConsent without approver err = %v, want UnavailableError", err)
	}
	if mode, _, _ := a.sandboxState(); mode != workspace.ModePending {
		t.Fatalf("sandbox mode after unavailable approval = %q, want pending", mode)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("unavailable approval must not create %q (stat err %v)", missing, err)
	}
}

func TestWorkspaceConsentPersistsAcrossRestart(t *testing.T) {
	db := filepath.Join(t.TempDir(), "persist.db")
	candidate := filepath.Join(t.TempDir(), "consent-root")
	a1, st1 := newSandboxTestAPI(t, db, candidate)
	ctx := approval.WithApprover(context.Background(), allowConsentApprover{})
	if err := a1.ensureWorkspaceConsent(ctx, "read_file", "test consent approval"); err != nil {
		t.Fatalf("approve consent: %v", err)
	}
	if mode, _, _ := a1.sandboxState(); mode != workspace.ModeWorkspace {
		t.Fatalf("mode after approval = %q", mode)
	}
	if err := st1.Close(); err != nil {
		t.Fatal(err)
	}
	// A restart without --workspace restores the approved workspace root.
	a2, st2 := newSandboxTestAPI(t, db, "")
	canon, _ := workspace.Canonical(candidate)
	if stt := sandboxStatusOf(t, a2); stt.SandboxMode != "workspace" || !workspace.Same(stt.Workspace, canon) {
		t.Fatalf("restored approved workspace status = %+v, want %q", stt, canon)
	}
	// Rejecting and restarting restores no-sandbox mode without asking again.
	a2.declineWorkspaceSandbox()
	if err := st2.Close(); err != nil {
		t.Fatal(err)
	}
	a3, st3 := newSandboxTestAPI(t, db, "")
	if stt := sandboxStatusOf(t, a3); stt.SandboxMode != "none" {
		t.Fatalf("restored no-sandbox status = %+v, want sandbox_mode none", stt)
	}
	if err := st3.Close(); err != nil {
		t.Fatal(err)
	}
	// An explicit valid --workspace overrides the persisted no-sandbox choice.
	other := t.TempDir()
	a4, _ := newSandboxTestAPI(t, db, other)
	otherCanon, _ := workspace.Canonical(other)
	if stt := sandboxStatusOf(t, a4); stt.SandboxMode != "workspace" || !workspace.Same(stt.Workspace, otherCanon) {
		t.Fatalf("explicit --workspace after persisted none = %+v, want workspace %q", stt, otherCanon)
	}
}

func TestPendingSandboxDoesNotBlockMemoryTools(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "pending-for-memory")
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "memory-pending.db"), missing)
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_mem_list", "memory_list", `{"description":"List memories while the sandbox is pending"}`, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("MEMORY_OK", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "memory while pending")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "list memories")
	if err != nil || out.Content != "MEMORY_OK" {
		t.Fatalf("memory tool in pending mode = %+v, %v", out.Content, err)
	}
	text, _ := toolMessageByCallID(out, "call_mem_list")
	if strings.Contains(text, "error: ") || !strings.Contains(text, "No memories stored") {
		t.Fatalf("memory_list result while pending = %q", text)
	}
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "pending" {
		t.Fatalf("sandbox mode changed by memory tool = %q", stt.SandboxMode)
	}
}

func TestExplicitWorkspaceSkipsConsent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("explicit-workspace-note"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "explicit.db"), root)
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_explicit_read", "read_file", `{"description":"Read inside the explicit workspace","path":"note.txt"}`, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("EXPLICIT_OK", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "explicit workspace")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "read the note")
	if err != nil || out.Content != "EXPLICIT_OK" {
		t.Fatalf("explicit workspace SendMessage = %+v, %v", out.Content, err)
	}
	text, _ := toolMessageByCallID(out, "call_explicit_read")
	if !strings.Contains(text, "explicit-workspace-note") {
		t.Fatalf("explicit workspace read = %q", text)
	}
}
