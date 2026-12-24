package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

// A contextinject block is a system-role message placed after the top-level
// system prompt. The Anthropic adapter hoists every system message into the
// top-level system field, so the injection joins the system prompt instead of
// becoming (or splitting) a user/assistant turn.
func TestInjectedContextSystemMessageIsHoistedIntoSystemNotATurn(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	const injection = "<mote-context kind=\"runtime-context\" source=\"builtin:runtime-context\" trust=\"host\">\nINJECTED_CONTEXT_BLOCK\n</mote-context>"
	p := New(Config{BaseURL: srv.URL, APIKey: "sk-ant-test", Model: "claude-test"})
	if _, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleSystem, Content: "BASE_SYSTEM_PROMPT"},
		{Role: llm.RoleSystem, Content: injection},
		{Role: llm.RoleUser, Content: "hello"},
		{Role: llm.RoleAssistant, Content: "hi"},
		{Role: llm.RoleUser, Content: "continue"},
	}}); err != nil {
		t.Fatalf("Chat with injected context message: %v", err)
	}
	if got["system"] != "BASE_SYSTEM_PROMPT\n\n"+injection {
		t.Fatalf("system = %q, want system prompt followed by the injected context block", got["system"])
	}
	msgs := anthropicList(t, got["messages"], "messages")
	if len(msgs) != 3 {
		t.Fatalf("messages length = %d, want 3 (user, assistant, user): %+v", len(msgs), msgs)
	}
	for i, want := range []string{"user", "assistant", "user"} {
		m := anthropicObject(t, msgs[i], "message")
		if m["role"] != want {
			t.Errorf("messages[%d].role = %v, want %s", i, m["role"], want)
		}
	}
	raw, _ := json.Marshal(msgs)
	if strings.Contains(string(raw), "INJECTED_CONTEXT_BLOCK") {
		t.Fatalf("injected context appeared in a conversation turn: %s", raw)
	}
}
