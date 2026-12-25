package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

func openAIRequestToolNames(req map[string]any) []string {
	raw, _ := req["tools"].([]any)
	names := make([]string, 0, len(raw))
	for _, item := range raw {
		tool, _ := item.(map[string]any)
		fn, _ := tool["function"].(map[string]any)
		if name, ok := fn["name"].(string); ok {
			names = append(names, name)
		}
	}
	return names
}

func openAIRequestMessages(req map[string]any) []map[string]any {
	raw, _ := req["messages"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func openAIRequestMessageText(m map[string]any) string {
	s, _ := m["content"].(string)
	return s
}

// withoutContextInjection drops request-scoped <mote-context> messages so
// assertions about the persisted conversation keep their original shape. The
// injection itself is covered by internal/host/context_injection_test.go.
func withoutContextInjection(msgs []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		if m["role"] == "system" && strings.Contains(openAIRequestMessageText(m), "<mote-context ") {
			continue
		}
		out = append(out, m)
	}
	return out
}

func requestToolNamesContain(names []string, want ...string) bool {
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	for _, n := range want {
		if !have[n] {
			return false
		}
	}
	return true
}

func TestHostSubagentRunsFreshChildSessionWithFileToolsOnly(t *testing.T) {
	const (
		parentPrompt    = "PARENT_ONLY_GOAL: ask a subagent to inspect child-note.txt."
		childPrompt     = "Read child-note.txt and report its exact contents."
		childReport     = "CHILD_REPORT: the child read the note successfully."
		parentFinal     = "PARENT_FINAL: delegated reading is complete."
		customSystem    = "SHARED_SYSTEM_PROMPT: be precise."
		noteFileContent = "hello from child file"
	)
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if err := os.WriteFile(filepath.Join(workdir, "child-note.txt"), []byte(noteFileContent), 0o644); err != nil {
		t.Fatal(err)
	}
	parentSystem := customSystem
	childSystem := parentSystem + "\n\n" + subagentRolePrompt
	parentToolArgs, err := json.Marshal(map[string]any{
		"description": "Delegate reading child-note.txt to a fresh subagent",
		"prompt":      childPrompt,
		"name":        "note-reader",
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("provider request JSON: %v", err)
		}
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()

		msgs := openAIRequestMessages(decoded)
		rawMessages, _ := json.Marshal(msgs)
		names := openAIRequestToolNames(decoded)
		switch n {
		case 1: // parent, before delegation
			base := withoutContextInjection(msgs)
			if len(base) != 2 || base[0]["role"] != "system" || base[0]["content"] != parentSystem || base[1]["role"] != "user" || base[1]["content"] != parentPrompt {
				t.Errorf("parent first request = %+v", msgs)
			}
			if len(names) != 26 || !requestToolNamesContain(names, "list_dir", "read_file", "write_file", "edit_file", "shell", "subagent", "title", "read_shell_log", "glob", "grep", "memory_write", "memory_search", "memory_read", "memory_list", "async_run", "wait_task", "task_status", "task_list", "cancel_task", "list_dir_elevated", "read_file_elevated", "write_file_elevated", "edit_file_elevated", "glob_elevated", "grep_elevated", "shell_elevated") {
				t.Errorf("parent tools = %v, want all 26 host tools", names)
			}
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_parent_delegate", "subagent", string(parentToolArgs), 10, 5))
		case 2: // child, fresh context
			base := withoutContextInjection(msgs)
			if len(base) != 2 || base[0]["role"] != "system" || base[0]["content"] != childSystem || base[1]["role"] != "user" || base[1]["content"] != childPrompt {
				t.Errorf("child first request = %+v", msgs)
			}
			if len(names) != 4 || !requestToolNamesContain(names, "list_dir", "read_file", "write_file", "edit_file") || requestToolNamesContain(names, "subagent") || requestToolNamesContain(names, "title") || requestToolNamesContain(names, "read_file_elevated") {
				t.Errorf("child tools = %v, want exactly four file tools and no subagent/title", names)
			}
			for _, forbidden := range []string{parentPrompt, "call_parent_delegate", "PARENT_ONLY_GOAL"} {
				if strings.Contains(string(rawMessages), forbidden) {
					t.Errorf("child context leaked parent text %q: %s", forbidden, rawMessages)
				}
			}
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_child_read", "read_file", `{"description":"Read the child note file","path":"child-note.txt"}`, 1000, 10))
		case 3: // child, after file tool result
			if len(names) != 4 || requestToolNamesContain(names, "subagent") || requestToolNamesContain(names, "title") {
				t.Errorf("child second request tools = %v, want four file tools only (no title)", names)
			}
			base := withoutContextInjection(msgs)
			if len(base) != 4 || base[3]["role"] != "tool" || base[3]["tool_call_id"] != "call_child_read" {
				t.Errorf("child second request messages = %+v", msgs)
			}
			last := openAIRequestMessageText(base[len(base)-1])
			if !strings.HasPrefix(last, "Purpose: Read the child note file\n") || !strings.Contains(last, noteFileContent) {
				t.Errorf("child file tool result = %q, want Purpose + note content", last)
			}
			for _, forbidden := range []string{parentPrompt, "call_parent_delegate", "PARENT_ONLY_GOAL"} {
				if strings.Contains(string(rawMessages), forbidden) {
					t.Errorf("child context leaked parent text after tool result %q: %s", forbidden, rawMessages)
				}
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse(childReport, 2000, 20))
		case 4: // parent, after subagent tool result
			base := withoutContextInjection(msgs)
			if len(base) != 4 || len(names) != 26 || !requestToolNamesContain(names, "subagent") {
				t.Errorf("parent second request = %d msgs, tools=%v", len(base), names)
			}
			if len(base) == 4 {
				last := base[3]
				text := openAIRequestMessageText(last)
				if last["role"] != "tool" || last["tool_call_id"] != "call_parent_delegate" || !strings.HasPrefix(text, "Purpose: Delegate reading child-note.txt to a fresh subagent\n") || !strings.Contains(text, "Subagent session: ses_") || !strings.Contains(text, childReport) {
					t.Errorf("parent subagent tool result = %+v, want Purpose + child session id + report", last)
				}
			}
			for _, forbidden := range []string{noteFileContent, "call_child_read", "Read the child note file"} {
				if strings.Contains(string(rawMessages), forbidden) {
					t.Errorf("parent context directly contains child internals %q: %s", forbidden, rawMessages)
				}
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse(parentFinal, 30, 5))
		default:
			t.Errorf("unexpected provider request %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()

	h := a.Handler()
	systemPrompt := customSystem
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "sk-test", SystemPrompt: &systemPrompt,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "parent task"})
	var parentSession wire.SessionResponse
	if err := json.Unmarshal(created.Body.Bytes(), &parentSession); err != nil {
		t.Fatal(err)
	}
	parentID := parentSession.Session.ID
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+parentID+"/messages", wire.SendMessageRequest{Text: parentPrompt})
	if w.Code != http.StatusOK {
		t.Fatalf("parent send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != parentFinal || res.Steps != 2 || res.ToolCalls != 1 || res.Compactions != 0 {
		t.Fatalf("parent result = %+v, want final, 2 steps, 1 tool, 0 compactions", res)
	}
	if res.Usage.PromptTokens != 40 || res.Usage.CompletionTokens != 10 || res.Usage.TotalTokens != 50 {
		t.Fatalf("parent usage = %+v, want only parent calls (40/10/50; child usage excluded)", res.Usage)
	}

	ctx := context.Background()
	sessions, err := st.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("sessions = %+v, want parent and child", sessions)
	}
	var childID, childTitle string
	for _, s := range sessions {
		if s.ID != parentID {
			childID, childTitle = s.ID, s.Title
		}
	}
	if childID == "" || childTitle != "Subagent: note-reader" {
		t.Fatalf("child session = id %q title %q, want normal session titled Subagent: note-reader", childID, childTitle)
	}
	if len(res.Messages) != 4 || res.Messages[0].Role != "user" || res.Messages[1].Role != "assistant" || res.Messages[2].Role != "tool" || res.Messages[3].Role != "assistant" {
		t.Fatalf("parent messages = %+v", res.Messages)
	}
	parentToolResult := res.Messages[2].Content
	if res.Messages[2].ToolCallID != "call_parent_delegate" || res.Messages[2].Name != "subagent" || !strings.HasPrefix(parentToolResult, "Purpose: Delegate reading child-note.txt to a fresh subagent\n") {
		t.Errorf("parent model-visible subagent tool result = %+v", res.Messages[2])
	}
	if !strings.Contains(parentToolResult, "Subagent session: "+childID) || !strings.Contains(parentToolResult, childReport) {
		t.Errorf("parent tool result lacks child session id/report: %q", parentToolResult)
	}
	if res.Messages[3].Content != parentFinal {
		t.Errorf("parent final message = %+v", res.Messages[3])
	}
	wantParentTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(res.Entries) != len(wantParentTypes) {
		t.Fatalf("parent entries = %d, want %d", len(res.Entries), len(wantParentTypes))
	}
	for i, typ := range wantParentTypes {
		if res.Entries[i].Type != typ {
			t.Errorf("parent entry %d type = %s, want %s", i, res.Entries[i].Type, typ)
		}
	}
	var parentCall sessionlog.ToolCallData
	if err := sessionlog.DecodeData(res.Entries[2], &parentCall); err != nil || parentCall.Name != "subagent" {
		t.Fatalf("parent tool/call = %+v, %v; want subagent", parentCall, err)
	}

	childLog, err := st.ListLog(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}
	wantChildTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(childLog) != len(wantChildTypes) {
		t.Fatalf("child log entries = %d, want %d: %+v", len(childLog), len(wantChildTypes), childLog)
	}
	for i, typ := range wantChildTypes {
		if childLog[i].Type != typ {
			t.Errorf("child entry %d type = %s, want %s", i, childLog[i].Type, typ)
		}
	}
	var childUser sessionlog.UserMessageData
	if err := sessionlog.DecodeData(childLog[0], &childUser); err != nil || childUser.Text != childPrompt {
		t.Fatalf("child user message = %+v, %v; want delegation prompt only", childUser, err)
	}
	var childCall sessionlog.ToolCallData
	if err := sessionlog.DecodeData(childLog[2], &childCall); err != nil || childCall.Name != "read_file" {
		t.Fatalf("child tool/call = %+v, %v; want read_file", childCall, err)
	}
	var childResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(childLog[3], &childResult); err != nil || !strings.Contains(childResult.Content, noteFileContent) || !strings.HasPrefix(childResult.Content, "Purpose: Read the child note file\n") {
		t.Fatalf("child read_file result = %+v, %v", childResult, err)
	}
	var childFinal sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(childLog[4], &childFinal); err != nil || childFinal.Content != childReport {
		t.Fatalf("child final assistant = %+v, %v", childFinal, err)
	}
	childRaw, _ := json.Marshal(childLog)
	if strings.Contains(string(childRaw), parentPrompt) || strings.Contains(string(childRaw), "PARENT_ONLY_GOAL") || strings.Contains(string(childRaw), "call_parent_delegate") {
		t.Errorf("child log contains parent context: %s", childRaw)
	}
	parentRaw, _ := json.Marshal(res.Entries)
	if strings.Contains(string(parentRaw), noteFileContent) || strings.Contains(string(parentRaw), "call_child_read") {
		t.Errorf("parent log contains child internal file call/result: %s", parentRaw)
	}

	// Both sessions are ordinary rows in /api/v1/sessions and the child log is
	// readable through normal message history methods.
	lst := jsonCall(t, h, http.MethodGet, "/api/v1/sessions", nil)
	if lst.Code != http.StatusOK {
		t.Fatalf("list sessions = %d %s", lst.Code, lst.Body.String())
	}
	var list wire.SessionListResponse
	if err := json.Unmarshal(lst.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, s := range list.Sessions {
		seen[s.ID] = s.Title
	}
	if seen[parentID] != "parent task" || seen[childID] != "Subagent: note-reader" {
		t.Fatalf("GET /sessions = %+v", list.Sessions)
	}
	getChild := jsonCall(t, h, http.MethodGet, "/api/v1/sessions/"+childID+"/messages", nil)
	if getChild.Code != http.StatusOK {
		t.Fatalf("get child messages = %d %s", getChild.Code, getChild.Body.String())
	}
	var childHistory wire.MessageListResponse
	if err := json.Unmarshal(getChild.Body.Bytes(), &childHistory); err != nil {
		t.Fatal(err)
	}
	if len(childHistory.Messages) != 4 || len(childHistory.Entries) != 5 || childHistory.Session.Title != "Subagent: note-reader" {
		t.Fatalf("child history = %d messages, %d entries, title %q", len(childHistory.Messages), len(childHistory.Entries), childHistory.Session.Title)
	}
	mu.Lock()
	if len(requests) != 4 {
		t.Errorf("provider requests = %d, want 4 (parent, child, child tool result, parent)", len(requests))
	}
	mu.Unlock()
}

func TestHostSubagentFailureBecomesToolErrorAndParentRecovers(t *testing.T) {
	a, st := newTestAPI(t)
	a.workdir = t.TempDir()
	const parentPrompt = "Try delegating then recover."
	args, _ := json.Marshal(map[string]any{
		"description": "Delegate a task that will fail in the child",
		"prompt":      "CHILD_FAIL_TASK: do something hard",
		"name":        "failing-child",
	})
	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_bad_delegate", "subagent", string(args), 7, 3))
		case 2:
			// The child's first provider call fails. No parent HTTP or turn lock
			// is involved in reaching it.
			http.Error(w, `{"error":{"message":"child backend unavailable"}}`, http.StatusInternalServerError)
		case 3:
			msgs := openAIRequestMessages(decoded)
			if len(msgs) < 1 {
				t.Errorf("parent recovery request has no messages")
				break
			}
			last := msgs[len(msgs)-1]
			text := openAIRequestMessageText(last)
			if last["role"] != "tool" || last["tool_call_id"] != "call_bad_delegate" {
				t.Errorf("parent recovery last message = %+v, want tool error for subagent", last)
			}
			if !strings.HasPrefix(text, "Purpose: Delegate a task that will fail in the child\n") || !strings.Contains(text, "error: ") || !strings.Contains(text, "subagent session ses_") {
				t.Errorf("parent-visible subagent failure = %q, want Purpose + error + child session id", text)
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("PARENT_RECOVERED", 20, 4))
		default:
			t.Errorf("unexpected provider call %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "m", APIKey: "k"}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "parent recovery"})
	var parent wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &parent)
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+parent.Session.ID+"/messages", wire.SendMessageRequest{Text: parentPrompt})
	if w.Code != http.StatusOK {
		t.Fatalf("parent send after child failure = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "PARENT_RECOVERED" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("parent recovery result = %+v", res)
	}
	if len(res.Entries) != 5 || res.Entries[3].Type != sessionlog.TypeToolResult {
		t.Fatalf("parent entries after child failure = %+v", res.Entries)
	}
	var toolResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(res.Entries[3], &toolResult); err != nil {
		t.Fatal(err)
	}
	if !toolResult.IsError || !strings.HasPrefix(toolResult.Content, "Purpose: Delegate a task that will fail in the child\n") || !strings.Contains(toolResult.Content, "error: ") || !strings.Contains(toolResult.Content, "subagent session ses_") {
		t.Fatalf("logged subagent tool error = %+v", toolResult)
	}
	sessions, err := st.ListSessions(context.Background())
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions after failed child = %+v, %v; want parent + failed child record", sessions, err)
	}
	var childID string
	for _, s := range sessions {
		if s.ID != parent.Session.ID {
			childID = s.ID
		}
	}
	if childID == "" || !strings.Contains(toolResult.Content, childID) {
		t.Fatalf("child session %q not reflected in error result %q", childID, toolResult.Content)
	}
	childLog, err := st.ListLog(context.Background(), childID)
	if err != nil || len(childLog) != 1 || childLog[0].Type != sessionlog.TypeUser {
		t.Fatalf("failed child log = %+v, %v; want the persisted user task", childLog, err)
	}
}

func TestHostSubagentInheritsCompactionBudget(t *testing.T) {
	t.Setenv(envContextLimitTokens, "30000")
	t.Setenv(envCompactAfterTokens, "16000")
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if err := os.WriteFile(filepath.Join(workdir, "child-note.txt"), []byte("compaction note"), 0o644); err != nil {
		t.Fatal(err)
	}
	parentArgs, _ := json.Marshal(map[string]any{
		"description": "Delegate a long child task that needs compaction",
		"prompt":      "Read child-note.txt completely, then summarize it.",
		"name":        "compacting-child",
	})
	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		names := openAIRequestToolNames(decoded)
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_parent_compacting_child", "subagent", string(parentArgs), 15, 5))
		case 2:
			if len(names) != 4 || requestToolNamesContain(names, "subagent") || requestToolNamesContain(names, "title") {
				t.Errorf("child first request tools = %v, want file tools only (no title)", names)
			}
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_child_compact_read", "read_file", `{"description":"Read child-note.txt before compaction","path":"child-note.txt"}`, 18000, 10))
		case 3:
			if len(names) != 0 {
				t.Errorf("child summary request tools = %v, want none", names)
			}
			msgs := openAIRequestMessages(decoded)
			if len(msgs) != 2 || msgs[0]["role"] != "system" || !strings.Contains(openAIRequestMessageText(msgs[0]), "continuation brief") {
				t.Errorf("child summary request messages = %+v", msgs)
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CHILD_BRIEF: note read; report pending", 800, 100))
		case 4:
			if len(names) != 0 {
				t.Errorf("child ack request tools = %v, want none", names)
			}
			msgs := openAIRequestMessages(decoded)
			if len(msgs) != 2 || msgs[1]["role"] != "user" || !strings.Contains(openAIRequestMessageText(msgs[1]), "CHILD_BRIEF: note read; report pending") || !strings.Contains(openAIRequestMessageText(msgs[1]), "Got It") {
				t.Errorf("child ack request messages = %+v", msgs)
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("Got It", 10, 2))
		case 5:
			msgs := openAIRequestMessages(decoded)
			base := withoutContextInjection(msgs)
			if len(names) != 4 || len(base) != 4 || base[1]["role"] != "user" || !strings.Contains(openAIRequestMessageText(base[1]), "CHILD_BRIEF: note read; report pending") || base[2]["role"] != "assistant" || base[2]["content"] != "Got It" || base[3]["role"] != "user" || base[3]["content"] != sessionlog.CompactionContinueMessage {
				t.Errorf("child post-compaction request = %d tools, %+v; want files only + child summary handshake", len(names), msgs)
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CHILD_FINAL", 50, 10))
		case 6:
			if len(names) != 26 || !requestToolNamesContain(names, "subagent") {
				t.Errorf("parent second request tools = %v, want subagent again", names)
			}
			msgs := openAIRequestMessages(decoded)
			if len(msgs) < 1 || !strings.Contains(openAIRequestMessageText(msgs[len(msgs)-1]), "CHILD_FINAL") {
				t.Errorf("parent second request did not receive child final report: %+v", msgs)
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("PARENT_DONE", 30, 5))
		default:
			t.Errorf("unexpected provider request %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()
	h := a.Handler()
	keepZero := 0
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "sk-test", KeepRecentMessages: &keepZero}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "parent compaction inheritance"})
	var parent wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &parent)
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+parent.Session.ID+"/messages", wire.SendMessageRequest{Text: "delegate a task whose child will compact"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "PARENT_DONE" || res.Compactions != 0 || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("parent result = %+v, want parent success and no parent compaction", res)
	}
	if res.Usage.PromptTokens != 45 || res.Usage.CompletionTokens != 10 || res.Usage.TotalTokens != 55 {
		t.Fatalf("parent usage = %+v, want only parent calls (45/10/55), excluding child compaction and calls", res.Usage)
	}
	if len(res.Entries) != 5 {
		t.Fatalf("parent entries = %d, want 5 with no compaction boundary", len(res.Entries))
	}
	for _, e := range res.Entries {
		if e.Type == sessionlog.TypeSystem {
			t.Fatalf("parent log unexpectedly has system compaction boundary: %+v", e)
		}
	}
	sessions, err := st.ListSessions(context.Background())
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	var childID string
	for _, s := range sessions {
		if s.ID != parent.Session.ID {
			childID = s.ID
		}
	}
	if childID == "" {
		t.Fatal("child session not found")
	}
	childLog, err := st.ListLog(context.Background(), childID)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeSystem, sessionlog.TypeAssistant}
	if len(childLog) != len(wantTypes) {
		t.Fatalf("child log entries = %d, want %d: %+v", len(childLog), len(wantTypes), childLog)
	}
	for i, typ := range wantTypes {
		if childLog[i].Type != typ {
			t.Errorf("child entry %d type = %s, want %s", i, childLog[i].Type, typ)
		}
	}
	var boundary sessionlog.SystemMessageData
	if err := sessionlog.DecodeData(childLog[4], &boundary); err != nil {
		t.Fatal(err)
	}
	if !boundary.Compaction || boundary.TriggerTokens != 16000 || boundary.Text != "CHILD_BRIEF: note read; report pending" || boundary.Ack != "Got It" || boundary.ContinueMessage != sessionlog.CompactionContinueMessage {
		t.Fatalf("child compaction boundary = %+v", boundary)
	}
	childMessages, err := st.ListModelMessages(context.Background(), childID)
	if err != nil || len(childMessages) != 4 || childMessages[0].Role != "user" || !strings.Contains(childMessages[0].Content, "CHILD_BRIEF: note read; report pending") || childMessages[1].Role != "assistant" || childMessages[1].Content != "Got It" || childMessages[2].Role != "user" || childMessages[2].Content != sessionlog.CompactionContinueMessage || childMessages[3].Content != "CHILD_FINAL" {
		t.Fatalf("child projection = %+v, %v; want summary handshake + final", childMessages, err)
	}
	mu.Lock()
	count := len(requests)
	mu.Unlock()
	if count != 6 {
		t.Fatalf("provider requests = %d, want 6 (parent, child main, child summary, child ack, child main, parent)", count)
	}
}
