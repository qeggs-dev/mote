package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func writeChunks(t *testing.T, w http.ResponseWriter, chunks []string) {
	t.Helper()
	fl, _ := w.(http.Flusher)
	for _, c := range chunks {
		if _, err := io.WriteString(w, c); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
	}
}

func TestChatStreamAssemblesReasoningTextToolCallsAndUsage(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-stream-secret" {
			t.Errorf("bad auth header")
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("bad request json: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		// Deliberately split frames across writes and include comments/CRLF.
		writeChunks(t, w, []string{
			": keep-alive\r\n\r\n",
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"thin\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"reasoning\":\"king\",\"content\":\"Hel\"}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"lo \",\"tool_calls\":[{\"index\":0,\"id\":\"call_a\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"pa\"}}]}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"th\\\":\\\"x.txt\\\"}\"}}]}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"id\":\"call_b\",\"function\":{\"name\":\"glob\",\"arguments\":\"{\\\"pattern\\\":\\\"*\\\"}\"}}]}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"arguments\":\"\"}}]}}]}\n\n",
			"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n",
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":7,\"total_tokens\":18,\"prompt_tokens_details\":{\"cached_tokens\":3}}}\n\n",
			"data: [DONE]\n\n",
		})
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL + "/v1", APIKey: "sk-stream-secret", Model: "m"})
	var events []llm.StreamEvent
	resp, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, func(ev llm.StreamEvent) error {
		events = append(events, ev)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["stream"] != true {
		t.Errorf("request stream = %v, want true", got["stream"])
	}
	so, _ := got["stream_options"].(map[string]any)
	if so == nil || so["include_usage"] != true {
		t.Errorf("stream_options = %v, want include_usage", got["stream_options"])
	}
	if resp.Message.Content != "Hello " || resp.Message.Reasoning != "thinking" {
		t.Errorf("content/reasoning = %q/%q", resp.Message.Content, resp.Message.Reasoning)
	}
	if len(resp.Message.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v", resp.Message.ToolCalls)
	}
	if resp.Message.ToolCalls[0].ID != "call_a" || resp.Message.ToolCalls[0].Name != "read_file" ||
		resp.Message.ToolCalls[0].Arguments != "{\"path\":\"x.txt\"}" {
		t.Errorf("call 0 = %+v", resp.Message.ToolCalls[0])
	}
	if resp.Message.ToolCalls[1].ID != "call_b" || resp.Message.ToolCalls[1].Arguments != "{\"pattern\":\"*\"}" {
		t.Errorf("call 1 = %+v", resp.Message.ToolCalls[1])
	}
	if resp.FinishReason != "tool_calls" {
		t.Errorf("finish = %q", resp.FinishReason)
	}
	if resp.Usage.PromptTokens != 11 || resp.Usage.CompletionTokens != 7 || resp.Usage.TotalTokens != 18 || resp.Usage.CacheHitTokens != 3 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	var text, reason string
	for _, ev := range events {
		switch ev.Type {
		case llm.StreamTextDelta:
			text += ev.Delta
		case llm.StreamReasoningDelta:
			reason += ev.Delta
		}
	}
	if text != "Hello " || reason != "thinking" {
		t.Errorf("delta reassembly = %q/%q", text, reason)
	}
	if len(events) == 0 {
		t.Fatal("no events emitted")
	}
}

func TestChatStreamRetriesWithoutUnsupportedStreamOptions(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		bodies = append(bodies, decoded)
		n := len(bodies)
		mu.Unlock()
		if n == 1 {
			http.Error(w, "unknown field stream_options", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeChunks(t, w, []string{
			"data: {\"choices\":[{\"delta\":{\"content\":\"recovered\"},\"finish_reason\":\"stop\"}]}\n\n",
			"data: [DONE]\n\n",
		})
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL, Model: "m"})
	resp, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Message.Content != "recovered" {
		t.Errorf("content = %q", resp.Message.Content)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2", len(bodies))
	}
	if _, ok := bodies[0]["stream_options"]; !ok {
		t.Error("first request should carry stream_options")
	}
	if _, ok := bodies[1]["stream_options"]; ok {
		t.Error("retry should omit stream_options")
	}
}

func TestChatStreamErrorsAndCancellation(t *testing.T) {
	t.Run("mid-stream error frame", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeChunks(t, w, []string{
				"data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n",
				"data: {\"error\":{\"message\":\"boom sk-secret\"}}\n\n",
			})
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, APIKey: "sk-secret", Model: "m"})
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("err = %v", err)
		}
		if strings.Contains(err.Error(), "sk-secret") {
			t.Errorf("secret leaked: %v", err)
		}
	})
	t.Run("truncated stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeChunks(t, w, []string{"data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n"})
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, nil)
		if err == nil || !strings.Contains(err.Error(), "ended unexpectedly") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("context cancellation", func(t *testing.T) {
		started := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeChunks(t, w, []string{
				"data: {\"choices\":[{\"delta\":{\"content\":\"one\"}}]}\n\n",
				"data: {\"choices\":[{\"delta\":{\"content\":\"two\"}}]}\n\n",
			})
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			close(started)
			<-r.Context().Done()
		}))
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		p := New(Config{BaseURL: srv.URL, Model: "m"})
		_, err := p.ChatStream(ctx, llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, func(ev llm.StreamEvent) error {
			if strings.Contains(ev.Delta, "two") {
				cancel()
			}
			return nil
		})
		<-started
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("err = %v, want context canceled", err)
		}
	})
	t.Run("emit error stops stream", func(t *testing.T) {
		var requests int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests++
			w.Header().Set("Content-Type", "text/event-stream")
			writeChunks(t, w, []string{"data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"})
		}))
		defer srv.Close()
		p := New(Config{BaseURL: srv.URL, Model: "m"})
		stop := fmt.Errorf("stop here")
		_, err := p.ChatStream(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}, func(ev llm.StreamEvent) error { return stop })
		if err == nil || !strings.Contains(err.Error(), "stop here") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestChatStillNonStreamingByDefault(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
		})
	}))
	defer srv.Close()
	p := New(Config{BaseURL: srv.URL, Model: "m"})
	if _, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if got["stream"] != false {
		t.Errorf("non-stream request stream = %v", got["stream"])
	}
	if _, ok := got["stream_options"]; ok {
		t.Error("non-stream request should not carry stream_options")
	}
}
