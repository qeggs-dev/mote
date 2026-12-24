package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatReasoningEffortThinkingBudget(t *testing.T) {
	tests := []struct {
		name       string
		effort     string
		wantBudget int
		wantMax    int
	}{
		{"low", "low", 1024, 8192},
		{"medium", "medium", 4096, 8192},
		{"high", "high", 8192, 12288},
		{"empty", "", 0, 8192},
		{"unknown", "extreme", 0, 8192},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = readAnthropicBody(t, r)
				respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
			}))
			defer srv.Close()

			p := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: tc.effort})
			if _, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}); err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			if got["max_tokens"] != float64(tc.wantMax) {
				t.Errorf("max_tokens = %v, want %d", got["max_tokens"], tc.wantMax)
			}
			value, present := got["thinking"]
			if tc.wantBudget == 0 {
				if present {
					t.Fatalf("thinking = %#v, want omitted", value)
				}
				return
			}
			if !present {
				t.Fatal("thinking is missing")
			}
			thinking := anthropicObject(t, value, "thinking")
			if thinking["type"] != "enabled" {
				t.Errorf("thinking.type = %v, want enabled", thinking["type"])
			}
			if thinking["budget_tokens"] != float64(tc.wantBudget) {
				t.Errorf("thinking.budget_tokens = %v, want %d", thinking["budget_tokens"], tc.wantBudget)
			}
			if got["max_tokens"].(float64) < float64(tc.wantBudget+thinkingHeadroom) {
				t.Errorf("max_tokens = %v, want at least budget+headroom = %d", got["max_tokens"], tc.wantBudget+thinkingHeadroom)
			}
		})
	}
}

func TestChatReasoningBudgetRespectsRequestMaxTokens(t *testing.T) {
	tests := []struct {
		name       string
		effort     string
		requestMax int
		wantMax    int
		wantBudget int
	}{
		{"high keeps larger request value", "high", 20000, 20000, 8192},
		{"high raises small request value", "high", 1000, 12288, 8192},
		{"low raises to headroom floor", "low", 123, 5120, 1024},
		{"medium raises to headroom floor", "medium", 500, 8192, 4096},
		{"no effort uses request value", "", 123, 123, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = readAnthropicBody(t, r)
				respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
			}))
			defer srv.Close()

			p := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: tc.effort})
			if _, err := p.Chat(context.Background(), llm.Request{
				Messages:        []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
				MaxOutputTokens: tc.requestMax,
			}); err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			if got["max_tokens"] != float64(tc.wantMax) {
				t.Errorf("max_tokens = %v, want %d", got["max_tokens"], tc.wantMax)
			}
			value, present := got["thinking"]
			if tc.wantBudget == 0 {
				if present {
					t.Errorf("thinking = %#v, want omitted", value)
				}
				return
			}
			if !present {
				t.Fatal("thinking is missing")
			}
			thinking := anthropicObject(t, value, "thinking")
			if thinking["budget_tokens"] != float64(tc.wantBudget) {
				t.Errorf("thinking.budget_tokens = %v, want %d", thinking["budget_tokens"], tc.wantBudget)
			}
		})
	}
}

func TestChatReasoningIsCaseInsensitive(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: " High "}).Chat(context.Background(), llm.Request{}); err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	thinking := anthropicObject(t, got["thinking"], "thinking")
	if thinking["budget_tokens"] != float64(8192) {
		t.Errorf("thinking.budget_tokens = %v, want 8192", thinking["budget_tokens"])
	}
}

func TestChatReturnsErrorOnEmptyResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{}); err == nil {
		t.Fatal("expected an error for an empty response body")
	}
}
