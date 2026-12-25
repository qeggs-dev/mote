package host

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/tasks"
)

// TestHostTitleToolUpdatesCurrentSessionOnly drives a real Host turn through a
// fake OpenAI provider. The model sees and calls the title tool; only the
// session bound by buildAgent is renamed, the edit is persisted with a fresh
// updated_at, and no new session_log event type is introduced.
func TestHostTitleToolUpdatesCurrentSessionOnly(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	bg := context.Background()
	sess, err := st.CreateSession(bg, "Original title")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateSession(bg, "Other session")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	titleArgs := mkJSON(t, map[string]any{
		"description": "Name this conversation after its topic",
		"title":       "  Login bug triage  ",
	})
	provider, requests := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			if names := openAIRequestToolNames(decoded); !requestToolNamesContain(names, "title") {
				t.Errorf("first provider request lacks title tool: %v", names)
			}
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_title", "title", titleArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("TITLE_DONE", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "Let us triage the login bug")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if out.Content != "TITLE_DONE" || out.Steps != 2 || out.ToolCalls != 1 {
		t.Fatalf("turn result = %+v", out)
	}
	const wantTool = "Purpose: Name this conversation after its topic\nSession title updated to: Login bug triage"
	result, ok := toolMessageByCallID(out, "call_title")
	if !ok || result != wantTool {
		t.Fatalf("title tool result = %q, ok=%v; want %q", result, ok, wantTool)
	}
	current, err := st.GetSession(bg, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Title != "Login bug triage" || current.CreatedAt != sess.CreatedAt || current.UpdatedAt == sess.UpdatedAt {
		t.Fatalf("current session after title = %+v, want renamed with refreshed updated_at", current)
	}
	untouched, err := st.GetSession(bg, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Title != "Other session" || untouched.UpdatedAt != other.UpdatedAt {
		t.Fatalf("other session changed: %+v", untouched)
	}
	// The log keeps its existing event types; title only writes a tool/call +
	// tool/result pair plus the surrounding messages.
	wantTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(out.Entries) != len(wantTypes) {
		t.Fatalf("entries = %d, want %d: %+v", len(out.Entries), len(wantTypes), out.Entries)
	}
	for i, want := range wantTypes {
		if out.Entries[i].Type != want {
			t.Errorf("entry %d type = %s, want %s", i, out.Entries[i].Type, want)
		}
	}
	var logged sessionlog.ToolResultData
	if err := sessionlog.DecodeData(out.Entries[3], &logged); err != nil {
		t.Fatal(err)
	}
	if logged.IsError || logged.Content != wantTool || logged.Name != "title" || logged.CallID != "call_title" {
		t.Fatalf("logged title tool result = %+v", logged)
	}
	// Normal tools run as foreground task-pool tasks. The title record is bound
	// to the originating session and succeeded.
	snaps := a.pool.Snapshots()
	if len(snaps) != 1 || snaps[0].Tool != "title" || snaps[0].SessionID != sess.ID || snaps[0].Background || snaps[0].Status != tasks.StatusSucceeded {
		t.Fatalf("foreground title task snapshot = %+v", snaps)
	}
	// The dynamic tool guidance offered to the parent mentions title and its
	// length/single-line limits; the title schema is offered by name.
	if len(*requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(*requests))
	}
	rawRequest, _ := json.Marshal((*requests)[0])
	for _, want := range []string{"concise, recognizable title", "120 characters", "\"title\""} {
		if !strings.Contains(string(rawRequest), want) {
			t.Errorf("first provider request missing title guidance/schema %q", want)
		}
	}
}

// TestHostTitleValidationErrorIsModelVisible checks an invalid title is
// returned as a normal is_error tool result and leaves the stored title alone.
func TestHostTitleValidationErrorIsModelVisible(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	bg := context.Background()
	sess, err := st.CreateSession(bg, "Keep this title")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	badArgs := mkJSON(t, map[string]any{
		"description": "Name this conversation",
		"title":       "   ",
	})
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bad_title", "title", badArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("TITLE_ERROR_VISIBLE", 20, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := ac.SendMessage(ctx, sess.ID, "Try an invalid title")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if out.Content != "TITLE_ERROR_VISIBLE" {
		t.Fatalf("turn content = %q", out.Content)
	}
	result, ok := toolMessageByCallID(out, "call_bad_title")
	if !ok || result != "Purpose: Name this conversation\nerror: title must not be empty" {
		t.Fatalf("title error tool result = %q, ok=%v", result, ok)
	}
	var logged sessionlog.ToolResultData
	if len(out.Entries) != 5 {
		t.Fatalf("entries = %d, want 5: %+v", len(out.Entries), out.Entries)
	}
	if err := sessionlog.DecodeData(out.Entries[3], &logged); err != nil {
		t.Fatal(err)
	}
	if !logged.IsError || logged.Content != result {
		t.Fatalf("logged error tool result = %+v", logged)
	}
	got, err := st.GetSession(bg, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Session log appends refresh updated_at for the turn itself, so only the
	// title is evidence that the rejected call had no effect.
	if got.Title != "Keep this title" {
		t.Fatalf("invalid title changed session: %+v", got)
	}
}

// TestHostAsyncRunTitleSurvivesTurnAndKeepsOriginSession queues a title call
// behind full task-pool slots so it can only run after the originating turn
// has returned. Waiting for it from another session must still rename the
// original session: the tool closure captured that session id at buildAgent.
func TestHostAsyncRunTitleSurvivesTurnAndKeepsOriginSession(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	bg := context.Background()
	sess, err := st.CreateSession(bg, "Async original")
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateSession(bg, "Other untouched")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)

	// Occupy every default concurrency slot so the background title task stays
	// queued until after turn 1 returns.
	release := make(chan struct{})
	started := make(chan struct{}, tasks.DefaultMaxConcurrent)
	var blockerWG sync.WaitGroup
	for i := 0; i < tasks.DefaultMaxConcurrent; i++ {
		blockerWG.Add(1)
		_, err := a.pool.Submit(bg, tasks.Request{
			Tool:        "test_blocker",
			Description: "Hold a task pool slot",
			SessionID:   "test",
			Background:  true,
			Run: func(context.Context) (string, error) {
				defer blockerWG.Done()
				started <- struct{}{}
				<-release
				return "released", nil
			},
		})
		if err != nil {
			blockerWG.Done()
			t.Fatalf("submit blocker %d: %v", i, err)
		}
	}
	for i := 0; i < tasks.DefaultMaxConcurrent; i++ {
		<-started
	}

	asyncArgs := mkAsyncArgs(t, "title", map[string]any{
		"description": "Rename the conversation after its topic",
		"title":       "Async renamed title",
	})
	var waitArgs string
	provider, _ := newFakeProvider(t, func(n int, decoded map[string]any, w http.ResponseWriter) {
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_async_title", "async_run", asyncArgs, 10, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("ASYNC_TITLE_STARTED", 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_wait_title", "wait_task", waitArgs, 30, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("WAITED_TITLE", 40, 5))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	})
	_, ac := startApprovalHost(t, a)
	configureFakeProvider(t, a, ac, provider.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	first, err := ac.SendMessage(ctx, sess.ID, "start a background title change")
	if err != nil {
		t.Fatalf("first SendMessage: %v", err)
	}
	if first.Content != "ASYNC_TITLE_STARTED" || first.ToolCalls != 1 {
		t.Fatalf("first turn = %+v", first)
	}
	asyncResult, ok := toolMessageByCallID(first, "call_async_title")
	if !ok || !strings.Contains(asyncResult, "tool: title") {
		t.Fatalf("async_run title result = %q, ok=%v", asyncResult, ok)
	}
	taskID := extractTaskID(t, asyncResult)
	queued, ok := a.pool.Snapshot(taskID)
	if !ok || queued.Status != tasks.StatusQueued || queued.Tool != "title" || queued.SessionID != sess.ID || !queued.Background {
		t.Fatalf("queued title task snapshot = %+v, ok=%v", queued, ok)
	}
	stillOriginal, err := st.GetSession(bg, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stillOriginal.Title != "Async original" {
		t.Fatalf("queued title ran before slots were released: %+v", stillOriginal)
	}

	// Let the blockers finish after the originating turn is over. The queued
	// title task then runs independently of that turn.
	close(release)
	blockerWG.Wait()

	waitArgs = mkJSON(t, map[string]any{
		"description":     "Wait for the background title change started last turn",
		"task_id":         taskID,
		"timeout_seconds": 30,
	})
	second, err := ac.SendMessage(ctx, other.ID, "wait for the background title")
	if err != nil {
		t.Fatalf("second SendMessage: %v", err)
	}
	if second.Content != "WAITED_TITLE" || second.ToolCalls != 1 {
		t.Fatalf("second turn = %+v", second)
	}
	waited, ok := toolMessageByCallID(second, "call_wait_title")
	if !ok {
		t.Fatalf("missing wait_task result: %+v", second.Messages)
	}
	for _, want := range []string{"Session title updated to: Async renamed title", "status: succeeded", "Purpose: Rename the conversation after its topic"} {
		if !strings.Contains(waited, want) {
			t.Errorf("wait_task title result missing %q:\n%s", want, waited)
		}
	}
	renamed, err := st.GetSession(bg, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "Async renamed title" || renamed.UpdatedAt == sess.UpdatedAt {
		t.Fatalf("origin session after background title = %+v", renamed)
	}
	checkOther, err := st.GetSession(bg, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The waiting turn appends its own log entries (which refresh updated_at),
	// but its title must stay unchanged: the background title task is still
	// bound to the originating session.
	if checkOther.Title != "Other untouched" {
		t.Fatalf("waiting session was renamed instead of the origin: %+v", checkOther)
	}
	done, err := st.GetSession(bg, sess.ID)
	if err != nil || done.Title != renamed.Title {
		t.Fatalf("final origin session = %+v, %v", done, err)
	}
	finalSnap, _ := a.pool.Snapshot(taskID)
	if finalSnap.Status != tasks.StatusSucceeded || finalSnap.SessionID != sess.ID || finalSnap.Tool != "title" {
		t.Fatalf("final title task snapshot = %+v", finalSnap)
	}
}
