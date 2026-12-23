package openai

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

func decodeBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request body: %v", err)
		return nil
	}
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Errorf("decode request body: %v", err)
		return nil
	}
	return got
}

func respondJSON(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func TestChatWireRequestAndTextResponse(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotContentType string
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		got = decodeBody(t, r)
		respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL + "/v1/", APIKey: "sk-test", Model: "cfg-model"})
	resp, err := p.Chat(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: "be brief"},
			{Role: llm.RoleUser, Content: "hi"},
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "read_file", Arguments: `{"path":"a.txt"}`}}},
			{Role: llm.RoleTool, Content: "tool-output", ToolCallID: "call_1", Name: "read_file"},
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
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path = %q, want /v1/chat/completions", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want Bearer sk-test", gotAuth)
	}
	if !strings.HasPrefix(gotContentType, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if got["model"] != "cfg-model" {
		t.Errorf("model = %v, want cfg-model", got["model"])
	}
	if got["stream"] != false {
		t.Errorf("stream = %v, want false", got["stream"])
	}
	if got["max_tokens"] != float64(123) {
		t.Errorf("max_tokens = %v, want 123", got["max_tokens"])
	}

	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 4 {
		t.Fatalf("messages = %#v, want 4 entries", got["messages"])
	}
	m0 := msgs[0].(map[string]any)
	if m0["role"] != "system" || m0["content"] != "be brief" {
		t.Errorf("messages[0] = %#v", m0)
	}
	m1 := msgs[1].(map[string]any)
	if m1["role"] != "user" || m1["content"] != "hi" {
		t.Errorf("messages[1] = %#v", m1)
	}
	m2 := msgs[2].(map[string]any)
	if m2["role"] != "assistant" {
		t.Errorf("messages[2].role = %v, want assistant", m2["role"])
	}
	toolCalls, ok := m2["tool_calls"].([]any)
	if !ok || len(toolCalls) != 1 {
		t.Fatalf("messages[2].tool_calls = %#v, want one entry", m2["tool_calls"])
	}
	tc := toolCalls[0].(map[string]any)
	if tc["id"] != "call_1" || tc["type"] != "function" {
		t.Errorf("tool call = %#v", tc)
	}
	fn, ok := tc["function"].(map[string]any)
	if !ok || fn["name"] != "read_file" || fn["arguments"] != `{"path":"a.txt"}` {
		t.Errorf("tool call function = %#v", tc["function"])
	}
	m3 := msgs[3].(map[string]any)
	if m3["role"] != "tool" || m3["content"] != "tool-output" || m3["tool_call_id"] != "call_1" {
		t.Errorf("messages[3] = %#v", m3)
	}

	tools, ok := got["tools"].([]any)
	if !ok || len(tools) != 2 {
		t.Fatalf("tools = %#v, want 2 entries", got["tools"])
	}
	t0 := tools[0].(map[string]any)
	if t0["type"] != "function" {
		t.Errorf("tools[0].type = %v, want function", t0["type"])
	}
	t0fn := t0["function"].(map[string]any)
	if t0fn["name"] != "read_file" || t0fn["description"] != "Read a file" {
		t.Errorf("tools[0].function = %#v", t0fn)
	}
	t0params, ok := t0fn["parameters"].(map[string]any)
	if !ok || t0params["type"] != "object" {
		t.Errorf("tools[0].function.parameters = %#v", t0fn["parameters"])
	}
	props, ok := t0params["properties"].(map[string]any)
	if !ok || props["path"] == nil {
		t.Errorf("tools[0].function.parameters.properties = %#v", t0params["properties"])
	}
	t1 := tools[1].(map[string]any)
	t1fn := t1["function"].(map[string]any)
	wantMinimal := map[string]any{"type": "object", "properties": map[string]any{}}
	if !reflect.DeepEqual(t1fn["parameters"], wantMinimal) {
		t.Errorf("empty parameters = %#v, want %#v", t1fn["parameters"], wantMinimal)
	}

	if resp.Message.Role != llm.RoleAssistant || resp.Message.Content != "hello" {
		t.Errorf("response message = %#v", resp.Message)
	}
	if resp.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop", resp.FinishReason)
	}
	if resp.Usage != (llm.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}) {
		t.Errorf("usage = %#v", resp.Usage)
	}
}

func TestChatModelOverrideAndOptionalFields(t *testing.T) {
	var got map[string]any
	var authValues []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authValues = r.Header.Values("Authorization")
		got = decodeBody(t, r)
		respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL, Model: "cfg-model"})
	resp, err := p.Chat(context.Background(), llm.Request{
		Model:    "override-model",
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if got["model"] != "override-model" {
		t.Errorf("model = %v, want override-model", got["model"])
	}
	if got["stream"] != false {
		t.Errorf("stream = %v, want false", got["stream"])
	}
	if len(authValues) != 0 {
		t.Errorf("Authorization headers = %v, want none when APIKey is empty", authValues)
	}
	if _, present := got["tools"]; present {
		t.Errorf("tools should be omitted when none are supplied")
	}
	if resp.Message.Content != "ok" {
		t.Errorf("content = %q, want ok", resp.Message.Content)
	}
}

func TestChatParsesToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_a","type":"function","function":{"name":"write_file","arguments":"{\"path\":\"x\"}"}},{"id":"call_b","type":"function","function":{"name":"list_dir","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL, Model: "m"})
	resp, err := p.Chat(context.Background(), llm.Request{Messages: []llm.Message{{Role: llm.RoleUser, Content: "go"}}})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if resp.Message.Role != llm.RoleAssistant {
		t.Errorf("role = %q, want assistant", resp.Message.Role)
	}
	if resp.Message.Content != "" {
		t.Errorf("content = %q, want empty", resp.Message.Content)
	}
	if resp.FinishReason != "tool_calls" {
		t.Errorf("finish_reason = %q, want tool_calls", resp.FinishReason)
	}
	if len(resp.Message.ToolCalls) != 2 {
		t.Fatalf("tool calls = %#v, want 2", resp.Message.ToolCalls)
	}
	want0 := llm.ToolCall{ID: "call_a", Name: "write_file", Arguments: `{"path":"x"}`}
	want1 := llm.ToolCall{ID: "call_b", Name: "list_dir", Arguments: "{}"}
	if resp.Message.ToolCalls[0] != want0 {
		t.Errorf("tool call 0 = %#v, want %#v", resp.Message.ToolCalls[0], want0)
	}
	if resp.Message.ToolCalls[1] != want1 {
		t.Errorf("tool call 1 = %#v, want %#v", resp.Message.ToolCalls[1], want1)
	}
	if resp.Usage != (llm.Usage{PromptTokens: 10, CompletionTokens: 4, TotalTokens: 14}) {
		t.Errorf("usage = %#v", resp.Usage)
	}
}

func TestChatEmptyChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respondJSON(t, w, `{"choices":[]}`)
	}))
	defer srv.Close()

	_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err == nil {
		t.Fatal("expected an error for empty choices")
	}
	if !strings.Contains(err.Error(), "choices") {
		t.Errorf("error = %q, want mention of choices", err)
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
		respondJSON(t, w, `not-json`)
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{}); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("invalid JSON error = %v, want decode response error", err)
	}
}

func TestChatNon2xxErrorRedactsKey(t *testing.T) {
	const secret = "sk-super-secret-key"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"rate limit exceeded for `+secret+`"}}`)
	}))
	defer srv.Close()

	_, err := New(Config{BaseURL: srv.URL, APIKey: secret, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err == nil {
		t.Fatal("expected an error for non-2xx response")
	}
	if gotAuth != "Bearer "+secret {
		t.Errorf("Authorization = %q, want Bearer secret", gotAuth)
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
		io.WriteString(w, strings.Repeat("x", 20000))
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
		respondJSON(t, w, `{"choices":[{"message":{"content":"x"}}]}`)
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatUsesConfiguredHTTPClient(t *testing.T) {
	called := false
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		if r.URL.String() != "http://example.test/chat/completions" {
			t.Errorf("URL = %q, want http://example.test/chat/completions", r.URL.String())
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"via custom client"},"finish_reason":"stop"}]}`)),
		}, nil
	})}
	resp, err := New(Config{BaseURL: "http://example.test", Model: "m", HTTPClient: client}).Chat(context.Background(), llm.Request{})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !called {
		t.Error("configured HTTPClient was not used")
	}
	if resp.Message.Content != "via custom client" {
		t.Errorf("content = %q, want via custom client", resp.Message.Content)
	}
}
