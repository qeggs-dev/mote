package store

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

func TestListModelMessagesUsesLatestCompactionBoundaryButKeepsFullLog(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "compaction.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess, err := s.CreateSession(ctx, "compaction store test")
	if err != nil {
		t.Fatal(err)
	}
	appendLog := func(typ sessionlog.Type, data any) sessionlog.Entry {
		t.Helper()
		e, err := s.AppendLog(ctx, sess.ID, typ, data)
		if err != nil {
			t.Fatalf("AppendLog(%s): %v", typ, err)
		}
		return e
	}
	appendLog(sessionlog.TypeUser, sessionlog.UserMessageData{Text: "FIRST REQUEST"})
	appendLog(sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "FIRST ANSWER", Reasoning: "OLD_REASONING_SECRET"})
	first := appendLog(sessionlog.TypeSystem, sessionlog.SystemMessageData{
		Text: "FIRST SUMMARY", Compaction: true, OriginalMessages: 2, OriginalTokens: 4000,
		TriggerTokens: 3000, Strategy: sessionlog.CompactionStrategySummary,
	})
	appendLog(sessionlog.TypeUser, sessionlog.UserMessageData{Text: "FOLLOW-UP"})
	appendLog(sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "FOLLOW-UP ANSWER"})
	kept := []llm.Message{
		{Role: llm.RoleAssistant, Content: "KEPT ASSISTANT", ToolCalls: []llm.ToolCall{{ID: "kept_call", Name: "read_file", Arguments: "{}"}}},
		{Role: llm.RoleTool, Content: "KEPT TOOL RESULT", ToolCallID: "kept_call", Name: "read_file"},
		{Role: llm.RoleAssistant, Content: "KEPT ANSWER"},
	}
	second := appendLog(sessionlog.TypeSystem, sessionlog.SystemMessageData{
		Text: "LATEST SUMMARY", Compaction: true, OriginalMessages: 5, OriginalTokens: 9000,
		TriggerTokens: 8000, Strategy: sessionlog.CompactionStrategySummary,
		Usage: &llm.Usage{PromptTokens: 100, CompletionTokens: 20, TotalTokens: 120}, KeptMessages: kept,
	})
	appendLog(sessionlog.TypeUser, sessionlog.UserMessageData{Text: "LATEST REQUEST"})

	msgs, err := s.ListModelMessages(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []llm.Message{
		{Role: llm.RoleSystem, Content: "LATEST SUMMARY"},
		kept[0], kept[1], kept[2],
		{Role: llm.RoleUser, Content: "LATEST REQUEST"},
	}
	if len(msgs) != len(want) {
		t.Fatalf("projection = %+v, want %+v", msgs, want)
	}
	for i := range want {
		if !reflect.DeepEqual(msgs[i], want[i]) {
			t.Errorf("projection[%d] = %+v, want %+v", i, msgs[i], want[i])
		}
	}

	log, err := s.ListLog(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 7 {
		t.Fatalf("full log has %d rows, want 7 (nothing pruned): %+v", len(log), log)
	}
	if log[1].Seq != 2 || !strings.Contains(string(log[1].Data), "OLD_REASONING_SECRET") {
		t.Fatalf("old assistant audit entry was lost: %+v", log[1])
	}
	if log[2].Seq != first.Seq || log[5].Seq != second.Seq {
		t.Fatalf("compaction entries seq = %d, %d; want %d, %d", log[2].Seq, log[5].Seq, first.Seq, second.Seq)
	}
	var boundary sessionlog.SystemMessageData
	if err := sessionlog.DecodeData(log[5], &boundary); err != nil {
		t.Fatal(err)
	}
	if !boundary.Compaction || boundary.Text != "LATEST SUMMARY" || boundary.OriginalMessages != 5 || boundary.OriginalTokens != 9000 || boundary.TriggerTokens != 8000 || boundary.Strategy != sessionlog.CompactionStrategySummary || boundary.Usage == nil || boundary.Usage.TotalTokens != 120 || !reflect.DeepEqual(boundary.KeptMessages, kept) {
		t.Fatalf("persisted compaction metadata = %+v", boundary)
	}
}
