package sessionlog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func entry(t *testing.T, seq int64, typ Type, data any) Entry {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return Entry{Seq: seq, Type: typ, Time: "2026-01-02T03:04:05Z", Data: raw}
}

func TestModelMessagesUsesOnlyModelVisibleContext(t *testing.T) {
	usage := llm.Usage{PromptTokens: 9, CompletionTokens: 4, TotalTokens: 13}
	entries := []Entry{
		entry(t, 1, TypeSystem, SystemMessageData{Text: "sys"}),
		entry(t, 2, TypeUser, UserMessageData{Text: "fix it"}),
		entry(t, 3, TypeAssistant, AssistantMessageData{
			Content:      "I will edit it.",
			Reasoning:    "SECRET THOUGHT",
			ToolCalls:    []llm.ToolCall{{ID: "call_1", Name: "edit_file", Arguments: "{}"}},
			FinishReason: "tool_calls",
			Usage:        &usage,
		}),
		entry(t, 4, TypeToolCall, ToolCallData{CallID: "call_1", Name: "edit_file", Arguments: "{}"}),
		entry(t, 5, TypeToolResult, ToolResultData{CallID: "call_1", Name: "edit_file", Content: "done"}),
		entry(t, 6, TypeAssistant, AssistantMessageData{Content: "Edited."}),
		entry(t, 7, Type("future/audit"), map[string]string{"ignore": "me"}),
	}
	got, err := ModelMessages(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5: %+v", len(got), got)
	}
	if got[0].Role != llm.RoleSystem || got[0].Content != "sys" {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].Role != llm.RoleUser || got[1].Content != "fix it" {
		t.Errorf("got[1] = %+v", got[1])
	}
	a := got[2]
	if a.Role != llm.RoleAssistant || a.Content != "I will edit it." || a.Reasoning != "" || len(a.ToolCalls) != 1 || a.ToolCalls[0].ID != "call_1" {
		t.Errorf("assistant projection = %+v (reasoning must not leak)", a)
	}
	if got[3].Role != llm.RoleTool || got[3].ToolCallID != "call_1" || got[3].Content != "done" || got[3].Name != "edit_file" {
		t.Errorf("tool projection = %+v", got[3])
	}
	if got[4].Role != llm.RoleAssistant || got[4].Content != "Edited." {
		t.Errorf("final projection = %+v", got[4])
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "SECRET THOUGHT") || strings.Contains(string(raw), "reasoning") {
		t.Errorf("model messages JSON leaked reasoning: %s", raw)
	}
}

func TestModelMessagesRejectsMalformedKnownData(t *testing.T) {
	_, err := ModelMessages([]Entry{{Seq: 1, Type: TypeAssistant, Data: json.RawMessage("{bad")}})
	if err == nil || !strings.Contains(err.Error(), "seq 1") {
		t.Fatalf("err = %v, want seq context", err)
	}
}

func TestModelMessagesRebuildsFromLatestCompactionBoundary(t *testing.T) {
	summaryUsage := llm.Usage{PromptTokens: 90, CompletionTokens: 12, TotalTokens: 102}
	entries := []Entry{
		entry(t, 1, TypeSystem, SystemMessageData{Text: "legacy system note"}),
		entry(t, 2, TypeUser, UserMessageData{Text: "OLD USER"}),
		entry(t, 3, TypeAssistant, AssistantMessageData{Content: "OLD ASSISTANT", Reasoning: "OLD THOUGHT", ToolCalls: []llm.ToolCall{{ID: "old_call", Name: "read_file", Arguments: "{}"}}}),
		entry(t, 4, TypeToolResult, ToolResultData{CallID: "old_call", Name: "read_file", Content: "OLD RESULT"}),
		entry(t, 5, TypeSystem, SystemMessageData{
			Text: "SUMMARY ONE", Compaction: true, OriginalMessages: 4, OriginalTokens: 5000,
			TriggerTokens: 4000, Strategy: CompactionStrategySummary, Usage: &summaryUsage,
		}),
		entry(t, 6, TypeUser, UserMessageData{Text: "after one"}),
		entry(t, 7, TypeAssistant, AssistantMessageData{Content: "answer one"}),
		entry(t, 8, TypeSystem, SystemMessageData{Text: "ORDINARY NOTE"}),
		entry(t, 9, TypeSystem, SystemMessageData{Text: "SUMMARY TWO", Compaction: true, Strategy: CompactionStrategySummary}),
		entry(t, 10, TypeUser, UserMessageData{Text: "after two"}),
		entry(t, 11, TypeAssistant, AssistantMessageData{Content: "answer two", Reasoning: "SECRET TWO"}),
	}
	got, err := ModelMessages(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("projected %d messages, want 3 (latest summary + subsequent): %+v", len(got), got)
	}
	if got[0].Role != llm.RoleSystem || got[0].Content != "SUMMARY TWO" {
		t.Errorf("got[0] = %+v, want latest summary first", got[0])
	}
	if got[1].Role != llm.RoleUser || got[1].Content != "after two" {
		t.Errorf("got[1] = %+v, want post-boundary user", got[1])
	}
	if got[2].Role != llm.RoleAssistant || got[2].Content != "answer two" || got[2].Reasoning != "" {
		t.Errorf("got[2] = %+v, want post-boundary assistant without reasoning", got[2])
	}
	raw, _ := json.Marshal(got)
	for _, old := range []string{"OLD USER", "OLD ASSISTANT", "OLD THOUGHT", "OLD RESULT", "SUMMARY ONE", "ORDINARY NOTE", "SECRET TWO"} {
		if strings.Contains(string(raw), old) {
			t.Errorf("projection retained pre-boundary text %q: %s", old, raw)
		}
	}
}

func TestModelMessagesOrdinarySystemNoteDoesNotReset(t *testing.T) {
	entries := []Entry{
		entry(t, 1, TypeUser, UserMessageData{Text: "before"}),
		entry(t, 2, TypeSystem, SystemMessageData{Text: "ordinary system note"}),
		entry(t, 3, TypeUser, UserMessageData{Text: "after"}),
	}
	got, err := ModelMessages(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Content != "before" || got[1].Role != llm.RoleSystem || got[1].Content != "ordinary system note" || got[2].Content != "after" {
		t.Fatalf("ordinary system note changed projection: %+v", got)
	}
	// Encoding a non-compaction note must not accidentally mark it as a boundary.
	raw, err := json.Marshal(SystemMessageData{Text: "legacy"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "compaction") {
		t.Fatalf("legacy system data contains compaction marker: %s", raw)
	}
}

func TestTypesValid(t *testing.T) {
	for _, typ := range []Type{TypeSystem, TypeUser, TypeAssistant, TypeToolCall, TypeToolResult} {
		if !typ.Valid() {
			t.Errorf("%s should be valid", typ)
		}
	}
	for _, typ := range []Type{"", "user", "tool/call/extra"} {
		if typ.Valid() {
			t.Errorf("%q should be invalid", typ)
		}
	}
}
