package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatCapturesReasoningContentAndDoesNotReplayIt(t *testing.T) {
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := decodeBody(t, r)
		seen = append(seen, got)
		respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":"answer","reasoning_content":"step-by-step private thought"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL, Model: "reasoner"})
	resp, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{
		{Role: llm.RoleUser, Content: "question"},
		{Role: llm.RoleAssistant, Content: "earlier answer", Reasoning: "do-not-replay-this-thought"},
		{Role: llm.RoleUser, Content: "follow up"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Reasoning != "step-by-step private thought" || resp.Message.Content != "answer" {
		t.Fatalf("response message = %+v", resp.Message)
	}
	raw, _ := json.Marshal(seen[0])
	if strings.Contains(string(raw), "do-not-replay-this-thought") || strings.Contains(string(raw), "reasoning_content") {
		t.Errorf("outbound request replayed reasoning: %s", raw)
	}
}

func TestChatReasoningFallbackFieldAndPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"reasoning_content", `{"choices":[{"message":{"role":"assistant","content":"a","reasoning_content":"from content","reasoning":"from alt"},"finish_reason":"stop"}]}`, "from content"},
		{"reasoning fallback", `{"choices":[{"message":{"role":"assistant","content":"a","reasoning":"from alt"},"finish_reason":"stop"}]}`, "from alt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				respondJSON(t, w, tc.body)
			}))
			defer srv.Close()
			resp, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "q"}}})
			if err != nil {
				t.Fatal(err)
			}
			if resp.Message.Reasoning != tc.want {
				t.Fatalf("Reasoning = %q, want %q", resp.Message.Reasoning, tc.want)
			}
		})
	}
}
