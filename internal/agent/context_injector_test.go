package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

type contextInjectorCall struct {
	sessionID string
	tools     []string
}

type fakeContextInjector struct {
	mu    sync.Mutex
	calls []contextInjectorCall
	fn    func(call int, sessionID string, tools []string) ([]llm.Message, error)
}

func (f *fakeContextInjector) ContextMessages(ctx context.Context, sessionID string, tools []string) ([]llm.Message, error) {
	f.mu.Lock()
	call := len(f.calls)
	f.calls = append(f.calls, contextInjectorCall{sessionID: sessionID, tools: append([]string(nil), tools...)})
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.fn == nil {
		return nil, nil
	}
	return f.fn(call, sessionID, tools)
}

func (f *fakeContextInjector) snapshot() []contextInjectorCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]contextInjectorCall(nil), f.calls...)
}

func TestContextInjectorPlacementPerStepRefreshAndEphemeral(t *testing.T) {
	st := &fakeStore{}
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "echoed", nil
	})
	inj := &fakeContextInjector{fn: func(call int, sessionID string, tools []string) ([]llm.Message, error) {
		return []llm.Message{{Role: llm.RoleSystem, Content: "INJECTED_CONTEXT_CALL_" + string(rune('0'+call)) + " session=" + sessionID}}, nil
	}}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}, llm.ToolCall{ID: "call_echo", Name: "echo", Arguments: `{"description":"test","text":"hi"}`}),
		textResp("done", llm.Usage{PromptTokens: 20, CompletionTokens: 3, TotalTokens: 23}),
	)}
	const systemPrompt = "BASE_SYSTEM_PROMPT"
	a, err := agent.New(agent.Options{
		Provider: p, Store: st, Tools: agent.NewRegistry(echo), SystemPrompt: systemPrompt, ContextInjector: inj,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_ctx", "hello context")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Content != "done" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
	for i := 0; i < 2; i++ {
		req := p.request(i)
		if len(req.Messages) < 3 {
			t.Fatalf("request %d messages = %+v", i, req.Messages)
		}
		if req.Messages[0].Role != llm.RoleSystem || req.Messages[0].Content != systemPrompt {
			t.Errorf("request %d messages[0] = %+v, want the top-level system prompt", i, req.Messages[0])
		}
		if req.Messages[1].Role != llm.RoleSystem || req.Messages[1].Content != "INJECTED_CONTEXT_CALL_"+string(rune('0'+i))+" session=ses_ctx" {
			t.Errorf("request %d messages[1] = %+v, want the per-step injected system message", i, req.Messages[1])
		}
		if req.Messages[1].ToolCalls != nil || req.Messages[1].Reasoning != "" || req.Messages[1].ToolCallID != "" || req.Messages[1].Name != "" {
			t.Errorf("request %d injected message carries non-system fields: %+v", i, req.Messages[1])
		}
		if req.Messages[2].Role != llm.RoleUser || req.Messages[2].Content != "hello context" {
			t.Errorf("request %d messages[2] = %+v, want the exact user message", i, req.Messages[2])
		}
	}
	first := p.request(0)
	second := p.request(1)
	if len(first.Messages) != 3 || len(second.Messages) != 5 {
		t.Fatalf("message counts = %d / %d, want 3 / 5", len(first.Messages), len(second.Messages))
	}
	if second.Messages[4].Role != llm.RoleTool || !strings.HasSuffix(second.Messages[4].Content, "echoed") {
		t.Fatalf("second request tool message = %+v", second.Messages[4])
	}
	calls := inj.snapshot()
	if len(calls) != 2 {
		t.Fatalf("injector calls = %d, want 2 (one per provider step)", len(calls))
	}
	for i, c := range calls {
		if c.sessionID != "ses_ctx" || len(c.tools) != 1 || c.tools[0] != "echo" {
			t.Errorf("injector call %d = %+v, want session ses_ctx and tool list [echo]", i, c)
		}
	}

	// Injection is not persisted: the log contains only real events and the
	// model-visible projection is identical to one without an injector.
	entries := st.logEntries()
	wantTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant}
	if len(entries) != len(wantTypes) {
		t.Fatalf("log entries = %d, want %d: %+v", len(entries), len(wantTypes), entries)
	}
	for i, e := range entries {
		if e.Type != wantTypes[i] {
			t.Errorf("entry %d type = %s, want %s", i, e.Type, wantTypes[i])
		}
		if strings.Contains(string(e.Data), "INJECTED_CONTEXT") {
			t.Errorf("entry %d persisted injected context: %s", i, e.Data)
		}
	}
	projection := st.snapshot()
	if len(projection) != 4 {
		t.Fatalf("stored projection = %d messages, want 4: %+v", len(projection), projection)
	}
	raw, _ := json.Marshal(projection)
	if strings.Contains(string(raw), "INJECTED_CONTEXT") {
		t.Fatalf("model-visible store projection contains injection: %s", raw)
	}
}

func TestContextInjectionIsCountedInContextBudget(t *testing.T) {
	// Without injection this tiny prompt fits comfortably. The injected block
	// adds ~300 estimated tokens, so the agent must refuse the call instead of
	// sending a request that exceeds its configured budget.
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		return textResp("should not be called", llm.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}), nil
	}}
	inj := &fakeContextInjector{fn: func(int, string, []string) ([]llm.Message, error) {
		return []llm.Message{{Role: llm.RoleSystem, Content: strings.Repeat("X", 900)}}, nil
	}}
	a, err := agent.New(agent.Options{
		Provider: p, Store: st, ContextLimitTokens: 100, CompactAfterTokens: 90, ContextInjector: inj,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Send(context.Background(), "ses_budget", "hi"); err == nil || !strings.Contains(err.Error(), "context limit exceeded") {
		t.Fatalf("Send error = %v, want context limit exceeded because the injection is counted", err)
	}
	if p.callCount() != 0 {
		t.Fatalf("provider calls = %d, want 0 (budget check happens before the call)", p.callCount())
	}
	if len(inj.snapshot()) != 1 {
		t.Fatalf("injector calls = %d, want 1", len(inj.snapshot()))
	}

	// Control: the same agent without the injector succeeds and calls the provider.
	st2 := &fakeStore{}
	p2 := &fakeProvider{fn: sequence(textResp("ok", llm.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}))}
	a2, err := agent.New(agent.Options{Provider: p2, Store: st2, ContextLimitTokens: 100, CompactAfterTokens: 90})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := a2.Send(context.Background(), "ses_budget", "hi"); err != nil || res.Content != "ok" {
		t.Fatalf("control Send = %+v, %v; want success without injection", res, err)
	}
}

func TestContextInjectorContractViolationsAreRejected(t *testing.T) {
	cases := []struct {
		name string
		fn   func(int, string, []string) ([]llm.Message, error)
	}{
		{"error", func(int, string, []string) ([]llm.Message, error) { return nil, errors.New("boom") }},
		{"user role", func(int, string, []string) ([]llm.Message, error) {
			return []llm.Message{{Role: llm.RoleUser, Content: "faked user input"}}, nil
		}},
		{"tool calls", func(int, string, []string) ([]llm.Message, error) {
			return []llm.Message{{Role: llm.RoleSystem, Content: "x", ToolCalls: []llm.ToolCall{{ID: "c", Name: "echo"}}}}, nil
		}},
		{"reasoning", func(int, string, []string) ([]llm.Message, error) {
			return []llm.Message{{Role: llm.RoleSystem, Content: "x", Reasoning: "thought"}}, nil
		}},
		{"tool id", func(int, string, []string) ([]llm.Message, error) {
			return []llm.Message{{Role: llm.RoleSystem, Content: "x", ToolCallID: "c"}}, nil
		}},
		{"empty content", func(int, string, []string) ([]llm.Message, error) {
			return []llm.Message{{Role: llm.RoleSystem, Content: ""}}, nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &fakeStore{}
			p := &fakeProvider{fn: sequence(textResp("never", llm.Usage{}))}
			a, err := agent.New(agent.Options{Provider: p, Store: st, ContextInjector: &fakeContextInjector{fn: tc.fn}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Send(context.Background(), "ses_bad", "hi"); err == nil || !strings.Contains(err.Error(), "context injection") {
				t.Fatalf("Send error = %v, want a context injection contract error", err)
			}
			if p.callCount() != 0 {
				t.Fatalf("provider calls = %d, want 0 after invalid injection", p.callCount())
			}
			if entries := st.logEntries(); len(entries) != 1 || entries[0].Type != sessionlog.TypeUser {
				t.Fatalf("log entries after rejected injection = %+v, want only the user message", entries)
			}
		})
	}
}
