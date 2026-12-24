package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

func isSummaryRequest(req llm.Request) bool {
	if len(req.Tools) != 0 || len(req.Messages) == 0 || req.Messages[0].Role != llm.RoleSystem {
		return false
	}
	return strings.Contains(req.Messages[0].Content, "continuation brief")
}

func isAckRequest(req llm.Request) bool {
	if len(req.Tools) != 0 || len(req.Messages) == 0 {
		return false
	}
	last := req.Messages[len(req.Messages)-1]
	return last.Role == llm.RoleUser && strings.Contains(last.Content, "Got It") && strings.Contains(last.Content, "compacted")
}

func keepRecentPtr(n int) *int { return &n }

func compactionEntries(t *testing.T, st *fakeStore) []sessionlog.SystemMessageData {
	t.Helper()
	var out []sessionlog.SystemMessageData
	for _, e := range st.logEntries() {
		if e.Type != sessionlog.TypeSystem {
			continue
		}
		var d sessionlog.SystemMessageData
		if err := sessionlog.DecodeData(e, &d); err != nil {
			t.Fatal(err)
		}
		if d.Compaction {
			out = append(out, d)
		}
	}
	return out
}

func TestSendCompactsAtThresholdContinuesAndPersistsBoundary(t *testing.T) {
	const systemPrompt = "SYSTEM-RULE: keep answers short"
	const summaryText = "BRIEF_OK"
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		var in struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return "echo:" + in.Text, nil
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			return textResp(summaryText, llm.Usage{PromptTokens: 70, CompletionTokens: 20, TotalTokens: 90}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{PromptTokens: 15, CompletionTokens: 5, TotalTokens: 20}), nil
		}
		if call == 0 {
			return llm.Response{
				Message: llm.Message{
					Role:      llm.RoleAssistant,
					Content:   "working",
					Reasoning: "PRIVATE_REASONING_FOR_SUMMARY",
					ToolCalls: []llm.ToolCall{{ID: "c1", Name: "echo", Arguments: `{"text":"hi"}`}},
				},
				FinishReason: "tool_calls",
				Usage:        llm.Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110},
			}, nil
		}
		return textResp("ALL DONE", llm.Usage{PromptTokens: 30, CompletionTokens: 5, TotalTokens: 35}), nil
	}}
	a, err := agent.New(agent.Options{
		Provider: p, Store: st, Tools: agent.NewRegistry(echo), SystemPrompt: systemPrompt,
		ContextLimitTokens: 2000, CompactAfterTokens: 80, KeepRecentMessages: keepRecentPtr(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_compact", "go")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Content != "ALL DONE" || res.Steps != 2 || res.ToolCalls != 1 || res.Compactions != 1 {
		t.Fatalf("result = %+v, want final content, 2 main steps, 1 tool, 1 compaction", res)
	}
	if want := (llm.Usage{PromptTokens: 215, CompletionTokens: 40, TotalTokens: 255}); res.Usage != want {
		t.Fatalf("result usage = %+v, want main + summary + ack + main = %+v", res.Usage, want)
	}
	if p.callCount() != 4 {
		t.Fatalf("provider calls = %d, want main, summary, ack, main", p.callCount())
	}

	summaryReq := p.request(1)
	if !isSummaryRequest(summaryReq) {
		t.Fatalf("call 1 is not a no-tools summary request: %+v", summaryReq)
	}
	if len(summaryReq.Tools) != 0 {
		t.Errorf("summary request exposed tools: %+v", summaryReq.Tools)
	}
	rawSummaryReq, _ := json.Marshal(summaryReq.Messages)
	transcript := string(rawSummaryReq)
	for _, want := range []string{"go", "echo:hi", "tool result", "echo", "goal", "constraints", "unfinished"} {
		if !strings.Contains(transcript, want) {
			t.Errorf("summary input missing %q: %s", want, transcript)
		}
	}
	if strings.Contains(transcript, "PRIVATE_REASONING_FOR_SUMMARY") {
		t.Errorf("summary input leaked reasoning: %s", transcript)
	}

	ackReq := p.request(2)
	if !isAckRequest(ackReq) {
		t.Fatalf("call 2 is not the acknowledgment request: %+v", ackReq)
	}
	if len(ackReq.Tools) != 0 || len(ackReq.Messages) != 2 || ackReq.Messages[0].Role != llm.RoleSystem || ackReq.Messages[0].Content != systemPrompt || ackReq.Messages[1].Role != llm.RoleUser {
		t.Fatalf("ack request = %+v, want system prompt + summary user message", ackReq.Messages)
	}
	if !strings.Contains(ackReq.Messages[1].Content, summaryText) || !strings.Contains(ackReq.Messages[1].Content, "Got It") {
		t.Fatalf("ack user message = %q, want summary plus Got It instruction", ackReq.Messages[1].Content)
	}

	main2 := p.request(3)
	if len(main2.Messages) != 4 || main2.Messages[0].Role != llm.RoleSystem || main2.Messages[0].Content != systemPrompt {
		t.Fatalf("post-compaction request = %+v, want system prompt + handshake", main2.Messages)
	}
	if main2.Messages[1].Role != llm.RoleUser || !strings.Contains(main2.Messages[1].Content, summaryText) || !strings.Contains(main2.Messages[1].Content, "Got It") || main2.Messages[2].Role != llm.RoleAssistant || main2.Messages[2].Content != "Got It" || main2.Messages[3].Role != llm.RoleUser || main2.Messages[3].Content != sessionlog.CompactionContinueMessage {
		t.Fatalf("post-compaction handshake = %+v, want user summary + assistant Got It + Continue the task.", main2.Messages[1:])
	}
	rawMain2, _ := json.Marshal(main2.Messages)
	if strings.Contains(string(rawMain2), "PRIVATE_REASONING") {
		t.Errorf("post-compaction request leaked reasoning: %s", rawMain2)
	}

	entries := st.logEntries()
	wantTypes := []sessionlog.Type{
		sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult,
		sessionlog.TypeSystem, sessionlog.TypeAssistant,
	}
	if len(entries) != len(wantTypes) {
		t.Fatalf("log entries = %d, want %d: %+v", len(entries), len(wantTypes), entries)
	}
	for i, typ := range wantTypes {
		if entries[i].Seq != int64(i+1) || entries[i].Type != typ {
			t.Errorf("entry %d = seq %d type %s, want seq %d type %s", i, entries[i].Seq, entries[i].Type, i+1, typ)
		}
	}
	boundaries := compactionEntries(t, st)
	if len(boundaries) != 1 {
		t.Fatalf("compaction boundaries = %d, want 1", len(boundaries))
	}
	b := boundaries[0]
	if b.Text != summaryText || b.OriginalMessages != 3 || b.OriginalTokens < 80 || b.TriggerTokens != 80 || b.Strategy != sessionlog.CompactionStrategySummary || b.Usage == nil || b.Usage.TotalTokens != 90 || b.Ack != "Got It" || b.CompactionPrompt == "" || b.ContinueMessage != sessionlog.CompactionContinueMessage || b.AckUsage == nil || b.AckUsage.TotalTokens != 20 || len(b.KeptMessages) != 0 {
		t.Fatalf("compaction boundary metadata = %+v", b)
	}

	// The old entries remain in the append-only log, while the model-visible
	// projection after the turn is the persisted handshake plus the final response.
	projected := st.snapshot()
	if len(projected) != 4 || projected[0].Role != llm.RoleUser || !strings.Contains(projected[0].Content, summaryText) || projected[1].Role != llm.RoleAssistant || projected[1].Content != "Got It" || projected[2].Role != llm.RoleUser || projected[2].Content != sessionlog.CompactionContinueMessage || projected[3].Role != llm.RoleAssistant || projected[3].Content != "ALL DONE" {
		t.Fatalf("stored projection = %+v", projected)
	}
	if len(st.logEntries()) != 6 {
		t.Fatalf("full audit log shrank to %d entries", len(st.logEntries()))
	}

	// A fresh Agent loading the same append-only store must use the persisted
	// boundary: its first request contains the summary and later messages only.
	p2 := &fakeProvider{fn: sequence(textResp("FOLLOW-UP ANSWER", llm.Usage{PromptTokens: 15, CompletionTokens: 4, TotalTokens: 19}))}
	a2, err := agent.New(agent.Options{Provider: p2, Store: st, Tools: agent.NewRegistry(echo), SystemPrompt: systemPrompt, CompactAfterTokens: 1000})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := a2.Send(context.Background(), "ses_compact", "follow up")
	if err != nil {
		t.Fatalf("second Send: %v", err)
	}
	if res2.Content != "FOLLOW-UP ANSWER" || res2.Compactions != 0 {
		t.Fatalf("second result = %+v", res2)
	}
	if p2.callCount() != 1 {
		t.Fatalf("second Send provider calls = %d, want 1", p2.callCount())
	}
	req := p2.request(0)
	wantRoles := []llm.Role{llm.RoleSystem, llm.RoleUser, llm.RoleAssistant, llm.RoleUser, llm.RoleAssistant, llm.RoleUser}
	if len(req.Messages) != len(wantRoles) {
		t.Fatalf("second Send request messages = %+v, want summary handshake + ALL DONE + new user", req.Messages)
	}
	for i, role := range wantRoles {
		if req.Messages[i].Role != role {
			t.Errorf("second Send request[%d].Role = %q, want %q", i, req.Messages[i].Role, role)
		}
	}
	if !strings.Contains(req.Messages[1].Content, summaryText) || req.Messages[2].Content != "Got It" || req.Messages[3].Content != sessionlog.CompactionContinueMessage || req.Messages[4].Content != "ALL DONE" || req.Messages[5].Content != "follow up" {
		t.Fatalf("second Send request content = %+v", req.Messages)
	}
	raw2, _ := json.Marshal(req.Messages)
	for _, old := range []string{"echo:hi", "PRIVATE_REASONING", "working"} {
		if strings.Contains(string(raw2), old) {
			t.Errorf("fresh Agent replayed pre-boundary text %q: %s", old, raw2)
		}
	}
}

func TestSendBelowCompactionThresholdDoesNotSummarize(t *testing.T) {
	echo := newFakeTool("echo", nil)
	st := &fakeStore{}
	p := &fakeProvider{fn: sequence(
		toolCallsResp(llm.Usage{PromptTokens: 40, CompletionTokens: 5, TotalTokens: 45}, llm.ToolCall{ID: "c1", Name: "echo", Arguments: `{}`}),
		textResp("done", llm.Usage{PromptTokens: 50, CompletionTokens: 3, TotalTokens: 53}),
	)}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 2000, CompactAfterTokens: 1000, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_below", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if res.Compactions != 0 || res.Steps != 2 || res.Content != "done" {
		t.Fatalf("result = %+v, want uncompressed 2-step turn", res)
	}
	if p.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", p.callCount())
	}
	if len(compactionEntries(t, st)) != 0 {
		t.Fatal("below-threshold turn wrote a compaction boundary")
	}
	if got := len(st.snapshot()); got != 4 {
		t.Fatalf("stored messages = %d, want 4 without compaction", got)
	}
}

func TestSummaryFailureAndEmptySummaryDoNotAppendBoundary(t *testing.T) {
	for _, tc := range []struct {
		name     string
		summary  func() llm.Response
		wantText string
	}{
		{name: "provider_error", summary: func() llm.Response { return llm.Response{} }, wantText: "summary backend exploded"},
		{name: "empty_summary", summary: func() llm.Response {
			return textResp("  \n\t", llm.Usage{PromptTokens: 7, CompletionTokens: 2, TotalTokens: 9})
		}, wantText: "empty response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			echo := newFakeTool("echo", nil)
			st := &fakeStore{}
			sentinel := errors.New("summary backend exploded")
			p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
				if isSummaryRequest(req) {
					if tc.name == "provider_error" {
						return llm.Response{}, sentinel
					}
					return tc.summary(), nil
				}
				if call == 0 {
					return toolCallsResp(llm.Usage{PromptTokens: 250, CompletionTokens: 10, TotalTokens: 260}, llm.ToolCall{ID: "c1", Name: "echo", Arguments: `{}`}), nil
				}
				return textResp("MUST NOT BE REACHED", llm.Usage{}), nil
			}}
			a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 2000, CompactAfterTokens: 80, KeepRecentMessages: keepRecentPtr(0)})
			if err != nil {
				t.Fatal(err)
			}
			res, err := a.Send(context.Background(), "ses_summary_fail", "go")
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("Send error = %v, want text %q", err, tc.wantText)
			}
			if tc.name == "provider_error" && !errors.Is(err, sentinel) {
				t.Errorf("error does not wrap the provider error: %v", err)
			}
			if p.callCount() != 2 {
				t.Errorf("provider calls = %d, want main + failed summary only", p.callCount())
			}
			if res.Compactions != 0 {
				t.Errorf("Compactions = %d, want 0", res.Compactions)
			}
			if got := len(compactionEntries(t, st)); got != 0 {
				t.Fatalf("failed summary appended %d compaction boundaries", got)
			}
			entries := st.logEntries()
			wantTypes := []sessionlog.Type{sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult}
			if len(entries) != len(wantTypes) {
				t.Fatalf("log entries = %d, want original %d intact: %+v", len(entries), len(wantTypes), entries)
			}
			for i, typ := range wantTypes {
				if entries[i].Type != typ {
					t.Errorf("log entry %d type = %s, want %s", i, entries[i].Type, typ)
				}
			}
			if got := len(st.snapshot()); got != 3 {
				t.Errorf("projection after failed summary = %d messages, want all 3 model-visible original messages", got)
			}
		})
	}
}

func TestSummaryCancellationDoesNotAppendBoundary(t *testing.T) {
	for _, mode := range []string{"provider_error", "after_success"} {
		t.Run(mode, func(t *testing.T) {
			echo := newFakeTool("echo", nil)
			st := &fakeStore{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := &fakeProvider{fn: func(callCtx context.Context, call int, req llm.Request) (llm.Response, error) {
				if isSummaryRequest(req) {
					switch mode {
					case "provider_error":
						cancel()
						return llm.Response{}, callCtx.Err()
					case "after_success":
						cancel()
						return textResp("SHOULD NOT PERSIST", llm.Usage{PromptTokens: 5, CompletionTokens: 1, TotalTokens: 6}), nil
					}
				}
				if call == 0 {
					return toolCallsResp(llm.Usage{PromptTokens: 250, CompletionTokens: 10, TotalTokens: 260}, llm.ToolCall{ID: "c1", Name: "echo", Arguments: `{}`}), nil
				}
				return textResp("MUST NOT BE REACHED", llm.Usage{}), nil
			}}
			a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 2000, CompactAfterTokens: 80, KeepRecentMessages: keepRecentPtr(0)})
			if err != nil {
				t.Fatal(err)
			}
			res, err := a.Send(ctx, "ses_summary_cancel", "go")
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Send error = %v, want context.Canceled", err)
			}
			if p.callCount() != 2 {
				t.Errorf("provider calls = %d, want main + cancelled summary", p.callCount())
			}
			if res.Compactions != 0 || len(compactionEntries(t, st)) != 0 {
				t.Fatalf("cancelled summary wrote boundary: res=%+v boundaries=%d", res, len(compactionEntries(t, st)))
			}
			if got := len(st.logEntries()); got != 4 {
				t.Fatalf("log entries = %d, want original 4 unchanged", got)
			}
		})
	}
}

func TestCompactionFallbackEstimateWhenProviderOmitsUsage(t *testing.T) {
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			if !strings.Contains(req.Messages[1].Content, "long input") {
				t.Errorf("summary transcript missing large goal: %q", req.Messages[1].Content)
			}
			return textResp("FALLBACK_SUMMARY", llm.Usage{}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{}), nil
		}
		return textResp("DONE", llm.Usage{}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 2000, CompactAfterTokens: 60, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("long input ", 60)
	res, err := a.Send(context.Background(), "ses_fallback", large)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Compactions != 1 || res.Steps != 1 || res.Content != "DONE" {
		t.Fatalf("result = %+v, want estimate-triggered compaction then final", res)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want summary + ack + main", p.callCount())
	}
	if !isSummaryRequest(p.request(0)) {
		t.Fatalf("first request was not the fallback-triggered summary: %+v", p.request(0))
	}
	ackReq := p.request(1)
	if !isAckRequest(ackReq) {
		t.Fatalf("call 1 is not the ack request: %+v", ackReq)
	}
	mainReq := p.request(2)
	if len(mainReq.Messages) != 3 || mainReq.Messages[0].Role != llm.RoleUser || !strings.Contains(mainReq.Messages[0].Content, "FALLBACK_SUMMARY") || mainReq.Messages[1].Role != llm.RoleAssistant || mainReq.Messages[1].Content != "Got It" || mainReq.Messages[2].Role != llm.RoleUser || mainReq.Messages[2].Content != sessionlog.CompactionContinueMessage {
		t.Fatalf("post-compaction main request = %+v, want user summary + ack + Continue the task.", mainReq.Messages)
	}
	if got := compactionEntries(t, st); len(got) != 1 || got[0].Text != "FALLBACK_SUMMARY" || got[0].OriginalMessages != 1 || got[0].Ack != "Got It" || got[0].AckUsage == nil || got[0].AckUsage.TotalTokens != 0 {
		t.Fatalf("compaction boundary = %+v", got)
	}
}

func TestRepeatedCompactionKeepsLatestBoundary(t *testing.T) {
	echo := newFakeTool("echo", nil)
	st := &fakeStore{}
	summaryCalls, ackCalls, mainCalls := 0, 0, 0
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			summaryCalls++
			return textResp("SUMMARY_"+string(rune('0'+summaryCalls)), llm.Usage{PromptTokens: 20, CompletionTokens: 4, TotalTokens: 24}), nil
		}
		if isAckRequest(req) {
			ackCalls++
			return textResp("Got It", llm.Usage{PromptTokens: 5, CompletionTokens: 1, TotalTokens: 6}), nil
		}
		mainCalls++
		if mainCalls <= 2 {
			return toolCallsResp(llm.Usage{PromptTokens: 250, CompletionTokens: 5, TotalTokens: 255}, llm.ToolCall{ID: "c" + string(rune('0'+mainCalls)), Name: "echo", Arguments: `{}`}), nil
		}
		return textResp("FINAL", llm.Usage{PromptTokens: 20, CompletionTokens: 2, TotalTokens: 22}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 5000, CompactAfterTokens: 80, MaxSteps: 5, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_multi_compact", "go")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Compactions != 2 || res.Steps != 3 || res.ToolCalls != 2 || res.Content != "FINAL" {
		t.Fatalf("result = %+v, want two compactions across three main steps", res)
	}
	if summaryCalls != 2 || ackCalls != 2 || mainCalls != 3 || p.callCount() != 7 {
		t.Fatalf("summary calls=%d ack calls=%d main calls=%d total=%d, want 2/2/3/7", summaryCalls, ackCalls, mainCalls, p.callCount())
	}
	bs := compactionEntries(t, st)
	if len(bs) != 2 || bs[0].Text != "SUMMARY_1" || bs[1].Text != "SUMMARY_2" {
		t.Fatalf("compaction boundaries = %+v", bs)
	}
	if bs[1].OriginalMessages != 5 {
		t.Errorf("second boundary OriginalMessages = %d, want 5 (first summary user+ack+continue + assistant + tool)", bs[1].OriginalMessages)
	}
	projected := st.snapshot()
	if len(projected) != 4 || projected[0].Role != llm.RoleUser || !strings.Contains(projected[0].Content, "SUMMARY_2") || projected[1].Role != llm.RoleAssistant || projected[1].Content != "Got It" || projected[2].Role != llm.RoleUser || projected[2].Content != sessionlog.CompactionContinueMessage || projected[3].Role != llm.RoleAssistant || projected[3].Content != "FINAL" {
		t.Fatalf("projection = %+v, want latest summary user + ack + Continue + final", projected)
	}
	if got := len(st.logEntries()); got <= 6 {
		t.Fatalf("append-only log only has %d rows; earlier compaction history was lost", got)
	}
	raw, _ := json.Marshal(st.snapshot())
	if strings.Contains(string(raw), "SUMMARY_1") || strings.Contains(string(raw), "echo:hi") {
		t.Fatalf("pre-latest-boundary context survived: %s", raw)
	}
}

func TestCompactionLoopIsBoundedPerSend(t *testing.T) {
	echo := newFakeTool("echo", nil)
	st := &fakeStore{}
	summaryCalls, ackCalls, mainCalls := 0, 0, 0
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			summaryCalls++
			return textResp("S", llm.Usage{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}), nil
		}
		if isAckRequest(req) {
			ackCalls++
			return textResp("Got It", llm.Usage{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}), nil
		}
		mainCalls++
		return toolCallsResp(llm.Usage{PromptTokens: 500, CompletionTokens: 5, TotalTokens: 505}, llm.ToolCall{ID: "c", Name: "echo", Arguments: `{}`}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 100000, CompactAfterTokens: 1, MaxSteps: 6, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Send(context.Background(), "ses_bounded", "go")
	if err == nil || !strings.Contains(err.Error(), "maximum steps") {
		t.Fatalf("Send error = %v, want bounded max-steps error", err)
	}
	if summaryCalls == 0 || summaryCalls > 4 {
		t.Fatalf("summary calls = %d, want 1..4 (hard cap)", summaryCalls)
	}
	if ackCalls != summaryCalls {
		t.Fatalf("ack calls = %d, want one per summary call (%d)", ackCalls, summaryCalls)
	}
	if mainCalls != 6 || p.callCount() != mainCalls+summaryCalls+ackCalls {
		t.Fatalf("main calls=%d total=%d summary calls=%d ack calls=%d, want 6 main + summaries + acks", mainCalls, p.callCount(), summaryCalls, ackCalls)
	}
	if got := len(compactionEntries(t, st)); got != summaryCalls {
		t.Errorf("persisted boundaries = %d, want summary calls %d", got, summaryCalls)
	}
}

func TestContextNearLimitCompactsWithBoundedSummaryInput(t *testing.T) {
	st := &fakeStore{}
	large := "GOAL_HEAD " + strings.Repeat("long input details ", 900) + " LATEST_TAIL"
	sawClipped := false
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			text := req.Messages[1].Content
			if !strings.Contains(text, "middle of transcript omitted") {
				t.Errorf("near-limit summary transcript was not clipped: len=%d", len(text))
			} else {
				sawClipped = true
			}
			if len(text) >= len(large) {
				t.Errorf("summary input was not shortened: input=%d original=%d", len(text), len(large))
			}
			if !strings.Contains(text, "GOAL_HEAD") || !strings.Contains(text, "LATEST_TAIL") {
				t.Errorf("clipped transcript did not keep head and tail")
			}
			return textResp("NEAR_LIMIT_OK", llm.Usage{PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}), nil
		}
		return textResp("RECOVERED", llm.Usage{PromptTokens: 30, CompletionTokens: 3, TotalTokens: 33}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 2048, CompactAfterTokens: 1000, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_near_limit", large)
	if err != nil {
		t.Fatalf("near-limit Send: %v", err)
	}
	if !sawClipped {
		t.Fatal("summary provider did not see a clipped transcript")
	}
	if res.Content != "RECOVERED" || res.Compactions != 1 || res.Steps != 1 {
		t.Fatalf("result = %+v", res)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls = %d, want summary + ack + main", p.callCount())
	}
	if !isAckRequest(p.request(1)) {
		t.Fatalf("call 1 is not the ack request: %+v", p.request(1))
	}
	main2 := p.request(2)
	if len(main2.Messages) != 3 || main2.Messages[0].Role != llm.RoleUser || !strings.Contains(main2.Messages[0].Content, "NEAR_LIMIT_OK") || main2.Messages[1].Role != llm.RoleAssistant || main2.Messages[1].Content != "Got It" || main2.Messages[2].Role != llm.RoleUser || main2.Messages[2].Content != sessionlog.CompactionContinueMessage {
		t.Fatalf("main request after near-limit compaction = %+v", main2.Messages)
	}
}

func TestContextStillOverLimitAfterCompactionReturnsError(t *testing.T) {
	st := &fakeStore{}
	bloat := strings.Repeat("bloat ", 300)
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			return textResp(bloat, llm.Usage{PromptTokens: 50, CompletionTokens: 100, TotalTokens: 150}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{PromptTokens: 10, CompletionTokens: 1, TotalTokens: 11}), nil
		}
		t.Errorf("unexpected call %d: %+v", call, req)
		return textResp("unexpected", llm.Usage{}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 120, CompactAfterTokens: 60, KeepRecentMessages: keepRecentPtr(0)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_over_limit", strings.Repeat("x", 600))
	if err == nil || !strings.Contains(err.Error(), "context limit exceeded after compaction") {
		t.Fatalf("Send error = %v, want explicit post-compaction context limit error", err)
	}
	if p.callCount() != 2 {
		t.Errorf("provider calls = %d, want summary + ack before post-compaction limit check", p.callCount())
	}
	if res.Compactions != 1 {
		t.Errorf("Compactions = %d, want 1 attempted (summary persisted)", res.Compactions)
	}
	if got := len(compactionEntries(t, st)); got != 1 {
		t.Fatalf("compaction boundaries = %d, want 1 persisted summary before error", got)
	}
}

func TestAcknowledgmentFailureDoesNotAppendBoundaryOrContinue(t *testing.T) {
	for _, mode := range []string{"provider_error", "empty"} {
		t.Run(mode, func(t *testing.T) {
			echo := newFakeTool("echo", nil)
			st := &fakeStore{}
			sentinel := errors.New("ack backend exploded")
			p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
				switch {
				case isSummaryRequest(req):
					return textResp("BRIEF_OK", llm.Usage{PromptTokens: 20, CompletionTokens: 5, TotalTokens: 25}), nil
				case isAckRequest(req):
					if mode == "provider_error" {
						return llm.Response{}, sentinel
					}
					return textResp("   \n", llm.Usage{PromptTokens: 7, CompletionTokens: 1, TotalTokens: 8}), nil
				case call == 0:
					return toolCallsResp(llm.Usage{PromptTokens: 250, CompletionTokens: 10, TotalTokens: 260}, llm.ToolCall{ID: "c1", Name: "echo", Arguments: `{}`}), nil
				default:
					t.Errorf("unexpected main call %d after failed ack", call)
					return textResp("MUST NOT BE REACHED", llm.Usage{}), nil
				}
			}}
			a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), ContextLimitTokens: 2000, CompactAfterTokens: 80, KeepRecentMessages: keepRecentPtr(0)})
			if err != nil {
				t.Fatal(err)
			}
			res, err := a.Send(context.Background(), "ses_ack_fail", "go")
			if err == nil || !strings.Contains(err.Error(), "acknowledgment") {
				t.Fatalf("Send error = %v, want acknowledgment failure", err)
			}
			if mode == "provider_error" && !errors.Is(err, sentinel) {
				t.Errorf("ack error does not wrap provider error: %v", err)
			}
			if p.callCount() != 3 {
				t.Errorf("provider calls = %d, want main + summary + failed ack", p.callCount())
			}
			if res.Compactions != 0 || len(compactionEntries(t, st)) != 0 {
				t.Fatalf("failed ack wrote boundary: res=%+v boundaries=%d", res, len(compactionEntries(t, st)))
			}
			if got := len(st.logEntries()); got != 4 {
				t.Fatalf("log entries = %d, want original 4 intact", got)
			}
			if got := len(st.snapshot()); got != 3 {
				t.Fatalf("projection after failed ack = %d messages, want 3 original visible messages", got)
			}
		})
	}
}
