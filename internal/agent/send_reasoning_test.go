package agent_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

func TestSendReasoningReplaysAcrossToolCallsTurnsAndToggles(t *testing.T) {
	echo := newFakeTool("echo", func(ctx context.Context, args json.RawMessage) (string, error) {
		return "echo:" + string(args), nil
	})
	st := &fakeStore{}
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		switch call {
		case 0:
			return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "working", Reasoning: "THINK_ONE", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "echo", Arguments: `{"text":"hi"}`}}}, FinishReason: "tool_calls", Usage: llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}}, nil
		case 1:
			return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "FIRST_DONE", Reasoning: "THINK_TWO"}, Usage: llm.Usage{PromptTokens: 20, CompletionTokens: 2, TotalTokens: 22}}, nil
		case 2:
			return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "SECOND_DONE", Reasoning: "THINK_THREE"}, Usage: llm.Usage{PromptTokens: 30, CompletionTokens: 2, TotalTokens: 32}}, nil
		default:
			return llm.Response{}, nil
		}
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, Tools: agent.NewRegistry(echo), SendReasoning: true})
	if err != nil {
		t.Fatal(err)
	}
	res1, err := a.Send(context.Background(), "ses_reasoning", "first")
	if err != nil {
		t.Fatalf("first Send: %v", err)
	}
	if res1.Content != "FIRST_DONE" || res1.Steps != 2 || res1.ToolCalls != 1 {
		t.Fatalf("first result = %+v", res1)
	}
	if p.callCount() != 2 {
		t.Fatalf("first Send provider calls = %d, want 2", p.callCount())
	}
	if !p.request(0).SendReasoning || !p.request(1).SendReasoning {
		t.Error("provider requests did not opt in to reasoning")
	}
	req1 := p.request(1)
	if len(req1.Messages) != 3 || req1.Messages[1].Role != llm.RoleAssistant || req1.Messages[1].Reasoning != "THINK_ONE" {
		t.Fatalf("second request after tool call = %+v, want prior assistant reasoning THINK_ONE", req1.Messages)
	}
	if req1.Messages[2].Role != llm.RoleTool || req1.Messages[2].ToolCallID != "c1" {
		t.Fatalf("tool pair absent in second request: %+v", req1.Messages)
	}
	noReason := st.snapshot()
	for i, m := range noReason {
		if m.Reasoning != "" {
			t.Errorf("default store projection message %d exposed reasoning %q", i, m.Reasoning)
		}
	}
	withReason, err := st.ListModelMessagesWithReasoning(context.Background(), "ses_reasoning")
	if err != nil {
		t.Fatal(err)
	}
	if len(withReason) != 4 || withReason[1].Reasoning != "THINK_ONE" || withReason[3].Reasoning != "THINK_TWO" {
		t.Fatalf("reasoning-inclusive store projection = %+v", withReason)
	}

	res2, err := a.Send(context.Background(), "ses_reasoning", "second")
	if err != nil {
		t.Fatalf("second Send: %v", err)
	}
	if res2.Content != "SECOND_DONE" {
		t.Fatalf("second result = %+v", res2)
	}
	if p.callCount() != 3 {
		t.Fatalf("provider calls after second Send = %d, want 3", p.callCount())
	}
	req2 := p.request(2)
	wantReasoning := map[int]string{1: "THINK_ONE", 3: "THINK_TWO"}
	for idx, want := range wantReasoning {
		if idx >= len(req2.Messages) || req2.Messages[idx].Reasoning != want {
			t.Errorf("second Send request[%d] reasoning = %q, want %q; messages=%+v", idx, req2.Messages[idx].Reasoning, want, req2.Messages)
		}
	}
	if len(req2.Messages) != 5 || req2.Messages[4].Role != llm.RoleUser || req2.Messages[4].Content != "second" {
		t.Fatalf("second Send request messages = %+v", req2.Messages)
	}

	// A new Agent with the default setting must strip reasoning even though the
	// store still has it, and must advertise SendReasoning=false to providers.
	pFalse := &fakeProvider{fn: sequence(textResp("FALSE_FINAL", llm.Usage{}))}
	aFalse, err := agent.New(agent.Options{Provider: pFalse, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aFalse.Send(context.Background(), "ses_reasoning", "third"); err != nil {
		t.Fatalf("default Send: %v", err)
	}
	if pFalse.request(0).SendReasoning {
		t.Error("default Agent set SendReasoning on provider request")
	}
	for i, m := range pFalse.request(0).Messages {
		if m.Reasoning != "" {
			t.Errorf("default Agent request message %d leaked reasoning %q", i, m.Reasoning)
		}
	}
	rawFalse, _ := json.Marshal(pFalse.request(0).Messages)
	if strings.Contains(string(rawFalse), "THINK_") {
		t.Fatalf("default Agent request contains prior reasoning: %s", rawFalse)
	}

	// Switching the same model back on for a fresh Agent replays persisted
	// reasoning from earlier turns (including the latest assistant reply).
	pTrue := &fakeProvider{fn: sequence(textResp("TRUE_FINAL", llm.Usage{}))}
	aTrue, err := agent.New(agent.Options{Provider: pTrue, Store: st, SendReasoning: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aTrue.Send(context.Background(), "ses_reasoning", "fourth"); err != nil {
		t.Fatalf("re-enabled Send: %v", err)
	}
	reqTrue := pTrue.request(0)
	if !reqTrue.SendReasoning {
		t.Error("re-enabled Agent did not set SendReasoning")
	}
	if len(reqTrue.Messages) != 9 || reqTrue.Messages[1].Reasoning != "THINK_ONE" || reqTrue.Messages[3].Reasoning != "THINK_TWO" || reqTrue.Messages[5].Reasoning != "THINK_THREE" {
		t.Fatalf("re-enabled Agent did not replay prior reasoning: %+v", reqTrue.Messages)
	}
	if reqTrue.Messages[8].Role != llm.RoleUser || reqTrue.Messages[8].Content != "fourth" {
		t.Fatalf("re-enabled request final message = %+v", reqTrue.Messages[len(reqTrue.Messages)-1])
	}
}

func TestSendReasoningSurvivesCompactionWithKeptTail(t *testing.T) {
	st := &fakeStore{}
	seedVisibleHistory(t, st, []llm.Message{
		{Role: llm.RoleUser, Content: "U1"},
		{Role: llm.RoleAssistant, Content: "A1", Reasoning: "OLD_REASONING_1"},
		{Role: llm.RoleUser, Content: "U2"},
		{Role: llm.RoleAssistant, Content: "A2", Reasoning: "OLD_REASONING_2"},
		{Role: llm.RoleUser, Content: "U3"},
		{Role: llm.RoleAssistant, Content: "A3", Reasoning: "TAIL_REASONING"},
	})
	p := &fakeProvider{fn: func(ctx context.Context, call int, req llm.Request) (llm.Response, error) {
		if isSummaryRequest(req) {
			return textResp("COMPACT_BRIEF", llm.Usage{PromptTokens: 30, CompletionTokens: 5, TotalTokens: 35}), nil
		}
		if isAckRequest(req) {
			return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "Got It", Reasoning: "ACK_THINK"}, Usage: llm.Usage{PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}}, nil
		}
		return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "DONE_AFTER", Reasoning: "FINAL_THINK"}, Usage: llm.Usage{PromptTokens: 20, CompletionTokens: 2, TotalTokens: 22}}, nil
	}}
	a, err := agent.New(agent.Options{Provider: p, Store: st, ContextLimitTokens: 5000, CompactAfterTokens: 1, KeepRecentMessages: keepRecentPtr(2), SendReasoning: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.Send(context.Background(), "ses_reason_comp", "NEW_TASK")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if res.Compactions != 1 || res.Steps != 1 || res.Content != "DONE_AFTER" {
		t.Fatalf("result = %+v", res)
	}
	if p.callCount() != 3 || !isSummaryRequest(p.request(0)) || !isAckRequest(p.request(1)) {
		t.Fatalf("provider calls = %d, want summary + ack + main", p.callCount())
	}
	rawSummary, _ := json.Marshal(p.request(0).Messages)
	for _, leaked := range []string{"OLD_REASONING", "TAIL_REASONING", "ACK_THINK", "FINAL_THINK"} {
		if strings.Contains(string(rawSummary), leaked) {
			t.Errorf("summary request leaked reasoning %q: %s", leaked, rawSummary)
		}
	}
	if !p.request(1).SendReasoning {
		t.Error("ack request should inherit SendReasoning option")
	}
	mainReq := p.request(2)
	if !mainReq.SendReasoning {
		t.Error("post-compaction main request did not set SendReasoning")
	}
	wantLen := 5 // summary user, ack, continue user, kept assistant tail (with reasoning), new task user
	if len(mainReq.Messages) != wantLen {
		t.Fatalf("post-compaction main messages = %d, want %d: %+v", len(mainReq.Messages), wantLen, mainReq.Messages)
	}
	if mainReq.Messages[0].Role != llm.RoleUser || !strings.Contains(mainReq.Messages[0].Content, "COMPACT_BRIEF") {
		t.Fatalf("summary user message = %+v", mainReq.Messages[0])
	}
	if mainReq.Messages[1].Role != llm.RoleAssistant || mainReq.Messages[1].Content != "Got It" || mainReq.Messages[1].Reasoning != "ACK_THINK" {
		t.Fatalf("ack message = %+v, want Got It with ack reasoning", mainReq.Messages[1])
	}
	if mainReq.Messages[2].Role != llm.RoleUser || mainReq.Messages[2].Content != sessionlog.CompactionContinueMessage {
		t.Fatalf("continue message = %+v", mainReq.Messages[2])
	}
	if mainReq.Messages[3].Role != llm.RoleAssistant || mainReq.Messages[3].Content != "A3" || mainReq.Messages[3].Reasoning != "TAIL_REASONING" {
		t.Fatalf("kept tail message = %+v, want reasoning preserved", mainReq.Messages[3])
	}
	if mainReq.Messages[4].Role != llm.RoleUser || mainReq.Messages[4].Content != "NEW_TASK" {
		t.Fatalf("last retained message = %+v", mainReq.Messages[4])
	}
	bs := compactionEntries(t, st)
	if len(bs) != 1 || bs[0].AckReasoning != "ACK_THINK" || len(bs[0].KeptMessages) != 2 || bs[0].KeptMessages[0].Reasoning != "TAIL_REASONING" || bs[0].OriginalMessages != 5 {
		t.Fatalf("persisted compaction boundary = %+v", bs)
	}

	defaultProjection := st.snapshot()
	if len(defaultProjection) != 6 {
		t.Fatalf("default projection length = %d, want 6: %+v", len(defaultProjection), defaultProjection)
	}
	for i, m := range defaultProjection {
		if m.Reasoning != "" {
			t.Errorf("default ModelMessages leaked reasoning at %d: %q", i, m.Reasoning)
		}
	}
	withReason, err := st.ListModelMessagesWithReasoning(context.Background(), "ses_reason_comp")
	if err != nil {
		t.Fatal(err)
	}
	wantReasoning := map[int]string{1: "ACK_THINK", 3: "TAIL_REASONING", 5: "FINAL_THINK"}
	for idx, want := range wantReasoning {
		if idx >= len(withReason) || withReason[idx].Reasoning != want {
			t.Errorf("reasoning projection[%d] = %q, want %q; all=%+v", idx, withReason[idx].Reasoning, want, withReason)
		}
	}
	if !reflect.DeepEqual(withReason[2], llm.Message{Role: llm.RoleUser, Content: sessionlog.CompactionContinueMessage}) {
		t.Errorf("continue message changed in reasoning projection: %+v", withReason[2])
	}

	// A fresh Agent loading the same boundary must reproduce the handshake and
	// kept reasoning exactly, then append its new user message.
	p2 := &fakeProvider{fn: sequence(textResp("AFTER_RELOAD", llm.Usage{}))}
	a2, err := agent.New(agent.Options{Provider: p2, Store: st, ContextLimitTokens: 50000, CompactAfterTokens: 40000, KeepRecentMessages: keepRecentPtr(2), SendReasoning: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a2.Send(context.Background(), "ses_reason_comp", "AFTER_RELOAD"); err != nil {
		t.Fatalf("reload Send: %v", err)
	}
	req := p2.request(0)
	if len(req.Messages) != 7 || req.Messages[1].Reasoning != "ACK_THINK" || req.Messages[3].Reasoning != "TAIL_REASONING" || req.Messages[5].Reasoning != "FINAL_THINK" || req.Messages[6].Content != "AFTER_RELOAD" {
		t.Fatalf("fresh Agent replay after compaction = %+v", req.Messages)
	}
}
