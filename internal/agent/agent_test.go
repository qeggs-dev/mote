package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
)

// --- fakes ---

type providerFunc func(ctx context.Context, call int, req llm.Request) (llm.Response, error)

type fakeProvider struct {
	mu       sync.Mutex
	calls    int
	requests []llm.Request
	fn       providerFunc
}

func (p *fakeProvider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	call := p.calls
	p.calls++
	p.requests = append(p.requests, cloneRequest(req))
	p.mu.Unlock()
	if p.fn == nil {
		return llm.Response{}, fmt.Errorf("fake provider: unexpected call %d", call)
	}
	return p.fn(ctx, call, req)
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *fakeProvider) request(i int) llm.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests[i]
}

func cloneRequest(req llm.Request) llm.Request {
	out := req
	out.Messages = append([]llm.Message(nil), req.Messages...)
	for i := range out.Messages {
		out.Messages[i].ToolCalls = append([]llm.ToolCall(nil), req.Messages[i].ToolCalls...)
	}
	out.Tools = append([]llm.ToolSpec(nil), req.Tools...)
	return out
}

type fakeStore struct {
	mu      sync.Mutex
	entries []sessionlog.Entry
	next    int64
}

func (s *fakeStore) GetSession(ctx context.Context, id string) (store.Session, error) {
	if err := ctx.Err(); err != nil {
		return store.Session{}, err
	}
	return store.Session{ID: id}, nil
}

// AppendLog is the only write path: the fake keeps an append-only slice of
// the same sessionlog entries the real store persists.
func (s *fakeStore) AppendLog(ctx context.Context, sessionID string, typ sessionlog.Type, data any) (sessionlog.Entry, error) {
	if err := ctx.Err(); err != nil {
		return sessionlog.Entry{}, err
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return sessionlog.Entry{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	e := sessionlog.Entry{Seq: s.next, Type: typ, Time: "2026-01-02T03:04:05Z", Data: raw}
	s.entries = append(s.entries, e)
	return e, nil
}

func (s *fakeStore) ListModelMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return sessionlog.ModelMessages(s.entries)
}

func (s *fakeStore) ListModelMessagesWithReasoning(ctx context.Context, sessionID string) ([]llm.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return sessionlog.ModelMessagesWithReasoning(s.entries, true)
}

// snapshot returns the model-visible projection of the fake log so the
// existing persisted-message assertions keep checking what the model sees.
func (s *fakeStore) snapshot() []llm.Message {
	out, _ := s.ListModelMessages(context.Background(), "")
	return out
}

func (s *fakeStore) logEntries() []sessionlog.Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sessionlog.Entry(nil), s.entries...)
}

type fakeTool struct {
	spec  llm.ToolSpec
	mu    sync.Mutex
	calls []string
	fn    func(ctx context.Context, args json.RawMessage) (string, error)
}

func newFakeTool(name string, fn func(ctx context.Context, args json.RawMessage) (string, error)) *fakeTool {
	return &fakeTool{
		spec: llm.ToolSpec{
			Name:        name,
			Description: "fake " + name,
			Parameters:  json.RawMessage(`{"type":"object"}`),
		},
		fn: fn,
	}
}

func (t *fakeTool) Definition() llm.ToolSpec { return t.spec }

func (t *fakeTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	t.mu.Lock()
	t.calls = append(t.calls, string(args))
	t.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if t.fn != nil {
		return t.fn(ctx, args)
	}
	return t.spec.Name + ":" + string(args), nil
}

func (t *fakeTool) callArgs() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.calls...)
}

// --- helpers ---

func sequence(responses ...llm.Response) providerFunc {
	return func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if call >= len(responses) {
			return llm.Response{}, fmt.Errorf("unexpected provider call %d", call+1)
		}
		return responses[call], nil
	}
}

func textResp(content string, usage llm.Usage) llm.Response {
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, Content: content},
		Usage:   usage,
	}
}

func toolCallsResp(usage llm.Usage, calls ...llm.ToolCall) llm.Response {
	return llm.Response{
		Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: calls},
		Usage:   usage,
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Send did not return after context cancellation")
	}
}

// --- tests ---

func TestNewValidation(t *testing.T) {
	if _, err := agent.New(agent.Options{Store: &fakeStore{}}); err == nil {
		t.Error("New with nil provider: want error, got nil")
	}
	if _, err := agent.New(agent.Options{Provider: &fakeProvider{}}); err == nil {
		t.Error("New with nil store: want error, got nil")
	}
	a, err := agent.New(agent.Options{Provider: &fakeProvider{}, Store: &fakeStore{}, MaxSteps: -3})
	if err != nil || a == nil {
		t.Fatalf("New with valid options: agent=%v err=%v", a, err)
	}
}

func TestSendPlainText(t *testing.T) {
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(textResp("Hello there", llm.Usage{PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10}))}
	a, err := agent.New(agent.Options{Provider: p, Store: st})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.Send(context.Background(), "ses_1", "Hi")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Content != "Hello there" || res.Steps != 1 || res.ToolCalls != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if want := (llm.Usage{PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10}); res.Usage != want {
		t.Fatalf("usage = %+v, want %+v", res.Usage, want)
	}

	if p.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", p.callCount())
	}
	req := p.request(0)
	if len(req.Tools) != 0 {
		t.Errorf("Tools = %d, want none (empty registry)", len(req.Tools))
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != llm.RoleUser || req.Messages[0].Content != "Hi" {
		t.Fatalf("request messages = %+v, want only user Hi", req.Messages)
	}

	msgs := st.snapshot()
	if len(msgs) != 2 {
		t.Fatalf("stored %d messages, want 2: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != llm.RoleUser || msgs[0].Content != "Hi" {
		t.Errorf("stored[0] = %+v", msgs[0])
	}
	if msgs[1].Role != llm.RoleAssistant || msgs[1].Content != "Hello there" {
		t.Errorf("stored[1] = %+v", msgs[1])
	}
}

func TestSendToolLoopAndSystemPrompt(t *testing.T) {
	const systemPrompt = "SYSTEM-RULE: be brief"
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return "echo:" + in.Text, nil
	})
	add := newFakeTool("add", func(ctx context.Context, args json.RawMessage) (string, error) {
		if string(args) != "{}" {
			return "", fmt.Errorf("empty arguments should become {}, got %s", args)
		}
		return "zero", nil
	})
	reg := agent.NewRegistry(echo, add)
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, CacheHitTokens: 7},
			llm.ToolCall{ID: "call_1", Name: "echo", Arguments: `{"text":"hi"}`},
			llm.ToolCall{ID: "call_2", Name: "add", Arguments: ""},
		),
		textResp("All done", llm.Usage{PromptTokens: 20, CompletionTokens: 7, TotalTokens: 27, CacheHitTokens: 14}),
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: reg, SystemPrompt: systemPrompt})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.Send(context.Background(), "ses_tools", "please use tools")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Content != "All done" || res.Steps != 2 || res.ToolCalls != 2 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if want := (llm.Usage{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42, CacheHitTokens: 21}); res.Usage != want {
		t.Fatalf("usage = %+v, want %+v", res.Usage, want)
	}
	if got := echo.callArgs(); len(got) != 1 || got[0] != `{"text":"hi"}` {
		t.Errorf("echo args = %q", got)
	}
	if got := add.callArgs(); len(got) != 1 || got[0] != "{}" {
		t.Errorf("add args = %q, want [{}]", got)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}

	for i := 0; i < 2; i++ {
		req := p.request(i)
		if len(req.Messages) == 0 || req.Messages[0].Role != llm.RoleSystem || req.Messages[0].Content != systemPrompt {
			t.Errorf("request %d: first message = %+v, want system prompt", i, req.Messages[0])
		}
		if len(req.Tools) != 2 || req.Tools[0].Name != "echo" || req.Tools[1].Name != "add" {
			t.Errorf("request %d: tools = %+v, want echo, add", i, req.Tools)
		}
	}

	req2 := p.request(1)
	if len(req2.Messages) != 5 {
		t.Fatalf("second request has %d messages, want 5 (system, user, assistant, tool, tool): %+v", len(req2.Messages), req2.Messages)
	}
	wantRoles := []llm.Role{llm.RoleSystem, llm.RoleUser, llm.RoleAssistant, llm.RoleTool, llm.RoleTool}
	if len(req2.Messages) != len(wantRoles) {
		t.Fatalf("second request len = %d, want %d", len(req2.Messages), len(wantRoles))
	}
	for i, want := range wantRoles {
		if req2.Messages[i].Role != want {
			t.Errorf("second request message %d role = %q, want %q", i, req2.Messages[i].Role, want)
		}
	}
	if len(req2.Messages[2].ToolCalls) != 2 {
		t.Errorf("assistant tool calls in history = %+v", req2.Messages[2].ToolCalls)
	}
	if req2.Messages[3].ToolCallID != "call_1" || req2.Messages[3].Name != "echo" || req2.Messages[3].Content != "echo:hi" {
		t.Errorf("tool history[0] = %+v", req2.Messages[3])
	}
	if req2.Messages[4].ToolCallID != "call_2" || req2.Messages[4].Name != "add" || req2.Messages[4].Content != "zero" {
		t.Errorf("tool history[1] = %+v", req2.Messages[4])
	}

	msgs := st.snapshot()
	wantStored := []llm.Role{llm.RoleUser, llm.RoleAssistant, llm.RoleTool, llm.RoleTool, llm.RoleAssistant}
	if len(msgs) != len(wantStored) {
		t.Fatalf("stored %d messages, want %d: %+v", len(msgs), len(wantStored), msgs)
	}
	for i, want := range wantStored {
		if msgs[i].Role != want {
			t.Errorf("stored[%d] role = %q, want %q", i, msgs[i].Role, want)
		}
		if msgs[i].Role == llm.RoleSystem || strings.Contains(msgs[i].Content, systemPrompt) {
			t.Errorf("system prompt leaked into stored message %d: %+v", i, msgs[i])
		}
	}
	if msgs[1].Content != "" || len(msgs[1].ToolCalls) != 2 {
		t.Errorf("stored assistant tool-call message = %+v", msgs[1])
	}
	if msgs[4].Content != "All done" {
		t.Errorf("stored final assistant content = %q", msgs[4].Content)
	}
}

func TestSendToolErrorsBecomeMessagesAndRecover(t *testing.T) {
	badArgs := newFakeTool("bad_args", nil)
	boom := newFakeTool("boom", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "", errors.New("kaboom")
	})
	reg := agent.NewRegistry(badArgs, boom)
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{PromptTokens: 8, CompletionTokens: 4, TotalTokens: 12},
			llm.ToolCall{ID: "u1", Name: "unknown_tool", Arguments: `{"x":1}`},
			llm.ToolCall{ID: "b1", Name: "bad_args", Arguments: `{not json`},
			llm.ToolCall{ID: "b2", Name: "boom", Arguments: `{"v":1}`},
		),
		textResp("recovered", llm.Usage{PromptTokens: 9, CompletionTokens: 3, TotalTokens: 12}),
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: reg})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.Send(context.Background(), "ses_err", "go")
	if err != nil {
		t.Fatalf("Send must recover from tool errors, got: %v", err)
	}
	if res.Content != "recovered" || res.Steps != 2 || res.ToolCalls != 3 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if want := (llm.Usage{PromptTokens: 17, CompletionTokens: 7, TotalTokens: 24}); res.Usage != want {
		t.Errorf("usage = %+v, want %+v", res.Usage, want)
	}
	if got := badArgs.callArgs(); len(got) != 0 {
		t.Errorf("bad_args should not execute on invalid JSON, calls = %q", got)
	}
	if got := boom.callArgs(); len(got) != 1 || got[0] != `{"v":1}` {
		t.Errorf("boom args = %q", got)
	}

	msgs := st.snapshot()
	if len(msgs) != 6 {
		t.Fatalf("stored %d messages, want 6: %+v", len(msgs), msgs)
	}
	toolMsgs := []llm.Message{msgs[2], msgs[3], msgs[4]}
	for i, m := range toolMsgs {
		if m.Role != llm.RoleTool {
			t.Fatalf("stored[%d] role = %q, want tool", i+2, m.Role)
		}
		if !strings.HasPrefix(m.Content, "error: ") {
			t.Errorf("tool error message %d content = %q, want error: prefix", i, m.Content)
		}
	}
	if toolMsgs[0].ToolCallID != "u1" || toolMsgs[0].Name != "unknown_tool" || !strings.Contains(toolMsgs[0].Content, "unknown tool") {
		t.Errorf("unknown tool message = %+v", toolMsgs[0])
	}
	if toolMsgs[1].ToolCallID != "b1" || toolMsgs[1].Name != "bad_args" || !strings.Contains(toolMsgs[1].Content, "invalid arguments") {
		t.Errorf("bad args message = %+v", toolMsgs[1])
	}
	if toolMsgs[2].ToolCallID != "b2" || toolMsgs[2].Name != "boom" || toolMsgs[2].Content != "error: kaboom" {
		t.Errorf("boom message = %+v", toolMsgs[2])
	}
	if msgs[5].Role != llm.RoleAssistant || msgs[5].Content != "recovered" {
		t.Errorf("final message = %+v", msgs[5])
	}
}

func TestSendMaxSteps(t *testing.T) {
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "ok", nil
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		return toolCallsResp(llm.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
			llm.ToolCall{ID: fmt.Sprintf("c%d", call), Name: "echo", Arguments: `{"n":1}`},
		), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), MaxSteps: 3})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.Send(context.Background(), "ses_max", "loop")
	if err == nil {
		t.Fatal("Send with endless tool calls: want max-steps error, got nil")
	}
	if !strings.Contains(err.Error(), "steps") {
		t.Errorf("max-steps error = %q, want mention of steps", err)
	}
	if p.callCount() != 3 {
		t.Errorf("provider calls = %d, want 3", p.callCount())
	}
	if res.Steps != 3 || res.ToolCalls != 3 {
		t.Errorf("result = %+v, want Steps=3 ToolCalls=3", res)
	}
	if want := (llm.Usage{PromptTokens: 3, CompletionTokens: 3, TotalTokens: 6}); res.Usage != want {
		t.Errorf("usage = %+v, want %+v", res.Usage, want)
	}
	if got := len(echo.callArgs()); got != 3 {
		t.Errorf("tool executed %d times, want 3", got)
	}
	if got := len(st.snapshot()); got != 7 {
		t.Errorf("stored %d messages, want 7 (user + 3 assistant/tool pairs)", got)
	}
}

func TestSendDefaultMaxStepsIsEight(t *testing.T) {
	echo := newFakeTool("echo", nil)
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		return toolCallsResp(llm.Usage{}, llm.ToolCall{ID: "c", Name: "echo", Arguments: "{}"}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: &fakeStore{}, Tools: agent.NewRegistry(echo)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Send(context.Background(), "ses_default", "loop")
	if err == nil {
		t.Fatal("want max-steps error, got nil")
	}
	if p.callCount() != 8 {
		t.Errorf("default MaxSteps: provider calls = %d, want 8", p.callCount())
	}
}

func TestSendProviderErrorReturnsError(t *testing.T) {
	wantErr := errors.New("provider exploded")
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		return llm.Response{}, wantErr
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Send(context.Background(), "ses_provider_err", "hi")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Send error = %v, want wrapped provider error", err)
	}
	if got := len(st.snapshot()); got != 1 {
		t.Errorf("stored %d messages, want only the user message", got)
	}
}

func TestSendCancelledBeforeStart(t *testing.T) {
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(textResp("should not happen", llm.Usage{}))}
	a, err := agent.New(agent.Options{Provider: p, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := a.Send(ctx, "ses_cancel0", "hi")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if p.callCount() != 0 {
		t.Errorf("provider calls = %d, want 0", p.callCount())
	}
	if got := len(st.snapshot()); got != 0 {
		t.Errorf("stored %d messages, want 0", got)
	}
	if res != (agent.Result{}) {
		t.Errorf("result = %+v, want zero", res)
	}
}

func TestSendCancelledDuringProviderCall(t *testing.T) {
	started := make(chan struct{})
	tl := newFakeTool("echo", nil)
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		close(started)
		<-ctx.Done()
		return llm.Response{}, ctx.Err()
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(tl)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var res agent.Result
	var sendErr error
	done := make(chan struct{})
	go func() {
		res, sendErr = a.Send(ctx, "ses_cancel_provider", "hi")
		close(done)
	}()
	<-started
	cancel()
	waitDone(t, done)
	if !errors.Is(sendErr, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", sendErr)
	}
	if p.callCount() != 1 {
		t.Errorf("provider calls = %d, want 1", p.callCount())
	}
	if got := len(tl.callArgs()); got != 0 {
		t.Errorf("tool calls = %d, want 0", got)
	}
	if res.Steps != 0 {
		t.Errorf("Steps = %d, want 0", res.Steps)
	}
	if got := len(st.snapshot()); got != 1 {
		t.Errorf("stored %d messages, want only the user message", got)
	}
}

func TestSendCancelledDuringToolCall(t *testing.T) {
	started := make(chan struct{})
	tl := newFakeTool("blocker", func(ctx context.Context, args json.RawMessage) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{}, llm.ToolCall{ID: "c1", Name: "blocker", Arguments: "{}"}),
		textResp("must not be reached", llm.Usage{}),
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(tl)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var res agent.Result
	var sendErr error
	done := make(chan struct{})
	go func() {
		res, sendErr = a.Send(ctx, "ses_cancel_tool", "go")
		close(done)
	}()
	<-started
	cancel()
	waitDone(t, done)
	if !errors.Is(sendErr, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", sendErr)
	}
	if p.callCount() != 1 {
		t.Errorf("provider calls = %d, want 1 (no new call after cancel)", p.callCount())
	}
	if got := len(tl.callArgs()); got != 1 {
		t.Errorf("tool calls = %d, want 1", got)
	}
	if res.Steps != 1 || res.ToolCalls != 1 {
		t.Errorf("result = %+v, want Steps=1 ToolCalls=1", res)
	}
	if got := len(st.snapshot()); got != 2 {
		t.Errorf("stored %d messages, want user + assistant only", got)
	}
}

func TestSendCancelledJustAfterToolStopsNextProviderCall(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tl := newFakeTool("canceller", func(toolCtx context.Context, args json.RawMessage) (string, error) {
		cancel()
		return "late result", nil
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{}, llm.ToolCall{ID: "c1", Name: "canceller", Arguments: "{}"}),
		textResp("must not be reached", llm.Usage{}),
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(tl)})
	if err != nil {
		t.Fatal(err)
	}
	_, sendErr := a.Send(ctx, "ses_cancel_after_tool", "go")
	if !errors.Is(sendErr, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", sendErr)
	}
	if p.callCount() != 1 {
		t.Errorf("provider calls = %d, want 1 (no new call after cancel)", p.callCount())
	}
	if got := len(st.snapshot()); got != 2 {
		t.Errorf("stored %d messages, want user + assistant only", got)
	}
}

func TestSendAppendsAuditLogButOnlyProjectsVisibleContext(t *testing.T) {
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		var in map[string]string
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return "echo:" + in["text"], nil
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		llm.Response{
			Message: llm.Message{
				Role:      llm.RoleAssistant,
				Content:   "working",
				Reasoning: "PRIVATE_REASONING_STEP",
				ToolCalls: []llm.ToolCall{{ID: "call_echo", Name: "echo", Arguments: "{\"description\":\"Echo hi for the user\",\"text\":\"hi\"}"}},
			},
			FinishReason: "tool_calls",
			Usage:        llm.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
		},
		llm.Response{
			Message:      llm.Message{Role: llm.RoleAssistant, Content: "finished", Reasoning: "FINAL_PRIVATE_THOUGHT"},
			FinishReason: "stop",
			Usage:        llm.Usage{PromptTokens: 7, CompletionTokens: 1, TotalTokens: 8},
		},
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_log", "please echo")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Content != "finished" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}

	entries := st.logEntries()
	wantTypes := []sessionlog.Type{
		sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant,
	}
	if len(entries) != len(wantTypes) {
		t.Fatalf("log entries = %d, want %d: %+v", len(entries), len(wantTypes), entries)
	}
	for i, typ := range wantTypes {
		if entries[i].Seq != int64(i+1) || entries[i].Type != typ {
			t.Errorf("entry %d = seq %d type %s, want seq %d type %s", i, entries[i].Seq, entries[i].Type, i+1, typ)
		}
	}
	var firstAssistant sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(entries[1], &firstAssistant); err != nil {
		t.Fatal(err)
	}
	if firstAssistant.Reasoning != "PRIVATE_REASONING_STEP" || firstAssistant.Content != "working" || len(firstAssistant.ToolCalls) != 1 || firstAssistant.ToolCalls[0].ID != "call_echo" {
		t.Errorf("first assistant entry = %+v", firstAssistant)
	}
	if firstAssistant.FinishReason != "tool_calls" || firstAssistant.Usage == nil || firstAssistant.Usage.TotalTokens != 5 {
		t.Errorf("assistant metadata = %+v", firstAssistant)
	}
	var call sessionlog.ToolCallData
	if err := sessionlog.DecodeData(entries[2], &call); err != nil {
		t.Fatal(err)
	}
	if call.CallID != "call_echo" || call.Name != "echo" || call.Arguments != "{\"description\":\"Echo hi for the user\",\"text\":\"hi\"}" {
		t.Errorf("tool/call entry = %+v", call)
	}
	var toolResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(entries[3], &toolResult); err != nil {
		t.Fatal(err)
	}
	if toolResult.CallID != "call_echo" || toolResult.Name != "echo" || toolResult.Content != "Purpose: Echo hi for the user\necho:hi" || toolResult.IsError {
		t.Errorf("tool/result entry = %+v", toolResult)
	}
	var final sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(entries[4], &final); err != nil {
		t.Fatal(err)
	}
	if final.Content != "finished" || final.Reasoning != "FINAL_PRIVATE_THOUGHT" || len(final.ToolCalls) != 0 {
		t.Errorf("final assistant entry = %+v", final)
	}

	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
	// The second request contains the model-visible projection only: user,
	// assistant content+tool_calls, tool result. No reasoning or tool/call line.
	req := p.request(1)
	if len(req.Messages) != 3 {
		t.Fatalf("second request messages = %d, want 3: %+v", len(req.Messages), req.Messages)
	}
	for i, m := range req.Messages {
		if m.Reasoning != "" {
			t.Errorf("request[%d] message carries reasoning %q", i, m.Reasoning)
		}
	}
	if req.Messages[1].Role != llm.RoleAssistant || len(req.Messages[1].ToolCalls) != 1 || req.Messages[1].Content != "working" {
		t.Errorf("request assistant message = %+v", req.Messages[1])
	}
	if req.Messages[2].Role != llm.RoleTool || req.Messages[2].ToolCallID != "call_echo" || req.Messages[2].Content != "Purpose: Echo hi for the user\necho:hi" {
		t.Errorf("request tool message = %+v", req.Messages[2])
	}
	raw, _ := json.Marshal(req.Messages)
	if strings.Contains(string(raw), "PRIVATE_REASONING_STEP") || strings.Contains(string(raw), "FINAL_PRIVATE_THOUGHT") || strings.Contains(string(raw), "reasoning") {
		t.Errorf("provider request leaked reasoning: %s", raw)
	}
}

// TestSendRecordsProviderDurationAndCacheUsage pins the timing and cache fields
// that feed the WebUI session statistics bar.
func TestSendRecordsProviderDurationAndCacheUsage(t *testing.T) {
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		time.Sleep(12 * time.Millisecond)
		return textResp("cached reply", llm.Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110, CacheHitTokens: 80}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_stats", "hello")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Usage.CacheHitTokens != 80 {
		t.Fatalf("result CacheHitTokens = %d, want 80", res.Usage.CacheHitTokens)
	}
	var assistant sessionlog.AssistantMessageData
	found := false
	for _, entry := range st.logEntries() {
		if entry.Type != sessionlog.TypeAssistant {
			continue
		}
		if err := sessionlog.DecodeData(entry, &assistant); err != nil {
			t.Fatal(err)
		}
		found = true
	}
	if !found {
		t.Fatal("no assistant message was logged")
	}
	if assistant.Usage == nil || assistant.Usage.CacheHitTokens != 80 {
		t.Fatalf("logged usage = %+v, want cache hit 80", assistant.Usage)
	}
	if assistant.DurationMs <= 0 {
		t.Fatalf("logged duration_ms = %d, want positive", assistant.DurationMs)
	}
}

// TestSendWithSteerInjectsAtStepBoundary covers a steer that arrives during a
// provider call whose response had no tool calls: it must still be appended as
// a user/message and trigger another provider step before the turn finishes.
func TestSendWithSteerInjectsAtStepBoundary(t *testing.T) {
	st := &fakeStore{}
	steer := make(chan string, 1)
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if call == 0 {
			steer <- "also check notes.txt"
			return textResp("first answer", llm.Usage{PromptTokens: 4, CompletionTokens: 2, TotalTokens: 6}), nil
		}
		return textResp("handled steer", llm.Usage{PromptTokens: 9, CompletionTokens: 3, TotalTokens: 12}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.SendWithSteer(context.Background(), "ses_steer", "start", steer)
	if err != nil {
		t.Fatalf("SendWithSteer: %v", err)
	}
	if res.Content != "handled steer" || res.Steps != 2 || p.callCount() != 2 {
		t.Fatalf("result = %+v, provider calls=%d", res, p.callCount())
	}
	entries := st.logEntries()
	if len(entries) != 4 || entries[0].Type != sessionlog.TypeUser || entries[1].Type != sessionlog.TypeAssistant || entries[2].Type != sessionlog.TypeUser || entries[3].Type != sessionlog.TypeAssistant {
		t.Fatalf("steer log order = %+v", entries)
	}
	var steered sessionlog.UserMessageData
	if err := sessionlog.DecodeData(entries[2], &steered); err != nil || steered.Text != "also check notes.txt" {
		t.Fatalf("steered user entry = %+v, err=%v", steered, err)
	}
	second := p.request(1)
	found := false
	for _, m := range second.Messages {
		if m.Role == llm.RoleUser && m.Content == "also check notes.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("second provider request missing steered message: %+v", second.Messages)
	}
}
