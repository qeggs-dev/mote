package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatUsageCacheMapping(t *testing.T) {
	tests := []struct {
		name  string
		usage string
		want  llm.Usage
	}{
		{
			name:  "canonical usage with cache read and creation",
			usage: `{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":80,"cache_creation_input_tokens":15}`,
			want:  llm.Usage{PromptTokens: 195, CompletionTokens: 20, TotalTokens: 215, CacheHitTokens: 80},
		},
		{
			name:  "canonical usage without cache fields",
			usage: `{"input_tokens":100,"output_tokens":20}`,
			want:  llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
		},
		{
			name:  "canonical usage with explicit zero cache fields",
			usage: `{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`,
			want:  llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
		},
		{
			name:  "nested cache creation breakdown",
			usage: `{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":80,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":5}}`,
			want:  llm.Usage{PromptTokens: 195, CompletionTokens: 20, TotalTokens: 215, CacheHitTokens: 80},
		},
		{
			name:  "openai shaped compatible usage",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":64}}`,
			want:  llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, CacheHitTokens: 64},
		},
		{
			name:  "openai shaped compatible usage without total",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"prompt_cache_hit_tokens":77}`,
			want:  llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, CacheHitTokens: 77},
		},
		{
			name:  "missing usage stays zero",
			usage: `{}`,
			want:  llm.Usage{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":`+tc.usage+`}`)
			}))
			defer srv.Close()
			resp, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{
				Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
			})
			if err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			if resp.Usage != tc.want {
				t.Errorf("usage = %#v, want %#v", resp.Usage, tc.want)
			}
		})
	}
}

func TestChatUsageCanonicalCacheFieldsAreNotIgnored(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":50,"output_tokens":7,"cache_read_input_tokens":30,"cache_creation_input_tokens":20}}`)
	}))
	defer srv.Close()
	resp, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if resp.Usage.PromptTokens != 100 || resp.Usage.CompletionTokens != 7 || resp.Usage.TotalTokens != 107 || resp.Usage.CacheHitTokens != 30 {
		t.Errorf("usage = %#v, want prompt=100 completion=7 total=107 cache=30", resp.Usage)
	}
}
