package host

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// TestPendingElevatedToolRequiresConsentThenElevationApproval pins the chosen
// pending-mode semantics: an elevated call first resolves the normal workspace
// sandbox consent. Approving that consent enables workspace mode and the same
// call still asks a second, explicit elevation approval before it runs.
func TestPendingElevatedToolRequiresConsentThenElevationApproval(t *testing.T) {
	parent := t.TempDir()
	candidate := filepath.Join(parent, "pending-elevated-workspace")
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("PENDING-ELEVATED-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "pending-elevated.db"), candidate)
	args := mkJSON(t, map[string]any{"description": "Read outside with elevated tool while consent is pending", "path": outside})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_pending_elevated", "read_file_elevated", args, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ELEVATED_AFTER_CONSENT", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "pending elevated consent")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "read outside with elevation")
		done <- sendOutcome{res, err}
	}()

	consent := waitForPending(t, ac, sess.ID, 15*time.Second)
	if consent.Tool != "workspace" || consent.Action != "sandbox" || !workspace.Same(consent.Target, candidate) {
		t.Fatalf("pending elevated first approval = %+v, want workspace/sandbox consent", consent)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, consent.ID, true); err != nil {
		t.Fatalf("approve sandbox consent: %v", err)
	}
	// Consent approval alone must not run the elevated call: a second explicit
	// elevation approval is still required.
	elevation := waitForPending(t, ac, sess.ID, 15*time.Second)
	if elevation.Tool != "read_file_elevated" || elevation.Action != "elevated_read" || elevation.Description != "Read outside with elevated tool while consent is pending" || elevation.ID == consent.ID {
		t.Fatalf("second approval after consent = %+v, want elevated read approval", elevation)
	}
	if !workspace.Same(elevation.Target, outside) || !strings.Contains(elevation.Reason, "Elevation requested") || !strings.Contains(elevation.Reason, "unsandboxed") {
		t.Fatalf("elevation request details = %+v", elevation)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, elevation.ID, true); err != nil {
		t.Fatalf("approve elevated read: %v", err)
	}
	out := <-done
	if out.err != nil || out.res.Content != "ELEVATED_AFTER_CONSENT" {
		t.Fatalf("SendMessage after two approvals = %+v, %v", out.res, out.err)
	}
	text, ok := toolMessageByCallID(out.res, "call_pending_elevated")
	if !ok || !strings.Contains(text, "PENDING-ELEVATED-DATA") {
		t.Fatalf("elevated read after consent+approval = %q, ok=%v", text, ok)
	}
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "workspace" {
		t.Fatalf("status after both approvals = %+v, want workspace", stt)
	}
}

// TestPendingElevatedConsentRejectedRunsWithoutSecondApproval: rejecting the
// pending workspace consent switches to no-sandbox mode, so the elevated call
// that triggered it proceeds directly without any second approval.
func TestPendingElevatedConsentRejectedRunsWithoutSecondApproval(t *testing.T) {
	parent := t.TempDir()
	candidate := filepath.Join(parent, "rejected-elevated-workspace")
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("ELEVATED-IN-NO-SANDBOX-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "pending-elevated-reject.db"), candidate)
	args := mkJSON(t, map[string]any{"description": "Read outside with elevated tool before declining consent", "path": outside})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_pending_elevated_none", "read_file_elevated", args, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ELEVATED_IN_NONE", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "pending elevated reject")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "read outside with elevation")
		done <- sendOutcome{res, err}
	}()
	consent := waitForPending(t, ac, sess.ID, 15*time.Second)
	if consent.Tool != "workspace" || consent.Action != "sandbox" {
		t.Fatalf("pending elevated consent = %+v", consent)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, consent.ID, false); err != nil {
		t.Fatalf("reject sandbox consent: %v", err)
	}
	// No second approval is requested after rejecting consent: mode is none.
	var out sendOutcome
	select {
	case out = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("elevated call after rejected consent asked for another approval or hung")
	}
	if out.err != nil || out.res.Content != "ELEVATED_IN_NONE" {
		t.Fatalf("SendMessage after rejected consent = %+v, %v", out.res, out.err)
	}
	text, ok := toolMessageByCallID(out.res, "call_pending_elevated_none")
	if !ok || !strings.Contains(text, "ELEVATED-IN-NO-SANDBOX-DATA") {
		t.Fatalf("elevated read in none mode = %q, ok=%v", text, ok)
	}
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "none" {
		t.Fatalf("status after rejecting consent = %+v, want none", stt)
	}
	waitForNoPending(t, ac, sess.ID, 2*time.Second)
	if _, err := os.Stat(candidate); !os.IsNotExist(err) {
		t.Fatalf("rejecting consent must not create %q (stat err %v)", candidate, err)
	}
}

// TestPendingElevatedToolNoApproverFailsClosed: without an approver the pending
// consent still fails closed for elevated tools and leaves the state pending.
func TestPendingElevatedToolNoApproverFailsClosed(t *testing.T) {
	candidate := filepath.Join(t.TempDir(), "no-approver-elevated")
	a, _ := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "pending-elevated-noapprover.db"), candidate)
	gated := &sandboxGatedRegistry{inner: agent.NewRegistry(), api: a}
	args := mkJSON(t, map[string]any{"description": "Elevated read without approver", "path": filepath.Join(t.TempDir(), "x.txt")})
	_, err := gated.Execute(context.Background(), "read_file_elevated", []byte(args))
	if err == nil || !strings.Contains(err.Error(), "no approver") {
		t.Fatalf("pending elevated without approver err = %v, want unavailable", err)
	}
	if mode, _, _ := a.sandboxState(); mode != workspace.ModePending {
		t.Fatalf("mode after unavailable elevated consent = %q, want pending", mode)
	}
	if _, err := os.Stat(candidate); !os.IsNotExist(err) {
		t.Fatalf("unavailable elevated consent created %q (stat err %v)", candidate, err)
	}
}

// TestInsideShellAfterConsentNeedsNoApproval: after the pending workspace
// consent is approved, ordinary shell commands inside the workspace run with
// no further approval requests at all.
func TestInsideShellAfterConsentNeedsNoApproval(t *testing.T) {
	parent := t.TempDir()
	candidate := filepath.Join(parent, "inside-shell-workspace")
	a, st := newSandboxTestAPI(t, filepath.Join(t.TempDir(), "inside-shell-consent.db"), candidate)
	args := mkJSON(t, map[string]any{"description": "Echo inside the workspace after sandbox consent", "command": "echo inside-after-consent"})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_inside_shell_after_consent", "shell", args, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("INSIDE_SHELL_DONE", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	sess, err := st.CreateSession(context.Background(), "inside shell after consent")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	done := make(chan sendOutcome, 1)
	go func() {
		res, err := ac.SendMessage(ctx, sess.ID, "run an inside command")
		done <- sendOutcome{res, err}
	}()
	consent := waitForPending(t, ac, sess.ID, 15*time.Second)
	if consent.Tool != "workspace" || consent.Action != "sandbox" {
		t.Fatalf("consent on first inside shell = %+v", consent)
	}
	if _, err := ac.DecideApproval(ctx, sess.ID, consent.ID, true); err != nil {
		t.Fatalf("approve sandbox consent: %v", err)
	}
	var out sendOutcome
	select {
	case out = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("inside shell after consent requested another approval or hung")
	}
	if out.err != nil || out.res.Content != "INSIDE_SHELL_DONE" || out.res.ToolCalls != 1 {
		t.Fatalf("inside shell after consent result = %+v, %v", out.res, out.err)
	}
	text, ok := toolMessageByCallID(out.res, "call_inside_shell_after_consent")
	if !ok || !strings.Contains(text, "inside-after-consent") || !strings.Contains(text, "exit_code: 0") || strings.Contains(text, "elevated: true") {
		t.Fatalf("inside shell tool result = %q, ok=%v", text, ok)
	}
	waitForNoPending(t, ac, sess.ID, 2*time.Second)
	if len(*requests) != 2 {
		t.Fatalf("provider requests = %d, want 2 (one main tool step + final)", len(*requests))
	}
	if stt := sandboxStatusOf(t, a); stt.SandboxMode != "workspace" {
		t.Fatalf("sandbox status after consent = %+v, want workspace", stt)
	}
}
