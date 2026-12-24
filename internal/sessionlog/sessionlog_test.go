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
