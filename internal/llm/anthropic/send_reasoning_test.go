package anthropic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatReplaysReasoningAsAssistantTextWhenEnabled(t *testing.T) {
	var got map[string]any
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, rawBody = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "claude"}).Chat(context.Background(), llm.Request{
		SendReasoning: true,
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: "sys"},
			{Role: llm.RoleUser, Content: "q"},
			{Role: llm.RoleAssistant, Content: "earlier answer", Reasoning: "previous reasoning", ToolCalls: []llm.ToolCall{{ID: "toolu_1", Name: "read_file", Arguments: `{"path":"a.txt"}`}}},
			{Role: llm.RoleTool, Content: "body", ToolCallID: "toolu_1", Name: "read_file"},
			{Role: llm.RoleUser, Content: "follow up"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rawBody, "previous reasoning") {
		t.Fatalf("Anthropic request did not carry previous reasoning: %s", rawBody)
	}
	if strings.Contains(rawBody, `"type":"thinking"`) {
		t.Fatalf("Anthropic replay must not fabricate unsigned native thinking blocks: %s", rawBody)
	}
	msgs := anthropicList(t, got["messages"], "messages")
	if len(msgs) != 3 {
		t.Fatalf("messages length = %d, want 3: %#v", len(msgs), msgs)
	}
	assistant := anthropicObject(t, msgs[1], "messages[1]")
	if assistant["role"] != "assistant" {
		t.Fatalf("messages[1].role = %v, want assistant", assistant["role"])
	}
	blocks := anthropicList(t, assistant["content"], "messages[1].content")
	if len(blocks) < 3 {
		t.Fatalf("assistant blocks = %#v, want reasoning text + answer + tool_use", blocks)
	}
	first := anthropicObject(t, blocks[0], "assistant block 0")
	if first["type"] != "text" || first["text"] != "previous reasoning" {
		t.Errorf("reasoning replay block = %#v, want plain assistant text block", first)
	}
	second := anthropicObject(t, blocks[1], "assistant block 1")
	if second["type"] != "text" || second["text"] != "earlier answer" {
		t.Errorf("assistant answer block = %#v", second)
	}
	third := anthropicObject(t, blocks[2], "assistant block 2")
	if third["type"] != "tool_use" {
		t.Errorf("assistant tool block = %#v, want tool_use after reasoning replay", third)
	}
}

func TestChatDoesNotReplayReasoningWhenFlagFalse(t *testing.T) {
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, rawBody = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	}))
	defer srv.Close()
	_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "claude"}).Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "q"},
		{Role: llm.RoleAssistant, Content: "a", Reasoning: "SHOULD_NOT_APPEAR"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawBody, "SHOULD_NOT_APPEAR") {
		t.Fatalf("default Anthropic request leaked reasoning: %s", rawBody)
	}
}
