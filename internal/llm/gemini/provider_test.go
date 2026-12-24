package gemini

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

func readGeminiBody(t *testing.T, r *http.Request) (map[string]any, string) {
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

func respondGeminiJSON(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func geminiList(t *testing.T, v any, what string) []any {
	t.Helper()
	list, ok := v.([]any)
	if !ok {
		t.Fatalf("%s = %#v, want array", what, v)
	}
	return list
}

func geminiObject(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	object, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s = %#v, want object", what, v)
	}
	return object
}

func TestChatWireRequestAndTextResponse(t *testing.T) {
	var gotMethod, gotPath, gotKey, gotContentType, gotQuery string
	var got map[string]any
	var rawBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-goog-api-key")
		gotContentType = r.Header.Get("Content-Type")
		gotQuery = r.URL.RawQuery
		got, rawBody = readGeminiBody(t, r)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5}}`)
	}))
	defer srv.Close()

	p := New(Config{BaseURL: srv.URL, APIKey: "goog-secret", Model: "gemini-cfg"})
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
	if gotPath != "/v1beta/models/gemini-cfg:generateContent" {
		t.Errorf("path = %q, want /v1beta/models/gemini-cfg:generateContent", gotPath)
	}
	if gotKey != "goog-secret" {
		t.Errorf("x-goog-api-key = %q, want goog-secret", gotKey)
	}
	if gotQuery != "" {
		t.Errorf("query = %q, want API key and other secrets kept out of the URL", gotQuery)
	}
	if !strings.HasPrefix(gotContentType, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if strings.Contains(rawBody, "do-not-replay-this-thought") {
		t.Errorf("outbound request replayed assistant reasoning: %s", rawBody)
	}

	sys := geminiObject(t, got["systemInstruction"], "systemInstruction")
	sysParts := geminiList(t, sys["parts"], "systemInstruction.parts")
	if len(sysParts) != 1 {
		t.Fatalf("systemInstruction.parts length = %d, want 1", len(sysParts))
	}
	if part := geminiObject(t, sysParts[0], "systemInstruction.parts[0]"); part["text"] != "be brief\n\nsecond system" {
		t.Errorf("systemInstruction.parts[0] = %#v", part)
	}

	contents := geminiList(t, got["contents"], "contents")
	if len(contents) != 3 {
		t.Fatalf("contents length = %d, want 3 merged contents: %#v", len(contents), contents)
	}
	c0 := geminiObject(t, contents[0], "contents[0]")
	if c0["role"] != "user" {
		t.Errorf("contents[0].role = %v, want user", c0["role"])
	}
	p0 := geminiList(t, c0["parts"], "contents[0].parts")
	if len(p0) != 2 {
		t.Fatalf("contents[0].parts length = %d, want 2", len(p0))
	}
	if part := geminiObject(t, p0[0], "contents[0].parts[0]"); part["text"] != "first user" {
		t.Errorf("contents[0].parts[0] = %#v", part)
	}
	if part := geminiObject(t, p0[1], "contents[0].parts[1]"); part["text"] != "second user" {
		t.Errorf("contents[0].parts[1] = %#v", part)
	}

	c1 := geminiObject(t, contents[1], "contents[1]")
	if c1["role"] != "model" {
		t.Errorf("contents[1].role = %v, want model", c1["role"])
	}
	p1 := geminiList(t, c1["parts"], "contents[1].parts")
	if len(p1) != 3 {
		t.Fatalf("contents[1].parts length = %d, want 3", len(p1))
	}
	if part := geminiObject(t, p1[0], "contents[1].parts[0]"); part["text"] != "working" {
		t.Errorf("contents[1].parts[0] = %#v", part)
	}
	fc1 := geminiObject(t, geminiObject(t, p1[1], "contents[1].parts[1]")["functionCall"], "contents[1].parts[1].functionCall")
	if fc1["name"] != "read_file" {
		t.Errorf("functionCall 0 name = %v, want read_file", fc1["name"])
	}
	args1 := geminiObject(t, fc1["args"], "functionCall 0 args")
	if args1["path"] != "a.txt" || args1["offset"] != float64(1) {
		t.Errorf("functionCall 0 args = %#v", args1)
	}
	fc2 := geminiObject(t, geminiObject(t, p1[2], "contents[1].parts[2]")["functionCall"], "contents[1].parts[2].functionCall")
	if fc2["name"] != "list_dir" {
		t.Errorf("functionCall 1 name = %v, want list_dir", fc2["name"])
	}
	if args2 := geminiObject(t, fc2["args"], "functionCall 1 args"); len(args2) != 0 {
		t.Errorf("functionCall 1 args = %#v, want empty object", args2)
	}

	c2 := geminiObject(t, contents[2], "contents[2]")
	if c2["role"] != "user" {
		t.Errorf("contents[2].role = %v, want user", c2["role"])
	}
	p2 := geminiList(t, c2["parts"], "contents[2].parts")
	if len(p2) != 3 {
		t.Fatalf("contents[2].parts length = %d, want 3", len(p2))
	}
	fr0 := geminiObject(t, geminiObject(t, p2[0], "contents[2].parts[0]")["functionResponse"], "functionResponse 0")
	if fr0["name"] != "read_file" {
		t.Errorf("functionResponse 0 name = %v, want read_file", fr0["name"])
	}
	if response := geminiObject(t, fr0["response"], "functionResponse 0 response"); response["content"] != "tool-output" {
		t.Errorf("functionResponse 0 response = %#v", response)
	}
	fr1 := geminiObject(t, geminiObject(t, p2[1], "contents[2].parts[1]")["functionResponse"], "functionResponse 1")
	if fr1["name"] != "list_dir" {
		t.Errorf("functionResponse 1 name = %v, want list_dir", fr1["name"])
	}
	if response := geminiObject(t, fr1["response"], "functionResponse 1 response"); response["content"] != "second-output" {
		t.Errorf("functionResponse 1 response = %#v", response)
	}
	if part := geminiObject(t, p2[2], "contents[2].parts[2]"); part["text"] != "follow up" {
		t.Errorf("contents[2].parts[2] = %#v", part)
	}

	tools := geminiList(t, got["tools"], "tools")
	if len(tools) != 1 {
		t.Fatalf("tools length = %d, want 1 function declaration group", len(tools))
	}
	decls := geminiList(t, geminiObject(t, tools[0], "tools[0]")["functionDeclarations"], "functionDeclarations")
	if len(decls) != 2 {
		t.Fatalf("functionDeclarations length = %d, want 2", len(decls))
	}
	decl0 := geminiObject(t, decls[0], "functionDeclarations[0]")
	if decl0["name"] != "read_file" || decl0["description"] != "Read a file" {
		t.Errorf("functionDeclarations[0] = %#v", decl0)
	}
	params0 := geminiObject(t, decl0["parameters"], "functionDeclarations[0].parameters")
	if params0["type"] != "object" {
		t.Errorf("parameters.type = %v, want object", params0["type"])
	}
	if props := geminiObject(t, params0["properties"], "parameters.properties"); props["path"] == nil {
		t.Errorf("parameters.properties = %#v", props)
	}
	decl1 := geminiObject(t, decls[1], "functionDeclarations[1]")
	minimal := map[string]any{"type": "object", "properties": map[string]any{}}
	if !reflect.DeepEqual(decl1["parameters"], minimal) {
		t.Errorf("empty parameters = %#v, want %#v", decl1["parameters"], minimal)
	}

	gc := geminiObject(t, got["generationConfig"], "generationConfig")
	if gc["maxOutputTokens"] != float64(123) {
		t.Errorf("generationConfig.maxOutputTokens = %v, want 123", gc["maxOutputTokens"])
	}
	if _, present := gc["thinkingConfig"]; present {
		t.Errorf("thinkingConfig should be omitted when reasoning effort is empty")
	}

	if resp.Message.Role != llm.RoleAssistant || resp.Message.Content != "hello" || resp.Message.Reasoning != "" || len(resp.Message.ToolCalls) != 0 {
		t.Errorf("response message = %#v", resp.Message)
	}
	if resp.FinishReason != "STOP" {
		t.Errorf("finish_reason = %q, want STOP", resp.FinishReason)
	}
	if resp.Usage != (llm.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}) {
		t.Errorf("usage = %#v", resp.Usage)
	}
}

func TestGenerateContentEndpointNormalization(t *testing.T) {
	tests := []struct {
		name  string
		base  string
		model string
		want  string
	}{
		{
			name:  "bare host gets v1beta",
			base:  "https://generativelanguage.googleapis.com",
			model: "gemini-2.5-flash",
			want:  "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
		},
		{
			name:  "v1beta base",
			base:  "https://generativelanguage.googleapis.com/v1beta/",
			model: "gemini-2.5-flash",
			want:  "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent",
		},
		{
			name:  "v1 base",
			base:  "https://generativelanguage.googleapis.com/v1/",
			model: "gemini-2.5-flash",
			want:  "https://generativelanguage.googleapis.com/v1/models/gemini-2.5-flash:generateContent",
		},
		{
			name:  "base path prefix gets v1beta",
			base:  "https://proxy.example/gemini",
			model: "gemini-2.5-flash",
			want:  "https://proxy.example/gemini/v1beta/models/gemini-2.5-flash:generateContent",
		},
		{
			name:  "model is escaped as a path segment",
			base:  "https://proxy.example/gemini/",
			model: "gemini 2.5/pro",
			want:  "https://proxy.example/gemini/v1beta/models/gemini%202.5%2Fpro:generateContent",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := generateContentEndpoint(tc.base, tc.model); got != tc.want {
				t.Errorf("endpoint = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestChatEscapesModelInRequestPath(t *testing.T) {
	var gotURI, gotEscapedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.RequestURI
		gotEscapedPath = r.URL.EscapedPath()
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()

	resp, err := New(Config{BaseURL: srv.URL, Model: "models/gemini 2.5"}).Chat(context.Background(), llm.Request{})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	wantPath := "/v1beta/models/models%2Fgemini%202.5:generateContent"
	if gotEscapedPath != wantPath {
		t.Errorf("escaped path = %q, want %q", gotEscapedPath, wantPath)
	}
	if gotURI != wantPath {
		t.Errorf("request URI = %q, want %q", gotURI, wantPath)
	}
	if resp.Message.Content != "ok" {
		t.Errorf("content = %q, want ok", resp.Message.Content)
	}
}

func TestChatModelOverrideAndOptionalFields(t *testing.T) {
	tests := []struct {
		name string
		base string
		want string
	}{
		{"bare", "", "/v1beta/models/override-model:generateContent"},
		{"trailing slash", "/", "/v1beta/models/override-model:generateContent"},
		{"v1beta", "/v1beta/", "/v1beta/models/override-model:generateContent"},
		{"v1beta no slash", "/v1beta", "/v1beta/models/override-model:generateContent"},
		{"v1", "/v1/", "/v1/models/override-model:generateContent"},
		{"path prefix", "/gemini", "/gemini/v1beta/models/override-model:generateContent"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			var gotPath string
			var keyValues []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				keyValues = r.Header.Values("x-goog-api-key")
				got, _ = readGeminiBody(t, r)
				respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`)
			}))

			p := New(Config{BaseURL: srv.URL + tc.base, Model: "cfg-model"})
			resp, err := p.Chat(context.Background(), llm.Request{
				Model:    "override-model",
				Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}},
			})
			srv.Close()
			if err != nil {
				t.Fatalf("Chat returned error: %v", err)
			}
			if gotPath != tc.want {
				t.Errorf("path = %q, want %q", gotPath, tc.want)
			}
			if len(keyValues) != 0 {
				t.Errorf("x-goog-api-key headers = %v, want none when APIKey is empty", keyValues)
			}
			if _, present := got["tools"]; present {
				t.Errorf("tools should be omitted when none are supplied")
			}
			if _, present := got["systemInstruction"]; present {
				t.Errorf("systemInstruction should be omitted when there are no system messages")
			}
			if _, present := got["generationConfig"]; present {
				t.Errorf("generationConfig should be omitted without max tokens or reasoning effort")
			}
			if resp.Message.Content != "ok" || resp.FinishReason != "STOP" {
				t.Errorf("response = %#v, finish = %q", resp.Message, resp.FinishReason)
			}
		})
	}
}

func TestChatParsesThinkingTextAndFunctionCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		respondGeminiJSON(t, w, `{
			"candidates": [{
				"content": {
					"role": "model",
					"parts": [
						{"text": "first thought ", "thought": true},
						{"text": "answer"},
						{"text": "second thought", "thought": true},
						{"text": "!"},
						{"functionCall": {"name": "get_weather", "args": {"city": "Paris", "days": 2}}},
						{"functionCall": {"name": "noop", "args": {}}}
					]
				},
				"finishReason": "STOP"
			}],
			"usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 17, "cachedContentTokenCount": 4}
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
		t.Errorf("reasoning = %q, want concatenated thought text", resp.Message.Reasoning)
	}
	if resp.FinishReason != "STOP" {
		t.Errorf("finish reason = %q, want STOP", resp.FinishReason)
	}
	if len(resp.Message.ToolCalls) != 2 {
		t.Fatalf("tool calls = %#v, want 2", resp.Message.ToolCalls)
	}
	want0 := llm.ToolCall{ID: "gemini_call_1", Name: "get_weather", Arguments: `{"city":"Paris","days":2}`}
	want1 := llm.ToolCall{ID: "gemini_call_2", Name: "noop", Arguments: "{}"}
	if resp.Message.ToolCalls[0] != want0 || resp.Message.ToolCalls[1] != want1 {
		t.Errorf("tool calls = %#v, want %#v and %#v", resp.Message.ToolCalls, want0, want1)
	}
	wantUsage := llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 17, CacheHitTokens: 4}
	if resp.Usage != wantUsage {
		t.Errorf("usage = %#v, want %#v", resp.Usage, wantUsage)
	}
}

func TestChatMissingCandidatesOrContentErrors(t *testing.T) {
	tests := []struct {
		body string
		want string
	}{
		{`{}`, "candidates"},
		{`{"candidates":[]}`, "candidates"},
		{`{"candidates":[{"finishReason":"STOP"}]}`, "content"},
		{`{"candidates":[{"content":null}]}`, "content"},
		{`{"candidates":[{"content":{"parts":[]}}]}`, "content"},
	}
	for _, tc := range tests {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			respondGeminiJSON(t, w, tc.body)
		}))
		_, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{})
		srv.Close()
		if err == nil {
			t.Fatalf("body %s: expected an error for missing candidates or content", tc.body)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("body %s: error = %q, want mention of %s", tc.body, err, tc.want)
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
		respondGeminiJSON(t, w, "not-json")
	}))
	defer srv.Close()
	if _, err := New(Config{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), llm.Request{}); err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Errorf("invalid JSON error = %v, want decode response error", err)
	}

	var hits atomic.Int32
	argSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"unexpected"}]}}]}`)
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
	const secret = "goog-super-secret-key"
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-goog-api-key")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"message":"rate limit exceeded for `+secret+`"}}`)
	}))
	defer srv.Close()

	_, err := New(Config{BaseURL: srv.URL, APIKey: secret, Model: "m"}).Chat(context.Background(), llm.Request{})
	if err == nil {
		t.Fatal("expected an error for non-2xx response")
	}
	if gotKey != secret {
		t.Errorf("x-goog-api-key = %q, want secret header", gotKey)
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
		respondGeminiJSON(t, w, `{"candidates":[{"content":{"parts":[{"text":"x"}]}}]}`)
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

type geminiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f geminiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatUsesConfiguredHTTPClient(t *testing.T) {
	called := false
	var gotURL, gotKey string
	client := &http.Client{Transport: geminiRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		gotURL = r.URL.String()
		gotKey = r.Header.Get("x-goog-api-key")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"via custom client"}]},"finishReason":"STOP"}]}`)),
		}, nil
	})}
	resp, err := New(Config{BaseURL: "http://example.test", Model: "m", APIKey: "test-key", HTTPClient: client}).Chat(context.Background(), llm.Request{})
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	if !called {
		t.Error("configured HTTPClient was not used")
	}
	if gotURL != "http://example.test/v1beta/models/m:generateContent" {
		t.Errorf("URL = %q, want http://example.test/v1beta/models/m:generateContent", gotURL)
	}
	if gotKey != "test-key" {
		t.Errorf("x-goog-api-key = %q, want test-key", gotKey)
	}
	if resp.Message.Content != "via custom client" {
		t.Errorf("content = %q, want via custom client", resp.Message.Content)
	}
}
