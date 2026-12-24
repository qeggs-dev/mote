package host

import (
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

func fakeOpenAIRequestWithReasoning(body map[string]any, reasoning string) map[string]any {
	choices, _ := body["choices"].([]any)
	if len(choices) > 0 {
		if choice, ok := choices[0].(map[string]any); ok {
			if msg, ok := choice["message"].(map[string]any); ok {
				msg["reasoning_content"] = reasoning
			}
		}
	}
	return body
}

func openAIRequestAssistantReasoning(req map[string]any) []string {
	var out []string
	for _, m := range openAIRequestMessages(req) {
		if m["role"] == "assistant" {
			if r, ok := m["reasoning_content"].(string); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

func TestHostSendReasoningReplaysForParentAndSubagent(t *testing.T) {
	a, _ := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if err := os.WriteFile(filepath.Join(workdir, "reason-note.txt"), []byte("reasoning note content"), 0o644); err != nil {
		t.Fatal(err)
	}
	parentArgs, _ := json.Marshal(map[string]any{
		"description": "Delegate reading reason-note.txt",
		"prompt":      "Read reason-note.txt and report its contents.",
		"name":        "reason-child",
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
		case 1: // parent main 1
			writeFakeOpenAIResponse(w, fakeOpenAIRequestWithReasoning(fakeOpenAIToolCallResponse("call_parent_reason", "subagent", string(parentArgs), 10, 5), "PARENT_THINK_1"))
		case 2: // child main 1
			writeFakeOpenAIResponse(w, fakeOpenAIRequestWithReasoning(fakeOpenAIToolCallResponse("call_child_reason_read", "read_file", `{"description":"Read reason-note.txt","path":"reason-note.txt"}`, 1000, 10), "CHILD_THINK_1"))
		case 3: // child main 2 after tool result
			reasonings := openAIRequestAssistantReasoning(decoded)
			if len(reasonings) != 1 || reasonings[0] != "CHILD_THINK_1" {
				t.Errorf("child second request assistant reasoning = %v, want CHILD_THINK_1", reasonings)
			}
			writeFakeOpenAIResponse(w, fakeOpenAIRequestWithReasoning(fakeOpenAITextResponse("CHILD_REPORT", 2000, 20), "CHILD_THINK_2"))
		case 4: // parent main 2 after child tool result
			reasonings := openAIRequestAssistantReasoning(decoded)
			if len(reasonings) != 1 || reasonings[0] != "PARENT_THINK_1" {
				t.Errorf("parent second request assistant reasoning = %v, want PARENT_THINK_1", reasonings)
			}
			writeFakeOpenAIResponse(w, fakeOpenAIRequestWithReasoning(fakeOpenAITextResponse("PARENT_REASON_FINAL", 30, 5), "PARENT_THINK_2"))
		default:
			t.Errorf("unexpected provider request %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()
	h := a.Handler()
	sendReasoning := true
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "reason-model", APIKey: "k", SendReasoning: &sendReasoning})
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.SendReasoning {
		t.Fatalf("config response send_reasoning = %v, want true", cfg.SendReasoning)
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "parent reasoning"})
	var parent wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &parent)
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+parent.Session.ID+"/messages", wire.SendMessageRequest{Text: "delegate a child then report"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res.Content != "PARENT_REASON_FINAL" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	if res.Usage.PromptTokens != 40 || res.Usage.CompletionTokens != 10 || res.Usage.TotalTokens != 50 {
		t.Fatalf("parent usage = %+v, want only parent calls (40/10/50)", res.Usage)
	}
	// The HTTP-facing messages projection stays reasoning-free by default; full
	// audit entries and model requests carry the reasoning.
	rawMessages, _ := json.Marshal(res.Messages)
	if strings.Contains(string(rawMessages), "THINK") || strings.Contains(string(rawMessages), "reasoning") {
		t.Fatalf("API messages projection leaked reasoning: %s", rawMessages)
	}
	for _, e := range res.Entries {
		if e.Type != sessionlog.TypeAssistant {
			continue
		}
		var d sessionlog.AssistantMessageData
		if err := sessionlog.DecodeData(e, &d); err != nil {
			t.Fatal(err)
		}
		if d.Reasoning == "" {
			t.Errorf("assistant log entry missing reasoning: %+v", e)
		}
	}
	mu.Lock()
	seen := append([]map[string]any(nil), requests...)
	mu.Unlock()
	if len(seen) != 4 {
		t.Fatalf("provider requests = %d, want parent, child tool, child final, parent final", len(seen))
	}
	if got := openAIRequestAssistantReasoning(seen[2]); len(got) != 1 || got[0] != "CHILD_THINK_1" {
		t.Fatalf("child second call reasoning = %v", got)
	}
	if got := openAIRequestAssistantReasoning(seen[3]); len(got) != 1 || got[0] != "PARENT_THINK_1" {
		t.Fatalf("parent second call reasoning = %v", got)
	}
	if strings.Contains(mustJSON(t, seen[1]), "PARENT_THINK_1") {
		t.Fatal("child fresh context unexpectedly contains parent reasoning")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
