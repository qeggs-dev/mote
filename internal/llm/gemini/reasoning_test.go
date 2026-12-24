package gemini

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatReasoningEffortThinkingConfig(t *testing.T) {
	tests := []struct {
		name       string
		effort     string
		wantBudget int
	}{
		{"low", "low", 1024},
		{"medium", "medium", 4096},
		{"high", "high", 16384},
		{"empty", "", 0},
		{"unknown", "extreme", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = readGeminiBody(t, r)
				respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
			}))
			defer srv.Close()

			p := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: tc.effort})
			if _, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}); err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			if tc.wantBudget == 0 {
				if value, present := got["generationConfig"]; present {
					t.Fatalf("generationConfig = %#v, want omitted without reasoning effort or max tokens", value)
				}
				return
			}
			gc := geminiObject(t, got["generationConfig"], "generationConfig")
			thinking := geminiObject(t, gc["thinkingConfig"], "generationConfig.thinkingConfig")
			if thinking["thinkingBudget"] != float64(tc.wantBudget) {
				t.Errorf("thinkingBudget = %v, want %d", thinking["thinkingBudget"], tc.wantBudget)
			}
			if thinking["includeThoughts"] != true {
				t.Errorf("includeThoughts = %v, want true", thinking["includeThoughts"])
			}
			if _, present := gc["maxOutputTokens"]; present {
				t.Errorf("maxOutputTokens = %v, want omitted when the request did not set one", gc["maxOutputTokens"])
			}
		})
	}
}

func TestChatGenerationConfigMaxOutputTokens(t *testing.T) {
	tests := []struct {
		name       string
		effort     string
		requestMax int
		wantConfig bool
		wantBudget int
	}{
		{"no effort but max output tokens", "", 321, true, 0},
		{"high effort with max output tokens", "high", 321, true, 16384},
		{"low effort with max output tokens", "low", 8000, true, 1024},
		{"neither option", "", 0, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ = readGeminiBody(t, r)
				respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
			}))
			defer srv.Close()

			p := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: tc.effort})
			if _, err := p.Chat(context.Background(), llm.Request{
				Messages:        []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
				MaxOutputTokens: tc.requestMax,
			}); err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			value, present := got["generationConfig"]
			if !tc.wantConfig {
				if present {
					t.Fatalf("generationConfig = %#v, want omitted", value)
				}
				return
			}
			if !present {
				t.Fatal("generationConfig is missing")
			}
			gc := geminiObject(t, value, "generationConfig")
			if tc.requestMax > 0 {
				if gc["maxOutputTokens"] != float64(tc.requestMax) {
					t.Errorf("maxOutputTokens = %v, want %d", gc["maxOutputTokens"], tc.requestMax)
				}
			} else if _, present := gc["maxOutputTokens"]; present {
				t.Errorf("maxOutputTokens = %v, want omitted", gc["maxOutputTokens"])
			}
			thinkingValue, hasThinking := gc["thinkingConfig"]
			if tc.wantBudget == 0 {
				if hasThinking {
					t.Errorf("thinkingConfig = %#v, want omitted", thinkingValue)
				}
				return
			}
			if !hasThinking {
				t.Fatal("thinkingConfig is missing")
			}
			thinking := geminiObject(t, thinkingValue, "thinkingConfig")
			if thinking["thinkingBudget"] != float64(tc.wantBudget) {
				t.Errorf("thinkingBudget = %v, want %d", thinking["thinkingBudget"], tc.wantBudget)
			}
		})
	}
}

func TestChatReasoningEffortIsCaseInsensitive(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = readGeminiBody(t, r)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m", ReasoningEffort: " Low "}).Chat(context.Background(), llm.Request{}); err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	gc := geminiObject(t, got["generationConfig"], "generationConfig")
	thinking := geminiObject(t, gc["thinkingConfig"], "thinkingConfig")
	if thinking["thinkingBudget"] != float64(1024) {
		t.Errorf("thinkingBudget = %v, want 1024", thinking["thinkingBudget"])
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
