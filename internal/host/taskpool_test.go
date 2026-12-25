package host

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/wire"
)

var taskIDPattern = regexp.MustCompile(`task_id: (task-[0-9]+)`)

func extractTaskID(t *testing.T, content string) string {
	t.Helper()
	m := taskIDPattern.FindStringSubmatch(content)
	if len(m) != 2 {
		t.Fatalf("no task id in tool result: %q", content)
	}
	return m[1]
}

func toolMessageByCallID(res wire.SendMessageResponse, callID string) (string, bool) {
	for _, m := range res.Messages {
		if m.Role == "tool" && m.ToolCallID == callID {
			return m.Content, true
		}
	}
	return "", false
}

func slowEchoCommand() string {
	if runtime.GOOS == "windows" {
		return "Start-Sleep -Seconds 2; Write-Output 'async-done'"
	}
	return "sleep 2; echo async-done"
}

func longSleepCommand() string {
	if runtime.GOOS == "windows" {
		return "Start-Sleep -Seconds 60"
	}
	return "sleep 60"
}

func mkAsyncArgs(t *testing.T, tool string, inner map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"description": "Run " + tool + " in the background",
		"tool":        tool,
		"arguments":   inner,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mkJSON(t *testing.T, v map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestHostAsyncRunShellSurvivesTurnAndWaitTaskNextTurn drives a real Host
// turn that calls async_run(shell) and returns without waiting. The shell task
// must keep running after the SendMessage HTTP response; the next turn waits
// for the returned task id with wait_task and receives the original result.
func TestHostAsyncRunShellSurvivesTurnAndWaitTaskNextTurn(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	sess, err := st.CreateSession(context.Background(), "async across turns")
	if err != nil {
		t.Fatal(err)
	}
	asyncArgs := mkAsyncArgs(t, "shell", map[string]any{
		"description": "Slow echo in the background",
		"command":     slowEchoCommand(),
	})
	waitArgs := ""
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_async", "async_run", asyncArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ASYNC_STARTED", 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_wait", "wait_task", waitArgs, 30, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ASYNC_WAITED", 40, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Turn 1: start the background shell and finish immediately.
	first, err := ac.SendMessage(ctx, sess.ID, "start the slow echo")

	if err != nil {
		t.Fatalf("first SendMessage: %v", err)
	}
	if first.Content != "ASYNC_STARTED" || first.ToolCalls != 1 {
		t.Fatalf("first turn = %+v", first)
	}
	asyncResult, ok := toolMessageByCallID(first, "call_async")
	if !ok || !strings.Contains(asyncResult, "tool: shell") || !strings.Contains(asyncResult, "wait_task") {
		t.Fatalf("async_run result = %q, ok=%v", asyncResult, ok)
	}
	taskID := extractTaskID(t, asyncResult)
	snap, ok := a.pool.Snapshot(taskID)
	if !ok {
		t.Fatalf("task %s missing from the Host pool", taskID)
	}
	if snap.Status.Terminal() {
		t.Fatalf("background shell finished before the turn returned (status %s); the command must outlive the turn", snap.Status)
	}
	if !snap.Background || snap.Tool != "shell" || snap.SessionID != sess.ID || snap.Description != "Slow echo in the background" {
		t.Fatalf("background task snapshot = %+v", snap)
	}

	// Turn 2: wait_task on the task started by the previous (finished) turn.
	waitArgs = mkJSON(t, map[string]any{
		"description":     "Wait for the slow echo started last turn",
		"task_id":         taskID,
		"timeout_seconds": 30,
	})
	second, err := ac.SendMessage(ctx, sess.ID, "wait for the background echo")
	if err != nil {
		t.Fatalf("second SendMessage: %v", err)
	}
	if second.Content != "ASYNC_WAITED" || second.ToolCalls != 1 {
		t.Fatalf("second turn = %+v", second)
	}
	waited, ok := toolMessageByCallID(second, "call_wait")
	if !ok {
		t.Fatalf("no wait_task tool result: %+v", second.Messages)
	}
	for _, want := range []string{"async-done", "status: succeeded", taskID, "Purpose: Slow echo in the background\n"} {
		if !strings.Contains(waited, want) {
			t.Errorf("wait_task result missing %q:\n%s", want, waited)
		}
	}
	if !strings.HasPrefix(waited, "Purpose: Wait for the slow echo started last turn\n") {
		t.Errorf("wait_task result lacks the outer Purpose line: %q", waited)
	}
	final, _ := a.pool.Snapshot(taskID)
	if final.Status != tasks.StatusSucceeded || final.ResultChars == 0 {
		t.Fatalf("final task snapshot = %+v", final)
	}
	// Ordinary foreground calls are recorded as tasks too: one background task
	// and no foreground non-control tool calls in this scenario.
	if snaps := a.pool.Snapshots(); len(snaps) != 1 || snaps[0].ID != taskID {
		t.Fatalf("pool snapshots = %+v", snaps)
	}
}

// TestHostBackgroundTaskApprovalWithinTurnAndAfterTurnEnd covers the two
// approval outcomes for background tasks: while the originating turn is still
// active wait_task keeps its approval gate open; after the turn ended the gate
// is closed, so a later approval attempt fails instead of hanging or bypassing.
func TestHostBackgroundTaskApprovalWithinTurnAndAfterTurnEnd(t *testing.T) {
	parent := t.TempDir()
	outside := filepath.Join(parent, "bg-outside.txt")
	if err := os.WriteFile(outside, []byte("BG-OUTSIDE-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := "cat \"" + outside + "\""
	if runtime.GOOS == "windows" {
		cmd = "type \"" + outside + "\""
	}

	// (a) same-turn approval through wait_task
	t.Run("same turn wait_task keeps approval open", func(t *testing.T) {
		a, st := newTestAPI(t)
		a.workdir = t.TempDir()
		sess, err := st.CreateSession(context.Background(), "bg approval same turn")
		if err != nil {
			t.Fatal(err)
		}
		asyncArgs := mkAsyncArgs(t, "shell_elevated", map[string]any{"description": "Read the outside file in the background", "command": cmd})
		waitArgs := mkJSON(t, map[string]any{"description": "Wait for the approved background shell", "task_id": "task-1", "timeout_seconds": 20})
		provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
			switch n {
			case 1:
				writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bg_async", "async_run", asyncArgs, 10, 5))
			case 2:
				writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bg_wait", "wait_task", waitArgs, 20, 5))
			case 3:
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("BG_APPROVED_OK", 30, 5))
			default:
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
			}
		})
		_, ac := startApprovalHost(t, a)
		configureFakeProvider(t, a, ac, provider.URL)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		done := make(chan sendOutcome, 1)
		go func() {
			res, err := ac.SendMessage(ctx, sess.ID, "background outside read")
			done <- sendOutcome{res, err}
		}()
		pending := waitForPending(t, ac, sess.ID, 20*time.Second)
		if pending.Tool != "shell_elevated" || pending.Action != "elevated_shell" || pending.Description != "Read the outside file in the background" {
			t.Fatalf("pending approval = %+v", pending)
		}
		if _, err := ac.DecideApproval(ctx, sess.ID, pending.ID, true); err != nil {
			t.Fatalf("approve background shell: %v", err)
		}
		out := <-done
		if out.err != nil {
			t.Fatalf("SendMessage: %v", out.err)
		}
		if out.res.Content != "BG_APPROVED_OK" {
			t.Fatalf("final content = %q", out.res.Content)
		}
		waited, ok := toolMessageByCallID(out.res, "call_bg_wait")
		if !ok || !strings.Contains(waited, "BG-OUTSIDE-DATA") || !strings.Contains(waited, "status: succeeded") {
			t.Fatalf("approved background wait result = %q, ok=%v", waited, ok)
		}
	})

	// (b) the turn ends without waiting: the closed gate makes approval fail.
	t.Run("turn end closes the gate and fails the task", func(t *testing.T) {
		a, st := newTestAPI(t)
		a.workdir = t.TempDir()
		sess, err := st.CreateSession(context.Background(), "bg approval after turn")
		if err != nil {
			t.Fatal(err)
		}
		asyncArgs := mkAsyncArgs(t, "shell_elevated", map[string]any{"description": "Read outside without waiting", "command": cmd})
		waitArgs := ""
		provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
			switch n {
			case 1:
				writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bg_orphan", "async_run", asyncArgs, 10, 5))
			case 2:
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("LEFT_WITHOUT_WAITING", 20, 5))
			case 3:
				writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_orphan_wait", "wait_task", waitArgs, 30, 5))
			case 4:
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("SAW_BG_FAILURE", 40, 5))
			default:
				writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
			}
		})
		_, ac := startApprovalHost(t, a)
		configureFakeProvider(t, a, ac, provider.URL)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		first, err := ac.SendMessage(ctx, sess.ID, "start outside read and leave")
		if err != nil {
			t.Fatalf("first SendMessage: %v", err)
		}
		asyncResult, _ := toolMessageByCallID(first, "call_bg_orphan")
		taskID := extractTaskID(t, asyncResult)
		// The task was started while the gate was open; once the turn returns the
		// gate closes and the pending (or future) approval Ask must fail fast.
		deadline := time.Now().Add(10 * time.Second)
		var snap tasks.Snapshot
		for {
			snap, _ = a.pool.Snapshot(taskID)
			if snap.Status.Terminal() {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("background task did not fail after the turn ended: %+v", snap)
			}
			time.Sleep(5 * time.Millisecond)
		}
		if snap.Status != tasks.StatusFailed || !strings.Contains(snap.Error, "gate is closed") {
			t.Fatalf("orphaned background task = %+v, want failed with a closed gate", snap)
		}
		waitArgs = mkJSON(t, map[string]any{"description": "Check the orphaned background task", "task_id": taskID, "timeout_seconds": 10})
		second, err := ac.SendMessage(ctx, sess.ID, "wait for the orphaned task")
		if err != nil {
			t.Fatalf("second SendMessage: %v", err)
		}
		if second.Content != "SAW_BG_FAILURE" {
			t.Fatalf("second turn content = %q", second.Content)
		}
		waited, ok := toolMessageByCallID(second, "call_orphan_wait")
		if !ok || !strings.Contains(waited, "failed") || !strings.Contains(waited, "gate is closed") {
			t.Fatalf("wait_task after orphaned background task = %q, ok=%v", waited, ok)
		}
		// The tool result must be flagged as an error in the session log.
		sawErr := false
		for _, e := range second.Entries {
			if e.Type != "tool/result" {
				continue
			}
			var data struct {
				CallID  string `json:"call_id"`
				IsError bool   `json:"is_error"`
			}
			if json.Unmarshal(e.Data, &data) == nil && data.CallID == "call_orphan_wait" && data.IsError {
				sawErr = true
			}
		}
		if !sawErr {
			t.Error("wait_task result for a failed target was not marked is_error")
		}
	})
}

// TestHostCancelTaskStopsRunningShellAndStatusListWork drives task_status,
// cancel_task, wait_task and task_list through the real tool loop against a
// long-running shell task.
func TestHostCancelTaskStopsRunningShellAndStatusListWork(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	sess, err := st.CreateSession(context.Background(), "cancel task")
	if err != nil {
		t.Fatal(err)
	}
	asyncArgs := mkAsyncArgs(t, "shell", map[string]any{"description": "Sleep for a long time in the background", "command": longSleepCommand()})
	// task-1 is deterministic: the pool is fresh and no earlier non-control task exists.
	statusArgs := mkJSON(t, map[string]any{"description": "Check the sleeping task", "task_id": "task-1"})
	cancelArgs := mkJSON(t, map[string]any{"description": "Cancel the sleeping task", "task_id": "task-1"})
	waitArgs := mkJSON(t, map[string]any{"description": "Wait for cancellation to finish", "task_id": "task-1", "timeout_seconds": 20})
	listArgs := mkJSON(t, map[string]any{"description": "List tasks after cancellation"})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_c_async", "async_run", asyncArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_c_status", "task_status", statusArgs, 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_c_cancel", "cancel_task", cancelArgs, 30, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_c_wait", "wait_task", waitArgs, 40, 5))
		case 5:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_c_list", "task_list", listArgs, 50, 5))
		case 6:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CANCELLED_OK", 60, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "start then cancel a long shell task")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if out.Content != "CANCELLED_OK" {
		t.Fatalf("final content = %q", out.Content)
	}
	statusText, _ := toolMessageByCallID(out, "call_c_status")
	if !strings.Contains(statusText, "status: running") && !strings.Contains(statusText, "status: queued") {
		t.Errorf("task_status while sleeping = %q", statusText)
	}
	cancelText, _ := toolMessageByCallID(out, "call_c_cancel")
	if !strings.Contains(cancelText, "Cancellation requested") && !strings.Contains(cancelText, "Cancelled task") {
		t.Errorf("cancel_task output = %q", cancelText)
	}
	waitedText, _ := toolMessageByCallID(out, "call_c_wait")
	if !strings.Contains(waitedText, "error: task task-1 (shell) was cancelled") {
		t.Errorf("wait_task after cancel = %q", waitedText)
	}
	listText, _ := toolMessageByCallID(out, "call_c_list")
	if !strings.Contains(listText, "task-1") || !strings.Contains(listText, "cancelled") || !strings.Contains(listText, "background") {
		t.Errorf("task_list after cancel = %q", listText)
	}
	snap, _ := a.pool.Snapshot("task-1")
	if snap.Status != tasks.StatusCancelled {
		t.Fatalf("task-1 after cancel = %+v", snap)
	}
}

// TestHostShutdownStorageCancelsBackgroundTasks proves Host shutdown cancels
// queued/running tasks (the API shutdown path calls shutdownStorage).
func TestHostShutdownStorageCancelsBackgroundTasks(t *testing.T) {
	a, _ := newTestAPI(t)
	started := make(chan struct{})
	snap, err := a.pool.Submit(context.Background(), tasks.Request{
		Tool: "hang", Background: true, Description: "blocked background task",
		Run: func(ctx context.Context) (string, error) {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := a.shutdownStorage(); err != nil {
		t.Fatalf("shutdownStorage: %v", err)
	}
	got, _ := a.pool.Snapshot(snap.ID)
	if got.Status != tasks.StatusCancelled {
		t.Fatalf("task after Host shutdown = %+v, want cancelled", got)
	}
}

func TestTaskPoolOptionsFromEnv(t *testing.T) {
	opts, err := taskPoolOptionsFromEnv(func(string) (string, bool) { return "", false })
	if err != nil || opts.MaxConcurrent != 0 || opts.MaxQueued != 0 {
		t.Fatalf("default env options = %+v, %v", opts, err)
	}
	env := map[string]string{"MOTE_TASK_MAX_CONCURRENCY": "3", "MOTE_TASK_MAX_QUEUED": "7"}
	opts, err = taskPoolOptionsFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil || opts.MaxConcurrent != 3 || opts.MaxQueued != 7 {
		t.Fatalf("env options = %+v, %v", opts, err)
	}
	for _, bad := range []string{"0", "-1", "abc", "999"} {
		env["MOTE_TASK_MAX_CONCURRENCY"] = bad
		if _, err := taskPoolOptionsFromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err == nil {
			t.Errorf("invalid concurrency %q accepted", bad)
		}
	}
}

func TestTaskListSessionFilterAndForegroundTasks(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	if err := os.WriteFile(filepath.Join(a.workdir, "note.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(context.Background(), "foreground task record")
	if err != nil {
		t.Fatal(err)
	}
	readArgs := mkJSON(t, map[string]any{"description": "Read the note for the foreground task record", "path": "note.txt"})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_fg_read", "read_file", readArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("FG_DONE", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "read the note")
	if err != nil || out.Content != "FG_DONE" {
		t.Fatalf("SendMessage = %+v, %v", out.Content, err)
	}
	readResult, ok := toolMessageByCallID(out, "call_fg_read")
	if !ok || !strings.Contains(readResult, "hello") || !strings.Contains(readResult, "Purpose: Read the note for the foreground task record") {
		t.Fatalf("foreground read result = %q", readResult)
	}
	snaps := a.pool.Snapshots()
	if len(snaps) != 1 {
		t.Fatalf("expected one foreground task record, got %+v", snaps)
	}
	s := snaps[0]
	if s.Tool != "read_file" || s.Background || s.Status != tasks.StatusSucceeded || s.SessionID != sess.ID || s.Description != "Read the note for the foreground task record" {
		t.Fatalf("foreground task record = %+v", s)
	}
}

// TestHostTaskToolErrorsAreModelVisible checks friendly errors for unknown ids
// and recursive meta-tool targets reach the model as tool errors.
func TestHostTaskToolErrorsAreModelVisible(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	sess, err := st.CreateSession(context.Background(), "task tool errors")
	if err != nil {
		t.Fatal(err)
	}
	recursive := mkJSON(t, map[string]any{
		"description": "Try to recurse into async_run",
		"tool":        "async_run",
		"arguments":   map[string]any{"description": "inner", "tool": "shell", "arguments": map[string]any{"description": "x", "command": "echo x"}},
	})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bad_recursive", "async_run", recursive, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bad_wait", "wait_task", `{"description":"Wait for a missing task","task_id":"task-404"}`, 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ERRORS_SEEN", 30, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "exercise task errors")
	if err != nil || out.Content != "ERRORS_SEEN" {
		t.Fatalf("SendMessage = %+v, %v", out.Content, err)
	}
	rec, _ := toolMessageByCallID(out, "call_bad_recursive")
	if !strings.Contains(rec, "task-control tool") {
		t.Errorf("recursive async_run result = %q", rec)
	}
	wait, _ := toolMessageByCallID(out, "call_bad_wait")
	if !strings.Contains(wait, "unknown task id") {
		t.Errorf("unknown wait_task result = %q", wait)
	}
	if len(a.pool.Snapshots()) != 0 {
		t.Fatalf("rejected task tool calls must not create tasks: %+v", a.pool.Snapshots())
	}
}
