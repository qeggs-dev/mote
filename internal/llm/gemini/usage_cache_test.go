package gemini

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func TestChatUsageMetadataMapping(t *testing.T) {
	tests := []struct {
		name      string
		usageMeta string
		want      llm.Usage
	}{
		{
			name:      "prompt candidates total and cached content",
			usageMeta: `{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120,"cachedContentTokenCount":64}`,
			want:      llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120, CacheHitTokens: 64},
		},
		{
			name:      "provided total is used when nonzero",
			usageMeta: `{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":300,"cachedContentTokenCount":80}`,
			want:      llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 300, CacheHitTokens: 80},
		},
		{
			name:      "zero total falls back to prompt plus candidates",
			usageMeta: `{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":0,"cachedContentTokenCount":0}`,
			want:      llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
		},
		{
			name:      "omitted total falls back to prompt plus candidates",
			usageMeta: `{"promptTokenCount":100,"candidatesTokenCount":20}`,
			want:      llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120},
		},
		{
			name:      "missing usageMetadata stays zero",
			usageMeta: "",
			want:      llm.Usage{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]`
			if tc.usageMeta != "" {
				body += `,"usageMetadata":` + tc.usageMeta
			}
			body += "}"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				respondGeminiJSON(t, w, body)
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
