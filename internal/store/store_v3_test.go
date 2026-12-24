package store

import (
	"context"
	"database/sql"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

func makeV2DatabaseWithMessages(t *testing.T) string {
	t.Helper()
	p := newDatabase(t)
	rawExec(t, p,
		`DROP TABLE shell_logs`,
		`DROP TABLE memories`,
		`DROP TABLE session_log`,
		`CREATE TABLE messages (seq INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, role TEXT NOT NULL, content TEXT NOT NULL, tool_calls TEXT NOT NULL, tool_call_id TEXT NOT NULL, name TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX idx_messages_session_seq ON messages(session_id, seq)`,
		`INSERT INTO sessions(id, title, created_at, updated_at) VALUES ('ses_legacy', 'legacy chat', '2026-01-01T00:00:00Z', '2026-01-01T00:00:04Z')`,
		`INSERT INTO messages(session_id, role, content, tool_calls, tool_call_id, name, created_at) VALUES ('ses_legacy', 'user', 'hello legacy', '[]', '', '', '2026-01-01T00:00:01Z')`,
		`INSERT INTO messages(session_id, role, content, tool_calls, tool_call_id, name, created_at) VALUES ('ses_legacy', 'assistant', '', '[{"id":"call_legacy","name":"edit_file","arguments":"{\"path\":\"a.txt\"}"}]', '', '', '2026-01-01T00:00:02Z')`,
		`INSERT INTO messages(session_id, role, content, tool_calls, tool_call_id, name, created_at) VALUES ('ses_legacy', 'tool', 'edited', '[]', 'call_legacy', 'edit_file', '2026-01-01T00:00:03Z')`,
		`INSERT INTO messages(session_id, role, content, tool_calls, tool_call_id, name, created_at) VALUES ('ses_legacy', 'assistant', 'done', '[]', '', '', '2026-01-01T00:00:04Z')`,
		`UPDATE meta SET value = '2' WHERE key = 'schema_version'`,
		`PRAGMA user_version = 2`,
	)
	return p
}

func TestV2MessagesMigrateToSessionLog(t *testing.T) {
	ctx := context.Background()
	p := makeV2DatabaseWithMessages(t)
	info, err := Inspect(p)
	if err != nil || info.SchemaVersion != 2 {
		t.Fatalf("pre-migration Inspect = %+v, %v", info, err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatalf("Open(v2): %v", err)
	}
	if s.SchemaVersion() != 4 {
		t.Fatalf("schema after migration = %d, want 4", s.SchemaVersion())
	}
	log, err := s.ListLog(ctx, "ses_legacy")
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []sessionlog.Type{
		sessionlog.TypeUser, sessionlog.TypeAssistant, sessionlog.TypeToolCall, sessionlog.TypeToolResult, sessionlog.TypeAssistant,
	}
	if len(log) != len(wantTypes) {
		t.Fatalf("migrated log len = %d, want %d: %+v", len(log), len(wantTypes), log)
	}
	for i, typ := range wantTypes {
		if log[i].Seq != int64(i+1) || log[i].Type != typ {
			t.Fatalf("migrated log[%d] = seq %d type %s, want seq %d type %s", i, log[i].Seq, log[i].Type, i+1, typ)
		}
	}
	if log[0].Time != "2026-01-01T00:00:01Z" || log[1].Time != "2026-01-01T00:00:02Z" {
		t.Fatalf("migration did not preserve legacy timestamps: %+v", log)
	}
	var asst sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(log[1], &asst); err != nil {
		t.Fatal(err)
	}
	if len(asst.ToolCalls) != 1 || asst.ToolCalls[0].ID != "call_legacy" || asst.ToolCalls[0].Name != "edit_file" {
		t.Fatalf("migrated assistant data = %+v", asst)
	}
	var call sessionlog.ToolCallData
	if err := sessionlog.DecodeData(log[2], &call); err != nil {
		t.Fatal(err)
	}
	if call.CallID != "call_legacy" || call.Name != "edit_file" || call.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("migrated tool/call data = %+v", call)
	}
	var result sessionlog.ToolResultData
	if err := sessionlog.DecodeData(log[3], &result); err != nil {
		t.Fatal(err)
	}
	if result.CallID != "call_legacy" || result.Name != "edit_file" || result.Content != "edited" {
		t.Fatalf("migrated tool/result data = %+v", result)
	}

	want := []llm.Message{
		{Role: llm.RoleUser, Content: "hello legacy"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call_legacy", Name: "edit_file", Arguments: `{"path":"a.txt"}`}}},
		{Role: llm.RoleTool, Content: "edited", ToolCallID: "call_legacy", Name: "edit_file"},
		{Role: llm.RoleAssistant, Content: "done"},
	}
	got, err := s.ListModelMessages(ctx, "ses_legacy")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("migrated model messages = %+v, want %+v", got, want)
	}

	// Per-session sequence restarts at 1 for a fresh session.
	other, err := s.CreateSession(ctx, "other")
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.AppendLog(ctx, other.ID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "next"})
	if err != nil || e.Seq != 1 {
		t.Fatalf("new session first log seq = %+v, %v", e, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'messages'`); len(rows) != 0 {
		t.Fatalf("messages table survived migration: %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT COUNT(*) FROM session_log WHERE session_id = 'ses_legacy'`); len(rows) != 1 || rows[0][0] != "5" {
		t.Fatalf("session_log count after migration = %v, want 5", rows)
	}
}

func TestSessionLogRejectsUnknownTypeAndNilData(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepathJoinTemp(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess, err := s.CreateSession(ctx, "errors")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendLog(ctx, sess.ID, sessionlog.Type("not/a/type"), map[string]string{}); err == nil {
		t.Fatal("AppendLog accepted an unknown type")
	}
	if _, err := s.AppendLog(ctx, sess.ID, sessionlog.TypeUser, nil); err == nil {
		t.Fatal("AppendLog accepted nil data")
	}
}

func TestSessionLogUpdateIsRejectedByDatabaseTrigger(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.CreateSession(ctx, "append only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendLog(ctx, sess.ID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "immutable"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", fileDSN(p, url.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `UPDATE session_log SET data = '{}' WHERE session_id = ? AND seq = 1`, sess.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("direct UPDATE error = %v, want append-only trigger rejection", err)
	}
	// The original row is untouched after the rejected update.
	rows := queryRaw(t, p, `SELECT data FROM session_log WHERE session_id = ? AND seq = 1`, sess.ID)
	if len(rows) != 1 || !strings.Contains(rows[0][0], "immutable") {
		t.Fatalf("session_log row changed after rejected update: %v", rows)
	}
}
