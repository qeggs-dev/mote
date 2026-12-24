package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatParsesPromptCacheHitUsage(t *testing.T) {
	tests := []struct {
		name  string
		usage string
		want  int
	}{
		{
			name:  "deepseek top-level prompt_cache_hit_tokens",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_cache_hit_tokens":80,"prompt_cache_miss_tokens":20}`,
			want:  80,
		},
		{
			name:  "openai prompt_tokens_details.cached_tokens",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":64}}`,
			want:  64,
		},
		{
			name:  "both fields prefer deepseek top-level",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_cache_hit_tokens":77,"prompt_tokens_details":{"cached_tokens":11}}`,
			want:  77,
		},
		{
			name:  "reported zero cache hit remains zero",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_cache_hit_tokens":0,"prompt_cache_miss_tokens":100}`,
			want:  0,
		},
		{
			name:  "providers without cache accounting",
			usage: `{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}`,
			want:  0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":`+tc.usage+`}`)
			}))
			defer srv.Close()
			p := New(Config{BaseURL: srv.URL, Model: "test-model"})
			resp, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
			if err != nil {
				t.Fatalf("Chat: %v", err)
			}
			if resp.Usage.PromptTokens != 100 {
				t.Fatalf("PromptTokens = %d, want 100", resp.Usage.PromptTokens)
			}
			if resp.Usage.CacheHitTokens != tc.want {
				t.Fatalf("CacheHitTokens = %d, want %d", resp.Usage.CacheHitTokens, tc.want)
			}
		})
	}
}
