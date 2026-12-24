package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

// The Gemini adapter hoists system-role messages into systemInstruction. An
// injected <mote-context> system message must therefore stay out of contents
// and must not break the user/model alternation.
func TestInjectedContextSystemMessageIsHoistedIntoSystemNotATurn(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = readGeminiBody(t, r)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)
	}))
	defer srv.Close()
	const injection = "<mote-context kind=\"runtime-context\" source=\"builtin:runtime-context\" trust=\"host\">\nINJECTED_CONTEXT_BLOCK\n</mote-context>"
	p := New(Config{BaseURL: srv.URL, APIKey: "goog-secret", Model: "gemini-test"})
	if _, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleSystem, Content: "BASE_SYSTEM_PROMPT"},
		{Role: llm.RoleSystem, Content: injection},
		{Role: llm.RoleUser, Content: "hello"},
		{Role: llm.RoleAssistant, Content: "hi"},
		{Role: llm.RoleUser, Content: "continue"},
	}}); err != nil {
		t.Fatalf("Chat with injected context message: %v", err)
	}
	sys := geminiObject(t, got["systemInstruction"], "systemInstruction")
	sysParts := geminiList(t, sys["parts"], "systemInstruction.parts")
	if len(sysParts) != 1 {
		t.Fatalf("systemInstruction.parts length = %d, want 1: %+v", len(sysParts), sysParts)
	}
	sysPart := geminiObject(t, sysParts[0], "systemInstruction.parts[0]")
	if sysPart["text"] != "BASE_SYSTEM_PROMPT\n\n"+injection {
		t.Fatalf("systemInstruction = %+v, want system prompt followed by the injected context block", got["systemInstruction"])
	}
	contents := geminiList(t, got["contents"], "contents")
	if len(contents) != 3 {
		t.Fatalf("contents length = %d, want 3 (user, model, user): %+v", len(contents), contents)
	}
	for i, want := range []string{"user", "model", "user"} {
		c := geminiObject(t, contents[i], "content")
		if c["role"] != want {
			t.Errorf("contents[%d].role = %v, want %s", i, c["role"], want)
		}
	}
	raw, _ := json.Marshal(contents)
	if strings.Contains(string(raw), "INJECTED_CONTEXT_BLOCK") {
		t.Fatalf("injected context appeared in a conversation turn: %s", raw)
	}
}
