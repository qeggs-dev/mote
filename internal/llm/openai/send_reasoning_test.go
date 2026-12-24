package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatReplaysReasoningContentWhenEnabled(t *testing.T) {
	var seen map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = decodeBody(t, r)
		respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":"ok","reasoning_content":"new thought"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, Model: "reasoner"}).Chat(context.Background(), llm.Request{
		SendReasoning: true,
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "question"},
			{Role: llm.RoleAssistant, Content: "earlier answer", Reasoning: "previous reasoning", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Arguments: `{"path":"a.txt"}`}}},
			{Role: llm.RoleTool, Content: "file body", ToolCallID: "c1", Name: "read_file"},
			{Role: llm.RoleUser, Content: "follow up"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(seen)
	msgs, _ := seen["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("outbound messages = %d, want 4: %s", len(msgs), raw)
	}
	assistant, _ := msgs[1].(map[string]any)
	if assistant["reasoning_content"] != "previous reasoning" {
		t.Errorf("assistant reasoning_content = %#v, want previous reasoning; raw=%s", assistant["reasoning_content"], raw)
	}
	if assistant["content"] != "earlier answer" {
		t.Errorf("assistant content = %#v", assistant["content"])
	}
	if _, ok := assistant["tool_calls"].([]any); !ok {
		t.Errorf("assistant tool_calls missing: %#v", assistant["tool_calls"])
	}
	if _, leaked := assistant["reasoning"]; leaked {
		t.Errorf("request used non-wire reasoning field: %s", raw)
	}
	for _, i := range []int{0, 2, 3} {
		m, _ := msgs[i].(map[string]any)
		if _, present := m["reasoning_content"]; present {
			t.Errorf("message %d unexpectedly has reasoning_content: %#v", i, m)
		}
	}
	if !strings.Contains(string(raw), "reasoning_content") {
		t.Fatalf("OpenAI wire request missing reasoning_content: %s", raw)
	}
}
