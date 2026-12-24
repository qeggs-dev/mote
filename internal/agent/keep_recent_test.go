package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

func seedVisibleHistory(t *testing.T, st *fakeStore, history []llm.Message) {
	t.Helper()
	ctx := context.Background()
	for _, m := range history {
		var typ sessionlog.Type
		var data any
		switch m.Role {
		case llm.RoleSystem:
			typ, data = sessionlog.TypeSystem, sessionlog.SystemMessageData{Text: m.Content}
		case llm.RoleUser:
			typ, data = sessionlog.TypeUser, sessionlog.UserMessageData{Text: m.Content}
		case llm.RoleAssistant:
			typ, data = sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: m.Content, Reasoning: m.Reasoning, ToolCalls: m.ToolCalls}
		case llm.RoleTool:
			typ, data = sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: m.ToolCallID, Name: m.Name, Content: m.Content}
		default:
			t.Fatalf("unsupported seed role %q", m.Role)
		}
		if _, err := st.AppendLog(ctx, "ses_keep", typ, data); err != nil {
			t.Fatalf("seed %s: %v", typ, err)
		}
	}
}

func plainSeedHistory(n int) []llm.Message {
	h := make([]llm.Message, 0, n)
	for i := 0; i < n; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		h = append(h, llm.Message{Role: role, Content: fmt.Sprintf("SEED_%03d", i)})
	}
	return h
}

// assertToolPairsValid checks that tool/result messages in a provider-visible
// sequence are paired with assistant tool_calls and no call is left dangling.
func assertToolPairsValid(t *testing.T, msgs []llm.Message) {
	t.Helper()
	pending := map[string]int{}
	for i, m := range msgs {
		switch m.Role {
		case llm.RoleAssistant:
			for _, tc := range m.ToolCalls {
				pending[tc.ID]++
			}
		case llm.RoleTool:
			if pending[m.ToolCallID] <= 0 {
				t.Fatalf("message %d is an orphan tool result for %q: %+v", i, m.ToolCallID, msgs)
			}
			pending[m.ToolCallID]--
		}
	}
	for id, count := range pending {
		if count != 0 {
			t.Fatalf("assistant tool call %q is missing %d tool result(s): %+v", id, count, msgs)
		}
	}
}

func TestCompactionDefaultKeeps100AtSafeToolBoundary(t *testing.T) {
	st := &fakeStore{}
	history := make([]llm.Message, 0, 107)
	for i := 0; i < 7; i++ {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		history = append(history, llm.Message{Role: role, Content: fmt.Sprintf("OLD_%02d", i)})
	}
	history = append(history,
		llm.Message{Role: llm.RoleAssistant, Content: "CALL_TOOL_GROUP", ToolCalls: []llm.ToolCall{
			{ID: "call_t1", Name: "read_file", Arguments: `{"path":"a.txt"}`},
			{ID: "call_t2", Name: "read_file", Arguments: `{"path":"b.txt"}`},
		}},
		llm.Message{Role: llm.RoleTool, Content: "KEPT_TOOL_RESULT_1", ToolCallID: "call_t1", Name: "read_file"},
		llm.Message{Role: llm.RoleTool, Content: "KEPT_TOOL_RESULT_2", ToolCallID: "call_t2", Name: "read_file"},
	)
	for i := 10; i < 107; i++ {
		role := llm.RoleAssistant
		if i%2 == 1 {
			role = llm.RoleUser
		}
		history = append(history, llm.Message{Role: role, Content: fmt.Sprintf("TAIL_%03d", i)})
	}
	if len(history) != 107 {
		t.Fatalf("seed length = %d, want 107", len(history))
	}
	seedVisibleHistory(t, st, history)

	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			return textResp("BOUNDARY_BRIEF", llm.Usage{PromptTokens: 50, CompletionTokens: 10, TotalTokens: 60}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{PromptTokens: 20, CompletionTokens: 3, TotalTokens: 23}), nil
		}
		return textResp("FINAL_AFTER_BOUNDARY", llm.Usage{PromptTokens: 80, CompletionTokens: 5, TotalTokens: 85}), nil
	}}
	// KeepRecentMessages intentionally omitted: the default is 100. The naive
	// last-100 boundary (index 8) lands on a tool result; the safe boundary moves
	// back to the owning assistant at index 7, retaining 101 messages verbatim.
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 5000, CompactAfterTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_default_tail", "NEWEST_USER")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Compactions != 1 || res.Steps != 1 || res.Content != "FINAL_AFTER_BOUNDARY" {
		t.Fatalf("result = %+v", res)
	}
	if p.callCount() != 3 || !isSummaryRequest(p.request(0)) || !isAckRequest(p.request(1)) {
		t.Fatalf("provider calls = %d; want summary, ack, main (ack=%v)", p.callCount(), isAckRequest(p.request(1)))
	}

	wantTail := append([]llm.Message(nil), history[7:]...)
	wantTail = append(wantTail, llm.Message{Role: llm.RoleUser, Content: "NEWEST_USER"})
	if len(wantTail) != 101 {
		t.Fatalf("expected safe tail length = %d, want 101 (100 boundary moved back to include assistant)", len(wantTail))
	}
	if wantTail[0].Role != llm.RoleAssistant || len(wantTail[0].ToolCalls) != 2 || wantTail[1].Role != llm.RoleTool || wantTail[2].Role != llm.RoleTool {
		t.Fatalf("safe tail does not start with full tool call group: %+v", wantTail[:3])
	}
	assertToolPairsValid(t, wantTail)

	summaryReq := p.request(0)
	rawSummaryReq, _ := json.Marshal(summaryReq.Messages)
	for _, want := range []string{"OLD_00", "OLD_06"} {
		if !strings.Contains(string(rawSummaryReq), want) {
			t.Errorf("summary input missing old message %q", want)
		}
	}
	for _, notWant := range []string{"CALL_TOOL_GROUP", "KEPT_TOOL_RESULT_1", "KEPT_TOOL_RESULT_2", "TAIL_010", "TAIL_106", "NEWEST_USER"} {
		if strings.Contains(string(rawSummaryReq), notWant) {
			t.Errorf("summary input included kept tail text %q", notWant)
		}
	}

	mainReq := p.request(2)
	if len(mainReq.Messages) != 104 || mainReq.Messages[0].Role != llm.RoleUser || !strings.Contains(mainReq.Messages[0].Content, "BOUNDARY_BRIEF") || !strings.Contains(mainReq.Messages[0].Content, "Got It") {
		t.Fatalf("post-compaction request = %d messages, first=%+v", len(mainReq.Messages), mainReq.Messages[0])
	}
	if mainReq.Messages[1].Role != llm.RoleAssistant || mainReq.Messages[1].Content != "Got It" || mainReq.Messages[2].Role != llm.RoleUser || mainReq.Messages[2].Content != sessionlog.CompactionContinueMessage {
		t.Fatalf("post-compaction handshake = %+v, want assistant Got It + Continue the task.", mainReq.Messages[:3])
	}
	if mainReq.Messages[3].Role != llm.RoleAssistant {
		t.Fatalf("post-compaction tail starts with %q, want assistant (not an orphan tool)", mainReq.Messages[3].Role)
	}
	if !reflect.DeepEqual(mainReq.Messages[3:], wantTail) {
		t.Fatalf("provider request tail differs from expected retained suffix")
	}
	assertToolPairsValid(t, mainReq.Messages[3:])

	boundaries := compactionEntries(t, st)
	if len(boundaries) != 1 {
		t.Fatalf("compaction boundaries = %d, want 1", len(boundaries))
	}
	boundary := boundaries[0]
	if boundary.Text != "BOUNDARY_BRIEF" || boundary.OriginalMessages != 7 || boundary.TriggerTokens != 100 || len(boundary.KeptMessages) != 101 || boundary.Ack != "Got It" || boundary.AckUsage == nil || boundary.AckUsage.TotalTokens != 23 || boundary.ContinueMessage != sessionlog.CompactionContinueMessage || boundary.CompactionPrompt != mainReq.Messages[0].Content {
		t.Fatalf("compaction boundary = text %q original=%d trigger=%d kept=%d", boundary.Text, boundary.OriginalMessages, boundary.TriggerTokens, len(boundary.KeptMessages))
	}
	if !reflect.DeepEqual(boundary.KeptMessages, wantTail) {
		t.Fatalf("persisted KeptMessages differ from the safe tail")
	}
	wantSnapshot := append([]llm.Message(nil), mainReq.Messages[:3]...)
	wantSnapshot = append(wantSnapshot, wantTail...)
	wantSnapshot = append(wantSnapshot, llm.Message{Role: llm.RoleAssistant, Content: "FINAL_AFTER_BOUNDARY"})
	if got := st.snapshot(); !reflect.DeepEqual(got, wantSnapshot) {
		t.Fatalf("reloaded ModelMessages projection differs from summary + kept tail + later message: got %d want %d", len(got), len(wantSnapshot))
	}
	assertToolPairsValid(t, st.snapshot()[3:len(st.snapshot())-1])
	if got := len(st.logEntries()); got != len(history)+3 {
		t.Fatalf("append-only log has %d entries, want %d (seed + new user + boundary + final; tail is not duplicated as rows)", got, len(history)+3)
	}
}

func TestCompactionKeepsConfiguredTailCountsAndReloadsConsistently(t *testing.T) {
	for _, keep := range []int{50, 2} {
		t.Run(fmt.Sprintf("keep_%d", keep), func(t *testing.T) {
			st := &fakeStore{}
			seed := plainSeedHistory(60)
			seedVisibleHistory(t, st, seed)
			p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
				if isSummaryRequest(req) {
					return textResp("KEEP_BRIEF", llm.Usage{PromptTokens: 20, CompletionTokens: 3, TotalTokens: 23}), nil
				}
				if isAckRequest(req) {
					return textResp("Got It", llm.Usage{PromptTokens: 6, CompletionTokens: 1, TotalTokens: 7}), nil
				}
				return textResp("FIRST_FINAL", llm.Usage{PromptTokens: 30, CompletionTokens: 2, TotalTokens: 32}), nil
			}}
			a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 5000, CompactAfterTokens: 100, KeepRecentMessages: keepRecentPtr(keep)})
			if err != nil {
				t.Fatal(err)
			}
			res, err := a.Send(context.Background(), "ses_keep_n", "NEWEST_USER")
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if res.Compactions != 1 || res.Content != "FIRST_FINAL" {
				t.Fatalf("result = %+v", res)
			}
			all := append(append([]llm.Message(nil), seed...), llm.Message{Role: llm.RoleUser, Content: "NEWEST_USER"})
			wantTail := append([]llm.Message(nil), all[len(all)-keep:]...)
			if !isAckRequest(p.request(1)) {
				t.Fatalf("call 1 is not the ack request: %+v", p.request(1))
			}
			ackPrompt := p.request(1).Messages[len(p.request(1).Messages)-1].Content
			wantReq := []llm.Message{
				{Role: llm.RoleUser, Content: ackPrompt},
				{Role: llm.RoleAssistant, Content: "Got It"},
				{Role: llm.RoleUser, Content: sessionlog.CompactionContinueMessage},
			}
			wantReq = append(wantReq, wantTail...)
			if !reflect.DeepEqual(p.request(2).Messages, wantReq) {
				t.Fatalf("main request differs from [summary]+last %d messages", keep)
			}
			bs := compactionEntries(t, st)
			if len(bs) != 1 || len(bs[0].KeptMessages) != keep || !reflect.DeepEqual(bs[0].KeptMessages, wantTail) {
				t.Fatalf("kept metadata mismatch for keep=%d: %+v", keep, bs)
			}
			beforeReload := st.snapshot()
			if len(beforeReload) != keep+4 || !strings.Contains(beforeReload[0].Content, "KEEP_BRIEF") || beforeReload[1].Content != "Got It" || beforeReload[2].Content != sessionlog.CompactionContinueMessage || beforeReload[len(beforeReload)-1].Content != "FIRST_FINAL" {
				t.Fatalf("snapshot = %d messages, want summary handshake + tail + final", len(beforeReload))
			}

			// A fresh Agent must reload the same boundary from the store; its next
			// request is the persisted projection plus the new user message.
			p2 := &fakeProvider{fn: sequence(textResp("RELOAD_FINAL", llm.Usage{PromptTokens: 12, CompletionTokens: 2, TotalTokens: 14}))}
			a2, err := agent.New(agent.Options{Provider: p2, Store: st, ContextLimitTokens: 50000, CompactAfterTokens: 40000, KeepRecentMessages: keepRecentPtr(keep)})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a2.Send(context.Background(), "ses_keep_n", "AFTER_RELOAD"); err != nil {
				t.Fatalf("reload Send: %v", err)
			}
			wantReloadReq := append(append([]llm.Message(nil), beforeReload...), llm.Message{Role: llm.RoleUser, Content: "AFTER_RELOAD"})
			if !reflect.DeepEqual(p2.request(0).Messages, wantReloadReq) {
				t.Fatalf("fresh Agent reload request differs from persisted summary+tail projection")
			}
			if got := st.snapshot(); len(got) != len(beforeReload)+2 || got[len(got)-1].Content != "RELOAD_FINAL" {
				t.Fatalf("tail/later messages after reload = %+v", got)
			}
		})
	}
}

func TestKeptTailExceedingContextLimitReturnsExplicitError(t *testing.T) {
	st := &fakeStore{}
	seedVisibleHistory(t, st, []llm.Message{
		{Role: llm.RoleUser, Content: "START_OLD"},
		{Role: llm.RoleAssistant, Content: "calling read", ToolCalls: []llm.ToolCall{{ID: "huge_call", Name: "read_file", Arguments: "{}"}}},
		{Role: llm.RoleTool, Content: strings.Repeat("HUGE_TOOL_RESULT ", 1500), ToolCallID: "huge_call", Name: "read_file"},
	})
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			return textResp("SHORT_BRIEF", llm.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}), nil
		}
		if isAckRequest(req) {
			return textResp("Got It", llm.Usage{PromptTokens: 5, CompletionTokens: 1, TotalTokens: 6}), nil
		}
		t.Errorf("unexpected main provider call %d", call)
		return textResp("unexpected", llm.Usage{}), nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 2048, CompactAfterTokens: 500, KeepRecentMessages: keepRecentPtr(2)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_tail_limit", "NEWEST_USER")
	if err == nil || !strings.Contains(err.Error(), "context limit exceeded after compaction") || !strings.Contains(err.Error(), "kept 3 recent messages") {
		t.Fatalf("Send error = %v, want explicit post-compaction context-limit error naming kept tail", err)
	}
	if res.Compactions != 1 || p.callCount() != 2 {
		t.Fatalf("result=%+v provider calls=%d, want one summary+ack (no main call)", res, p.callCount())
	}
	bs := compactionEntries(t, st)
	if len(bs) != 1 || len(bs[0].KeptMessages) != 3 || bs[0].KeptMessages[0].Role != llm.RoleAssistant {
		t.Fatalf("persisted boundary tail = %+v", bs)
	}
	if got := len(st.logEntries()); got != 5 {
		t.Fatalf("log entries = %d, want seed3 + new user + boundary = 5", got)
	}
}

func TestNoOlderMessagesToCompactOverLimitReturnsErrorWithoutSummary(t *testing.T) {
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		t.Errorf("provider must not be called: call %d", call)
		return llm.Response{}, nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 120, CompactAfterTokens: 50, KeepRecentMessages: keepRecentPtr(100)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Send(context.Background(), "ses_no_old", strings.Repeat("x", 600))
	if err == nil || !strings.Contains(err.Error(), "context limit exceeded") {
		t.Fatalf("Send error = %v, want context limit error", err)
	}
	if p.callCount() != 0 || len(compactionEntries(t, st)) != 0 {
		t.Fatalf("provider calls=%d boundaries=%d, want no summary when all messages are kept tail", p.callCount(), len(compactionEntries(t, st)))
	}
	if got := len(st.logEntries()); got != 1 {
		t.Fatalf("log entries = %d, want only the appended user message", got)
	}
}
