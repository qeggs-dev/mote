package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
)

func readAnthropicBody(t *testing.T, r *http.Request) (map[string]any, string) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return nil, ""
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Errorf("decode request body: %v", err)
		return nil, string(body)
	}
	return got, string(body)
}

func respondAnthropicJSON(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func anthropicList(t *testing.T, v any, what string) []any {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("%s = %#v, want array", what, v)
	}
	return list
}

func anthropicObject(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	object, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v, want object", what, v)
	}
	return object
}

func TestChatWireRequestAndTextResponse(t *testing.T) {
	var gotMethod, gotPath, gotKey, gotVersion, gotContentType string
	var got map[string]any
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotContentType = r.Header.Get("Content-Type")
		got, rawBody = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL, APIKey: "sk-ant-test", Model: "claude-cfg"})
	resp, err := p.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: "be brief"},
			{Role: llm.RoleSystem, Content: "second system"},
			{Role: llm.RoleUser, Content: "first user"},
			{Role: llm.RoleUser, Content: "second user"},
			{
				Role:      llm.RoleAssistant,
				Content:   "working",
				Reasoning: "do-not-replay-this-thought",
				ToolCalls: []llm.ToolCall{
					{ID: "call_1", Name: "read_file", Arguments: `{"path":"a.txt","offset": 1}`},
					{ID: "call_2", Name: "list_dir", Arguments: ""},
				},
			},
			{Role: llm.RoleTool, Content: "tool-output", ToolCallID: "call_1", Name: "read_file"},
			{Role: llm.RoleTool, Content: "second-output", ToolCallID: "call_2", Name: "list_dir"},
			{Role: llm.RoleUser, Content: "follow up"},
		},
		Tools: []llm.ToolSpec{
			{Name: "read_file", Description: "Read a file", Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`)},
			{Name: "list_dir", Description: "List a directory"},
		},
		MaxOutputTokens: 123,
	})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}

	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages", gotPath)
	}
	if gotKey != "sk-ant-test" {
		t.Errorf("x-api-key = %q, want sk-ant-test", gotKey)
	}
	if gotVersion != "2023-06-01" {
		t.Errorf("anthropic-version = %q, want 2023-06-01", gotVersion)
	}
	if !strings.HasPrefix(gotContentType, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if got["model"] != "claude-cfg" {
		t.Errorf("model = %v, want claude-cfg", got["model"])
	}
	if got["max_tokens"] != float64(123) {
		t.Errorf("max_tokens = %v, want 123", got["max_tokens"])
	}
	if got["system"] != "be brief\n\nsecond system" {
		t.Errorf("system = %q, want joined system texts", got["system"])
	}
	if _, present := got["thinking"]; present {
		t.Errorf("thinking should be omitted for an empty reasoning effort: %#v", got["thinking"])
	}
	if strings.Contains(rawBody, "do-not-replay-this-thought") {
		t.Errorf("outbound request replayed assistant reasoning: %s", rawBody)
	}

	msgs := anthropicList(t, got["messages"], "messages")
	if len(msgs) != 3 {
		t.Fatalf("messages length = %d, want 3: %#v", len(msgs), msgs)
	}
	m0 := anthropicObject(t, msgs[0], "messages[0]")
	if m0["role"] != "user" {
		t.Errorf("messages[0].role = %v, want user", m0["role"])
	}
	b0 := anthropicList(t, m0["content"], "messages[0].content")
	if len(b0) != 2 {
		t.Fatalf("messages[0].content length = %d, want 2 merged blocks", len(b0))
	}
	if block := anthropicObject(t, b0[0], "messages[0].content[0]"); block["type"] != "text" || block["text"] != "first user" {
		t.Errorf("messages[0].content[0] = %#v", block)
	}
	if block := anthropicObject(t, b0[1], "messages[0].content[1]"); block["type"] != "text" || block["text"] != "second user" {
		t.Errorf("messages[0].content[1] = %#v", block)
	}

	m1 := anthropicObject(t, msgs[1], "messages[1]")
	if m1["role"] != "assistant" {
		t.Errorf("messages[1].role = %v, want assistant", m1["role"])
	}
	b1 := anthropicList(t, m1["content"], "messages[1].content")
	if len(b1) != 3 {
		t.Fatalf("messages[1].content length = %d, want 3 blocks", len(b1))
	}
	if block := anthropicObject(t, b1[0], "messages[1].content[0]"); block["type"] != "text" || block["text"] != "working" {
		t.Errorf("messages[1].content[0] = %#v", block)
	}
	use1 := anthropicObject(t, b1[1], "messages[1].content[1]")
	if use1["type"] != "tool_use" || use1["id"] != "call_1" || use1["name"] != "read_file" {
		t.Errorf("messages[1].content[1] = %#v", use1)
	}
	input1 := anthropicObject(t, use1["input"], "tool_use input 0")
	if input1["path"] != "a.txt" || input1["offset"] != float64(1) {
		t.Errorf("tool_use input 0 = %#v", input1)
	}
	use2 := anthropicObject(t, b1[2], "messages[1].content[2]")
	if use2["type"] != "tool_use" || use2["id"] != "call_2" || use2["name"] != "list_dir" {
		t.Errorf("messages[1].content[2] = %#v", use2)
	}
	if input2 := anthropicObject(t, use2["input"], "tool_use input 1"); len(input2) != 0 {
		t.Errorf("tool_use input 1 = %#v, want empty object", input2)
	}

	m2 := anthropicObject(t, msgs[2], "messages[2]")
	if m2["role"] != "user" {
		t.Errorf("messages[2].role = %v, want user", m2["role"])
	}
	b2 := anthropicList(t, m2["content"], "messages[2].content")
	if len(b2) != 3 {
		t.Fatalf("messages[2].content length = %d, want 3 merged blocks", len(b2))
	}
	r0 := anthropicObject(t, b2[0], "messages[2].content[0]")
	if r0["type"] != "tool_result" || r0["tool_use_id"] != "call_1" || r0["content"] != "tool-output" {
		t.Errorf("messages[2].content[0] = %#v", r0)
	}
	r1 := anthropicObject(t, b2[1], "messages[2].content[1]")
	if r1["type"] != "tool_result" || r1["tool_use_id"] != "call_2" || r1["content"] != "second-output" {
		t.Errorf("messages[2].content[1] = %#v", r1)
	}
	if block := anthropicObject(t, b2[2], "messages[2].content[2]"); block["type"] != "text" || block["text"] != "follow up" {
		t.Errorf("messages[2].content[2] = %#v", block)
	}

	tools := anthropicList(t, got["tools"], "tools")
	if len(tools) != 2 {
		t.Fatalf("tools length = %d, want 2", len(tools))
	}
	tool0 := anthropicObject(t, tools[0], "tools[0]")
	if tool0["name"] != "read_file" || tool0["description"] != "Read a file" {
		t.Errorf("tools[0] = %#v", tool0)
	}
	schema0 := anthropicObject(t, tool0["input_schema"], "tools[0].input_schema")
	if schema0["type"] != "object" {
		t.Errorf("tools[0].input_schema.type = %v, want object", schema0["type"])
	}
	if props := anthropicObject(t, schema0["properties"], "tools[0].input_schema.properties"); props["path"] == nil {
		t.Errorf("tools[0].input_schema.properties = %#v", props)
	}
	tool1 := anthropicObject(t, tools[1], "tools[1]")
	minimal := map[string]any{"type": "object", "properties": map[string]any{}}
	if !reflect.DeepEqual(tool1["input_schema"], minimal) {
		t.Errorf("empty input_schema = %#v, want %#v", tool1["input_schema"], minimal)
	}

	if resp.Message.Role != llm.RoleAssistant || resp.Message.Content != "hello" || resp.Message.Reasoning != "" || len(resp.Message.ToolCalls) != 0 {
		t.Errorf("response message = %#v", resp.Message)
	}
	if resp.FinishReason != "end_turn" {
		t.Errorf("finish_reason = %q, want end_turn", resp.FinishReason)
	}
	if resp.Usage != (llm.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}) {
		t.Errorf("usage = %#v", resp.Usage)
	}
}

func TestMessagesEndpointNormalization(t *testing.T) {
	tests := []struct {
		name string
		base string
		want string
	}{
		{"bare host", "https://api.anthropic.com", "https://api.anthropic.com/v1/messages"},
		{"versioned base", "https://api.anthropic.com/v1", "https://api.anthropic.com/v1/messages"},
		{"full endpoint", "https://api.anthropic.com/v1/messages", "https://api.anthropic.com/v1/messages"},
		{"path prefix", "https://proxy.example/anthropic/v1", "https://proxy.example/anthropic/v1/messages"},
		{"unversioned path prefix", "https://proxy.example/anthropic", "https://proxy.example/anthropic/v1/messages"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			base := strings.TrimRight(tc.base, "/")
			if got := messagesEndpoint(base); got != tc.want {
				t.Errorf("messagesEndpoint(%q) = %q, want %q", tc.base, got, tc.want)
			}
		})
	}
}

func TestChatModelOverrideAndOptionalFields(t *testing.T) {
	var got map[string]any
	var gotPath string
	var authValues []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		authValues = r.Header.Values("x-api-key")
		got, _ = readAnthropicBody(t, r)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn"}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL + "/api/v1/", Model: "cfg-model"})
	resp, err := p.Chat(context.Background(), llm.Request{
		Model:    "override-model",
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if gotPath != "/api/v1/messages" {
		t.Errorf("path = %q, want /api/v1/messages", gotPath)
	}
	if got["model"] != "override-model" {
		t.Errorf("model = %v, want override-model", got["model"])
	}
	if got["max_tokens"] != float64(8192) {
		t.Errorf("max_tokens = %v, want 8192 default", got["max_tokens"])
	}
	if len(authValues) != 0 {
		t.Errorf("x-api-key headers = %v, want none when APIKey is empty", authValues)
	}
	if _, present := got["tools"]; present {
		t.Errorf("tools should be omitted when none are supplied")
	}
	if _, present := got["thinking"]; present {
		t.Errorf("thinking should be omitted when reasoning effort is empty")
	}
	if _, present := got["system"]; present {
		t.Errorf("system should be omitted when there are no system messages")
	}
	if resp.Message.Content != "ok" || resp.FinishReason != "end_turn" {
		t.Errorf("response = %#v, finish = %q", resp.Message, resp.FinishReason)
	}
}

func TestChatParsesThinkingTextAndToolUse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		respondAnthropicJSON(t, w, `{
			"content": [
				{"type": "thinking", "thinking": "first thought "},
				{"type": "text", "text": "answer"},
				{"type": "thinking", "thinking": "second thought"},
				{"type": "text", "text": "!"},
				{"type": "tool_use", "id": "toolu_1", "name": "get_weather", "input": {"city": "Paris", "days": 2}},
				{"type": "tool_use", "id": "toolu_2", "name": "noop", "input": {}}
			],
			"stop_reason": "tool_use",
			"usage": {"input_tokens": 10, "output_tokens": 5, "cache_read_input_tokens": 4, "cache_creation_input_tokens": 2}
		}`)
	}))
	defer srv.Close()

	resp, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "weather?"}},
	})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if resp.Message.Role != llm.RoleAssistant {
		t.Errorf("role = %q, want assistant", resp.Message.Role)
	}
	if resp.Message.Content != "answer!" {
		t.Errorf("content = %q, want answer!", resp.Message.Content)
	}
	if resp.Message.Reasoning != "first thought second thought" {
		t.Errorf("reasoning = %q", resp.Message.Reasoning)
	}
	if resp.FinishReason != "tool_use" {
		t.Errorf("finish reason = %q, want tool_use", resp.FinishReason)
	}
	if len(resp.Message.ToolCalls) != 2 {
		t.Fatalf("tool calls = %#v, want 2", resp.Message.ToolCalls)
	}
	want0 := llm.ToolCall{ID: "toolu_1", Name: "get_weather", Arguments: `{"city":"Paris","days":2}`}
	want1 := llm.ToolCall{ID: "toolu_2", Name: "noop", Arguments: "{}"}
	if resp.Message.ToolCalls[0] != want0 || resp.Message.ToolCalls[1] != want1 {
		t.Errorf("tool calls = %#v, want %#v and %#v", resp.Message.ToolCalls, want0, want1)
	}
	wantUsage := llm.Usage{PromptTokens: 16, CompletionTokens: 5, TotalTokens: 21, CacheHitTokens: 4}
	if resp.Usage != wantUsage {
		t.Errorf("usage = %#v, want %#v", resp.Usage, wantUsage)
	}
}

func TestChatMissingContentErrors(t *testing.T) {
	for _, body := range []string{`{}`, `{"content":[],"stop_reason":"end_turn"}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			respondAnthropicJSON(t, w, body)
		}))
		_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{})
		srv.Close()
		if err == nil {
			t.Fatalf("body %s: expected an error for missing content", body)
		}
		if !strings.Contains(err.Error(), "content") {
			t.Errorf("body %s: error = %q, want mention of content", body, err)
		}
	}
}

func TestChatInvalidJSONAndValidation(t *testing.T) {
	if _, err := New(Config{}).Chat(context.Background(), llm.Request{Model: "m"}); err == nil || !strings.Contains(err.Error(), "base URL") {
		t.Errorf("missing base URL error = %v, want base URL error", err)
	}
	if _, err := New(Config{BaseURL: "http://example.invalid"}).Chat(context.Background(), llm.Request{}); err == nil || !strings.Contains(err.Error(), "model") {
		t.Errorf("missing model error = %v, want model error", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		respondAnthropicJSON(t, w, "not-json")
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{}); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("invalid JSON error = %v, want decode response error", err)
	}

	var hits atomic.Int32
	argSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"unexpected"}]}`)
	}))
	defer argSrv.Close()
	_, err := New(Config{BaseURL: argSrv.URL, Model: "m"}).Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "hi"},
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "bad_args", Arguments: "[1,2]"}}},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "tool call") {
		t.Errorf("invalid tool arguments error = %v, want tool call error", err)
	}
	if hits.Load() != 0 {
		t.Errorf("server was called %d times with invalid tool arguments, want 0", hits.Load())
	}
}

func TestChatNon2xxErrorRedactsKey(t *testing.T) {
	const secret = "sk-ant-super-secret-key"
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"rate limit exceeded for `+secret+`"}}`)
	}))
	defer srv.Close()

	_, err := New(Config{BaseURL: srv.URL, APIKey: secret, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err == nil {
		t.Fatal("expected an error for non-2xx response")
	}
	if gotKey != secret {
		t.Errorf("x-api-key = %q, want secret header", gotKey)
	}
	msg := err.Error()
	if !strings.Contains(msg, "429") {
		t.Errorf("error = %q, want HTTP status 429", msg)
	}
	if !strings.Contains(msg, "rate limit exceeded") {
		t.Errorf("error = %q, want response body excerpt", msg)
	}
	if strings.Contains(msg, secret) {
		t.Errorf("error leaked API key: %q", msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Errorf("error = %q, want redaction marker", msg)
	}
}

func TestChatNon2xxTruncatesBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, strings.Repeat("x", 20000))
	}))
	defer srv.Close()

	_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err == nil {
		t.Fatal("expected an error for non-2xx response")
	}
	msg := err.Error()
	if !strings.Contains(msg, "502") {
		t.Errorf("error = %q, want HTTP status 502", msg)
	}
	if !strings.Contains(msg, "truncated") {
		t.Errorf("error = %q, want truncation marker", msg)
	}
	if len(msg) > 4096 {
		t.Errorf("error body was not truncated: %d bytes", len(msg))
	}
}

func TestChatContextCanceledBeforeRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		respondAnthropicJSON(t, w, `{"content":[{"type":"text","text":"x"}]}`)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(ctx, llm.Request{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 {
		t.Errorf("server was called %d times after cancellation, want 0", hits.Load())
	}
}

func TestChatContextCanceledDuringRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()
	_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(ctx, llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestChatContextDeadlineExceeded(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(ctx, llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
}

type anthropicRoundTripFunc func(*http.Request) (*http.Response, error)

func (f anthropicRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatUsesConfiguredHTTPClient(t *testing.T) {
	called := false
	var gotURL, gotKey string
	client := &http.Client{Transport: anthropicRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		gotURL = r.URL.String()
		gotKey = r.Header.Get("x-api-key")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"content":[{"type":"text","text":"via custom client"}],"stop_reason":"end_turn"}`)),
		}, nil
	})}
	resp, err := New(Config{BaseURL: "http://example.test", Model: "m", APIKey: "test-key", HTTPClient: client}).Chat(context.Background(), llm.Request{})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !called {
		t.Error("configured HTTPClient was not used")
	}
	if gotURL != "http://example.test/v1/messages" {
		t.Errorf("URL = %q, want http://example.test/v1/messages", gotURL)
	}
	if gotKey != "test-key" {
		t.Errorf("x-api-key = %q, want test-key", gotKey)
	}
	if resp.Message.Content != "via custom client" {
		t.Errorf("content = %q, want via custom client", resp.Message.Content)
	}
}
