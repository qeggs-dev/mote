package host

import (
	"bytes"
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

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func jsonCall(t *testing.T, h http.Handler, method, path string, in any) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(data)
	}
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(wire.ProtocolHeader, version.Current.String())
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestConfigRoutesAndRedaction(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != 200 {
		t.Fatalf("GET empty config = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "" || cfg.Model != "" || cfg.APIKeySet {
		t.Fatalf("empty config = %+v", cfg)
	}

	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "ftp://x", Model: "m"})
	if w.Code != 400 || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("invalid config = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "http://example.test/v1", Model: "", APIKey: "sk-secret-1"})
	if w.Code != 400 {
		t.Fatalf("missing model = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "http://example.test/v1", Model: "model-a", APIKey: "sk-secret-1"})
	if w.Code != 200 || strings.Contains(w.Body.String(), "sk-secret-1") {
		t.Fatalf("update config = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "api_key\":\"") && strings.Contains(w.Body.String(), "sk-secret") {
		t.Fatal("config response leaked the API key")
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), "sk-secret-1") {
		t.Fatalf("GET config = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || !cfg.APIKeySet || cfg.Model != "model-a" {
		t.Fatalf("GET config body = %s (%v)", w.Body.String(), err)
	}
	// Changing endpoint/model with an empty API key leaves the stored key intact.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "http://example.test/v2", Model: "model-b"})
	if w.Code != 200 {
		t.Fatalf("update without key = %d %s", w.Code, w.Body.String())
	}
	key, ok, err := st.GetSetting(context.Background(), store.SettingLLMAPIKey)
	if err != nil || !ok || key != "sk-secret-1" {
		t.Fatalf("stored key = %q %v %v", key, ok, err)
	}
	if cfg.BaseURL != "http://example.test/v2" && !strings.Contains(w.Body.String(), "model-b") {
		t.Fatalf("update response = %s", w.Body.String())
	}
}

func TestChatWithoutConfigurationFailsWithConfigRequired(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "unconfigured"})
	if w.Code != 201 {
		t.Fatalf("create session = %d %s", w.Code, w.Body.String())
	}
	var created wire.SessionResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+created.Session.ID+"/messages", wire.SendMessageRequest{Text: "hello"})
	if w.Code != 400 || errorCode(t, w.Body.Bytes()) != failure.ConfigurationRequired {
		t.Fatalf("unconfigured chat = %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionEditsWorkspaceFile(t *testing.T) {
	a, _ := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	h := a.Handler()
	if err := os.WriteFile(filepath.Join(workdir, "notes.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	first := `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"I should edit notes.txt for the user.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"edit_file","arguments":"{\"description\":\"Update notes.txt greeting to hello mote\",\"path\":\"notes.txt\",\"old_text\":\"hello world\",\"new_text\":\"hello mote\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	second := `{"id":"chatcmpl-2","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Edited notes.txt","reasoning_content":"The file was updated, now reply."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23}}`
	var mu sync.Mutex
	var seen []map[string]any
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("provider path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-secret" {
			t.Errorf("provider Authorization = %q", r.Header.Get("Authorization"))
		}
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("provider request body: %v", err)
		}
		mu.Lock()
		seen = append(seen, decoded)
		n := len(seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = io.WriteString(w, first)
		} else {
			_, _ = io.WriteString(w, second)
		}
	}))
	defer llmSrv.Close()

	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: llmSrv.URL + "/v1", Model: "test-model", APIKey: "sk-test-secret"})
	if w.Code != 200 {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "edit test"})
	if w.Code != 201 {
		t.Fatalf("create session = %d %s", w.Code, w.Body.String())
	}
	var created wire.SessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	sid := created.Session.ID
	if !strings.HasPrefix(sid, "ses_") {
		t.Fatalf("session id = %q", sid)
	}

	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages", wire.SendMessageRequest{Text: "change the greeting to hello mote"})
	if w.Code != 200 {
		t.Fatalf("send message = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-test-secret") {
		t.Fatal("chat response leaked API key")
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "Edited notes.txt" || res.Steps != 2 || res.ToolCalls != 1 || res.Usage.TotalTokens != 38 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Messages) != 4 || res.Messages[0].Role != "user" || res.Messages[1].Role != "assistant" || res.Messages[2].Role != "tool" || res.Messages[3].Role != "assistant" {
		t.Fatalf("messages = %+v", res.Messages)
	}
	if res.Messages[2].ToolCallID != "call_1" || !strings.Contains(res.Messages[2].Content, "notes.txt") {
		t.Fatalf("tool message = %+v", res.Messages[2])
	}
	if !strings.HasPrefix(res.Messages[2].Content, "Purpose: Update notes.txt greeting to hello mote\n") {
		t.Fatalf("tool result missing Purpose line: %q", res.Messages[2].Content)
	}

	// The full append-only log is returned alongside the model-visible context.
	wantEntries := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(res.Entries) != len(wantEntries) {
		t.Fatalf("entries = %d, want %d: %+v", len(res.Entries), len(wantEntries), res.Entries)
	}
	for i, typ := range wantEntries {
		if res.Entries[i].Seq != int64(i+1) || res.Entries[i].Type != typ {
			t.Errorf("entry %d = seq %d type %s, want seq %d type %s", i, res.Entries[i].Seq, res.Entries[i].Type, i+1, typ)
		}
	}
	var firstAssistant sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(res.Entries[1], &firstAssistant); err != nil || firstAssistant.Reasoning != "I should edit notes.txt for the user." || len(firstAssistant.ToolCalls) != 1 {
		t.Fatalf("reasoning log entry = %+v, %v", firstAssistant, err)
	}
	var toolCall sessionlog.ToolCallData
	if err := sessionlog.DecodeData(res.Entries[2], &toolCall); err != nil || toolCall.CallID != "call_1" || toolCall.Name != "edit_file" {
		t.Fatalf("tool/call entry = %+v, %v", toolCall, err)
	}
	var toolResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(res.Entries[3], &toolResult); err != nil || toolResult.CallID != "call_1" || toolResult.IsError {
		t.Fatalf("tool/result entry = %+v, %v", toolResult, err)
	}
	if !strings.HasPrefix(toolResult.Content, "Purpose: Update notes.txt greeting to hello mote\n") {
		t.Fatalf("logged tool result missing Purpose line: %q", toolResult.Content)
	}
	if res.Messages[1].Reasoning != "" || res.Messages[3].Reasoning != "" {
		t.Fatalf("model-visible messages leaked reasoning: %+v", res.Messages)
	}
	rawMessages, _ := json.Marshal(res.Messages)
	if strings.Contains(string(rawMessages), "I should edit") || strings.Contains(string(rawMessages), "reasoning") {
		t.Fatalf("model-visible messages contain reasoning: %s", rawMessages)
	}
	after, err := os.ReadFile(filepath.Join(workdir, "notes.txt"))
	if err != nil || string(after) != "hello mote\n" {
		t.Fatalf("edited file = %q, %v", after, err)
	}

	mu.Lock()
	requests := append([]map[string]any(nil), seen...)
	mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("provider saw %d requests", len(requests))
	}
	tools, _ := requests[0]["tools"].([]any)
	if len(tools) != 26 {
		t.Fatalf("first request tools = %d, want 26", len(tools))
	}
	names := map[string]bool{}
	for _, raw := range tools {
		m, _ := raw.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		name, _ := fn["name"].(string)
		names[name] = true
	}
	for _, name := range []string{"list_dir", "read_file", "write_file", "edit_file", "shell", "subagent", "title", "read_shell_log", "glob", "grep", "memory_write", "memory_search", "memory_read", "memory_list", "async_run", "wait_task", "task_status", "task_list", "cancel_task", "list_dir_elevated", "read_file_elevated", "write_file_elevated", "edit_file_elevated", "glob_elevated", "grep_elevated", "shell_elevated"} {
		if !names[name] {
			t.Errorf("tool %s missing from provider request", name)
		}
	}
	msgs2, _ := requests[1]["messages"].([]any)
	if len(msgs2) < 2 {
		t.Fatalf("second request messages = %d", len(msgs2))
	}
	last, _ := msgs2[len(msgs2)-1].(map[string]any)
	if last["role"] != "tool" || last["tool_call_id"] != "call_1" {
		t.Fatalf("last second-request message = %v", last)
	}

	rawRequests, _ := json.Marshal(requests)
	if strings.Contains(string(rawRequests), "reasoning_content") || strings.Contains(string(rawRequests), "I should edit notes.txt") {
		t.Fatalf("provider requests replayed reasoning: %s", rawRequests)
	}

	w = jsonCall(t, h, http.MethodGet, "/api/v1/sessions/"+sid+"/messages", nil)
	if w.Code != 200 {
		t.Fatalf("list messages = %d %s", w.Code, w.Body.String())
	}
	var hist wire.MessageListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &hist); err != nil || len(hist.Messages) != 4 {
		t.Fatalf("history = %+v, %v", hist, err)
	}
	if len(hist.Entries) != 5 || hist.Entries[4].Type != sessionlog.TypeAssistant {
		t.Fatalf("history entries = %+v", hist.Entries)
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/sessions", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), sid) {
		t.Fatalf("list sessions = %d %s", w.Code, w.Body.String())
	}
}

func TestSessionRoutesNotFoundAndBadRequest(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	w := jsonCall(t, h, http.MethodGet, "/api/v1/sessions/nope/messages", nil)
	if w.Code != 404 || errorCode(t, w.Body.Bytes()) != failure.NotFound {
		t.Fatalf("missing session = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/nope/messages", wire.SendMessageRequest{Text: "hi"})
	if w.Code != 404 {
		t.Fatalf("post missing session = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "x"})
	if w.Code != 201 {
		t.Fatalf("create = %d", w.Code)
	}
	var created wire.SessionResponse
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+created.Session.ID+"/messages", wire.SendMessageRequest{Text: "  "})
	if w.Code != 400 || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("empty message = %d %s", w.Code, w.Body.String())
	}
}
