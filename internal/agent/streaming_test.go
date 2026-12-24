package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// streamingFakeProvider implements llm.StreamingProvider. Its Chat method is
// tracked separately so tests can assert which path was used.
type streamingFakeProvider struct {
	mu       sync.Mutex
	streams  int
	chats    int
	requests []llm.Request
	fn       func(ctx context.Context, call int, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error)
}

func (p *streamingFakeProvider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	p.mu.Lock()
	call := p.chats
	p.chats++
	p.requests = append(p.requests, cloneRequest(req))
	p.mu.Unlock()
	return llm.Response{}, fmt.Errorf("streaming fake: Chat called unexpectedly (call %d)", call)
}

func (p *streamingFakeProvider) ChatStream(ctx context.Context, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
	p.mu.Lock()
	call := p.streams
	p.streams++
	p.requests = append(p.requests, cloneRequest(req))
	p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return llm.Response{}, err
	}
	return p.fn(ctx, call, req, emit)
}

func (p *streamingFakeProvider) counts() (streams, chats int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.streams, p.chats
}

func eventTypes(events []agent.Event) []agent.EventType {
	out := make([]agent.EventType, 0, len(events))
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

func collectDeltas(events []agent.Event) (text, reasoning string) {
	for _, e := range events {
		switch e.Type {
		case agent.EventTextDelta:
			text += e.Delta
		case agent.EventReasoningDelta:
			reasoning += e.Delta
		}
	}
	return text, reasoning
}

func TestSendStreamEmitsOrderedEventsAndMatchesNonStreamResult(t *testing.T) {
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return "echo:" + in.Text, nil
	})
	finalResp1 := llm.Response{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Content:   "Let me check.",
			Reasoning: "plan carefully",
			ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "echo", Arguments: `{"text":"hi"}`}},
		},
		FinishReason: "tool_calls",
		Usage:        llm.Usage{PromptTokens: 10, CompletionTokens: 4, TotalTokens: 14},
	}
	finalResp2 := textResp("All done.", llm.Usage{PromptTokens: 20, CompletionTokens: 3, TotalTokens: 23})

	sp := &streamingFakeProvider{fn: func(ctx context.Context, call int, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
		if call == 0 {
			_ = emit(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: "plan "})
			_ = emit(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: "carefully"})
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "Let me "})
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: ""})
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "check."})
			_ = emit(llm.StreamEvent{Type: llm.StreamToolCallDelta, Index: 0, ID: "call_1", Name: "echo", Delta: `{"text":"`})
			_ = emit(llm.StreamEvent{Type: llm.StreamToolCallDelta, Index: 0, Delta: `hi"}`})
			return finalResp1, nil
		}
		_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "All "})
		_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "done."})
		return finalResp2, nil
	}}
	st := &fakeStore{}
	a, err := agent.New(agent.Options{Provider: sp, Store: st, Tools: agent.NewRegistry(echo), Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var events []agent.Event
	res, err := a.SendStream(context.Background(), "ses_stream", "go", nil, func(ev agent.Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "All done." || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}
	wantUsage := llm.Usage{PromptTokens: 30, CompletionTokens: 7, TotalTokens: 37}
	if res.Usage != wantUsage {
		t.Errorf("usage = %+v, want %+v", res.Usage, wantUsage)
	}
	streams, chats := sp.counts()
	if streams != 2 || chats != 0 {
		t.Fatalf("provider calls: streams=%d chats=%d, want streaming only", streams, chats)
	}
	// Exact order: step 1 lifecycle around provider deltas, then tool lifecycle,
	// then step 2.
	want := []agent.EventType{
		agent.EventStepStarted,
		agent.EventReasoningDelta, agent.EventReasoningDelta,
		agent.EventTextDelta, agent.EventTextDelta,
		agent.EventToolCallStarted, agent.EventToolCallDelta, agent.EventToolCallDelta,
		agent.EventStepCompleted,
		agent.EventToolCallCompleted,
		agent.EventToolResult,
		agent.EventStepStarted,
		agent.EventTextDelta, agent.EventTextDelta,
		agent.EventStepCompleted,
	}
	got := eventTypes(events)
	if len(got) != len(want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %s, want %s (all=%v)", i, got[i], want[i], got)
		}
	}
	text, reasoning := collectDeltas(events)
	if text != "Let me check.All done." {
		t.Errorf("text deltas = %q", text)
	}
	if reasoning != "plan carefully" {
		t.Errorf("reasoning deltas = %q", reasoning)
	}
	// Tool lifecycle carries stable ids, names and final arguments.
	for _, e := range events {
		if e.Type == agent.EventToolCallCompleted {
			if e.CallID != "call_1" || e.Name != "echo" || e.Arguments != `{"text":"hi"}` || e.Index != 0 || e.Step != 1 {
				t.Errorf("tool_call_completed = %+v", e)
			}
		}
		if e.Type == agent.EventToolResult {
			if e.CallID != "call_1" || e.Name != "echo" || !strings.Contains(e.Content, "echo:hi") || e.IsError || e.Step != 1 {
				t.Errorf("tool_result = %+v", e)
			}
		}
	}

	// The persisted assistant log agrees with the streamed final response.
	entries := st.logEntries()
	var assistant sessionlog.AssistantMessageData
	for _, e := range entries {
		if e.Type == sessionlog.TypeAssistant {
			var decoded sessionlog.AssistantMessageData
			if err := sessionlog.DecodeData(e, &decoded); err != nil {
				t.Fatal(err)
			}
			assistant = decoded
		}
	}
	if assistant.Content != "All done." || len(assistant.ToolCalls) != 0 {
		t.Errorf("assistant log = %+v", assistant)
	}

	// Compare to the same conversation through the non-streaming path.
	nonStream := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if call == 0 {
			return finalResp1, nil
		}
		return finalResp2, nil
	}}
	st2 := &fakeStore{}
	a2, err := agent.New(agent.Options{Provider: nonStream, Store: st2, Tools: agent.NewRegistry(echo)})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := a2.Send(context.Background(), "ses_stream", "go")
	if err != nil {
		t.Fatal(err)
	}
	if res != res2 {
		t.Errorf("streaming result %+v differs from non-streaming %+v", res, res2)
	}
	if len(st2.logEntries()) != len(entries) {
		t.Errorf("log entry count differs: stream=%d non-stream=%d", len(entries), len(st2.logEntries()))
	}
}

func TestStreamingFallsBackToChatForChatOnlyProvider(t *testing.T) {
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		return textResp("plain", llm.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}), nil
	}}
	st := &fakeStore{}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	var events []agent.Event
	res, err := a.SendStream(context.Background(), "ses_fallback", "hi", nil, func(ev agent.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "plain" {
		t.Fatalf("content = %q", res.Content)
	}
	if p.callCount() != 1 {
		t.Fatalf("Chat calls = %d", p.callCount())
	}
	text, _ := collectDeltas(events)
	if text != "" {
		t.Errorf("Chat-only fallback must not invent text deltas, got %q", text)
	}
	if len(events) < 2 || events[0].Type != agent.EventStepStarted || events[1].Type != agent.EventStepCompleted {
		t.Errorf("step lifecycle missing on fallback: %v", eventTypes(events))
	}
}

func TestStreamingDisabledUsesChat(t *testing.T) {
	sp := &streamingFakeProvider{}
	sp.fn = func(ctx context.Context, call int, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
		return llm.Response{}, fmt.Errorf("ChatStream must not be called when Streaming is false")
	}
	// Give Chat a real reply: wrap with a combined provider.
	combined := &bothFakeProvider{stream: sp}
	st := &fakeStore{}
	a, err := agent.New(agent.Options{Provider: combined, Store: st, Streaming: false})
	if err != nil {
		t.Fatal(err)
	}
	var events []agent.Event
	res, err := a.SendStream(context.Background(), "ses_off", "hi", nil, func(ev agent.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "non-stream" {
		t.Fatalf("content = %q", res.Content)
	}
	streams, chats := sp.counts()
	if streams != 0 || chats != 1 {
		t.Fatalf("streams=%d chats=%d, want non-stream only", streams, chats)
	}
	text, _ := collectDeltas(events)
	if text != "" {
		t.Errorf("no text deltas expected in non-streaming mode: %q", text)
	}
}

type bothFakeProvider struct {
	stream *streamingFakeProvider
}

func (b *bothFakeProvider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	b.stream.mu.Lock()
	b.stream.chats++
	b.stream.requests = append(b.stream.requests, cloneRequest(req))
	b.stream.mu.Unlock()
	return textResp("non-stream", llm.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}), nil
}

func (b *bothFakeProvider) ChatStream(ctx context.Context, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
	return b.stream.ChatStream(ctx, req, emit)
}

func TestCompactionStreamsSilentlyAndDoesNotLeakSummaryDeltas(t *testing.T) {
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "echo:ok", nil
	})
	sp := &streamingFakeProvider{fn: func(ctx context.Context, call int, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
		if isSummaryRequest(req) {
			_ = emit(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: "INTERNAL_SUMMARY_THOUGHT"})
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "BRIEF_OK"})
			return textResp("BRIEF_OK", llm.Usage{PromptTokens: 70, CompletionTokens: 20, TotalTokens: 90}), nil
		}
		if isAckRequest(req) {
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "Got It"})
			return textResp("Got It", llm.Usage{PromptTokens: 15, CompletionTokens: 5, TotalTokens: 20}), nil
		}
		// Main call numbers are 0 and 2; the provider counts every ChatStream call.
		if call == 0 {
			_ = emit(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: "MAIN_REASONING"})
			_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "working"})
			return llm.Response{
				Message: llm.Message{Role: llm.RoleAssistant, Content: "working", Reasoning: "MAIN_REASONING",
					ToolCalls: []llm.ToolCall{{ID: "c1", Name: "echo", Arguments: `{"text":"hi"}`}}},
				FinishReason: "tool_calls",
				Usage:        llm.Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110},
			}, nil
		}
		_ = emit(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: "FINAL"})
		return textResp("FINAL", llm.Usage{PromptTokens: 30, CompletionTokens: 5, TotalTokens: 35}), nil
	}}
	st := &fakeStore{}
	keep := 0
	a, err := agent.New(agent.Options{
		Provider: sp, Store: st, Tools: agent.NewRegistry(echo), Streaming: true,
		ContextLimitTokens: 2000, CompactAfterTokens: 80, KeepRecentMessages: &keep,
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []agent.Event
	res, err := a.SendStream(context.Background(), "ses_compact_stream", "go", nil, func(ev agent.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "FINAL" || res.Steps != 2 || res.ToolCalls != 1 || res.Compactions != 1 {
		t.Fatalf("result = %+v", res)
	}
	streams, chats := sp.counts()
	if streams != 4 || chats != 0 {
		t.Fatalf("streams=%d chats=%d, want 4 ChatStream calls (main, summary, ack, main)", streams, chats)
	}
	text, reasoning := collectDeltas(events)
	if text != "workingFINAL" {
		t.Errorf("user-visible text deltas = %q, want only main-model text", text)
	}
	if reasoning != "MAIN_REASONING" {
		t.Errorf("user-visible reasoning deltas = %q, want only main-model reasoning", reasoning)
	}
	for _, e := range events {
		if strings.Contains(e.Delta, "BRIEF_OK") || strings.Contains(e.Delta, "Got It") || strings.Contains(e.Delta, "INTERNAL_SUMMARY_THOUGHT") {
			t.Errorf("compaction delta leaked to user events: %+v", e)
		}
	}
	foundCompaction := false
	for _, e := range events {
		if e.Type == agent.EventCompaction {
			foundCompaction = true
		}
	}
	if !foundCompaction {
		t.Error("expected a compaction status event")
	}
}
