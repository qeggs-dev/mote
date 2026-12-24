package gemini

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

func TestChatStreamGeminiSSE(t *testing.T) {
	var body map[string]any
	var sawQuery, sawKeyHeader string
	chunks := []string{
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"think \",\"thought\":true},{\"text\":\"Hel\"}]}}],\"usageMetadata\":{\"promptTokenCount\":20,\"candidatesTokenCount\":1,\"totalTokenCount\":21}}\n\n",
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"lo\"}]}}],\"usageMetadata\":{\"promptTokenCount\":20,\"candidatesTokenCount\":5,\"totalTokenCount\":25,\"cachedContentTokenCount\":4}}\n\n",
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"functionCall\":{\"name\":\"read_file\",\"args\":{\"path\":\"x.txt\"}}}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":20,\"candidatesTokenCount\":8,\"totalTokenCount\":28,\"cachedContentTokenCount\":4}}\n\n",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/models/gemini-test:streamGenerateContent" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.RawQuery != "alt=sse" {
			t.Errorf("query = %q, want alt=sse", r.URL.RawQuery)
		}
		sawQuery = r.URL.String()
		sawKeyHeader = r.Header.Get("x-goog-api-key")
		if strings.Contains(sawQuery, "sk-gem-secret") {
			t.Errorf("api key leaked into URL: %s", sawQuery)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("bad body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		all := strings.Join(chunks, "")
		for i := 0; i < len(all); i += 5 {
			end := i + 5
			if end > len(all) {
				end = len(all)
			}
			_, _ = io.WriteString(w, all[i:end])
			if fl != nil {
				fl.Flush()
			}
		}
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL + "/v1beta", APIKey: "sk-gem-secret", Model: "gemini-test"})
	var events []llm.StreamEvent
	resp, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, func(e llm.StreamEvent) error {
		events = append(events, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body["stream"]; ok {
		t.Errorf("Gemini request body must not carry an OpenAI stream field: %v", body)
	}
	if sawKeyHeader != "sk-gem-secret" {
		t.Errorf("x-goog-api-key = %q", sawKeyHeader)
	}
	if resp.Message.Content != "Hello" || resp.Message.Reasoning != "think " {
		t.Errorf("content/reasoning = %q/%q", resp.Message.Content, resp.Message.Reasoning)
	}
	if len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %+v", resp.Message.ToolCalls)
	}
	call := resp.Message.ToolCalls[0]
	if call.ID != "gemini_call_1" || call.Name != "read_file" || call.Arguments != `{"path":"x.txt"}` {
		t.Errorf("call = %+v", call)
	}
	if resp.FinishReason != "STOP" {
		t.Errorf("finish = %q", resp.FinishReason)
	}
	if resp.Usage.PromptTokens != 20 || resp.Usage.CompletionTokens != 8 || resp.Usage.TotalTokens != 28 || resp.Usage.CacheHitTokens != 4 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	var text, reason string
	for _, e := range events {
		switch e.Type {
		case llm.StreamTextDelta:
			text += e.Delta
		case llm.StreamReasoningDelta:
			reason += e.Delta
		}
	}
	if text != "Hello" || reason != "think " {
		t.Errorf("deltas = %q/%q", text, reason)
	}
}

func TestChatStreamGeminiErrors(t *testing.T) {
	t.Run("error chunk", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"error\":{\"code\":503,\"message\":\"overloaded sk-gem-secret\"}}\n\n")
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, APIKey: "sk-gem-secret", Model: "m"})
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "overloaded") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "sk-gem-secret") {
			t.Errorf("secret leaked: %v", err)
		}
	})
	t.Run("missing finishReason is a truncated stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"half\"}]}}]}\n\n")
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "ended unexpectedly") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad request sk-gem-secret", http.StatusBadRequest)
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, APIKey: "sk-gem-secret", Model: "m"})
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "sk-gem-secret") {
			t.Errorf("secret leaked: %v", err)
		}
	})
}
