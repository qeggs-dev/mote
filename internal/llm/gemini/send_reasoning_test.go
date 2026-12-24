package gemini

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatReplaysReasoningAsThoughtPartWhenEnabled(t *testing.T) {
	var got map[string]any
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, rawBody = readGeminiBody(t, r)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "gemini"}).Chat(context.Background(), llm.Request{
		SendReasoning: true,
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "q"},
			{Role: llm.RoleAssistant, Content: "earlier answer", Reasoning: "previous reasoning", ToolCalls: []llm.ToolCall{{ID: "g1", Name: "read_file", Arguments: `{"path":"a.txt"}`}}},
			{Role: llm.RoleTool, Content: "body", ToolCallID: "g1", Name: "read_file"},
			{Role: llm.RoleUser, Content: "follow up"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rawBody, "previous reasoning") || !strings.Contains(rawBody, `"thought":true`) {
		t.Fatalf("Gemini request did not carry a thought part: %s", rawBody)
	}
	contents := geminiList(t, got["contents"], "contents")
	if len(contents) != 3 {
		t.Fatalf("contents length = %d, want 3: %#v", len(contents), contents)
	}
	model := geminiObject(t, contents[1], "contents[1]")
	if model["role"] != "model" {
		t.Fatalf("contents[1].role = %v, want model", model["role"])
	}
	parts := geminiList(t, model["parts"], "contents[1].parts")
	if len(parts) < 3 {
		t.Fatalf("assistant parts = %#v, want thought + text + functionCall", parts)
	}
	thought := geminiObject(t, parts[0], "assistant parts[0]")
	if thought["text"] != "previous reasoning" || thought["thought"] != true {
		t.Errorf("reasoning thought part = %#v", thought)
	}
	answer := geminiObject(t, parts[1], "assistant parts[1]")
	if answer["text"] != "earlier answer" || answer["thought"] == true {
		t.Errorf("assistant answer part = %#v", answer)
	}
	call := geminiObject(t, parts[2], "assistant parts[2]")
	if _, ok := call["functionCall"].(map[string]any); !ok {
		t.Errorf("assistant functionCall part = %#v", call)
	}
}

func TestChatDoesNotReplayReasoningWhenFlagFalse(t *testing.T) {
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, rawBody = readGeminiBody(t, r)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "gemini"}).Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "q"},
		{Role: llm.RoleAssistant, Content: "a", Reasoning: "SHOULD_NOT_APPEAR"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawBody, "SHOULD_NOT_APPEAR") || strings.Contains(rawBody, `"thought":true`) {
		t.Fatalf("default Gemini request leaked reasoning/thought: %s", rawBody)
	}
}
