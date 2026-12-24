package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// makeV1Database writes a schema version 1 mote database the same way the
// previous release would have created it.
func makeV1Database(t *testing.T) string {
	t.Helper()
	p := newDatabase(t)
	// Reset to a v1-shaped database: drop the v2 objects and their metadata.
	rawExec(t, p,
		`DROP TABLE shell_logs`,
		`DROP TABLE memories`,
		`DROP TABLE session_log`,
		`DROP TABLE sessions`,
		`DROP TABLE settings`,
		`UPDATE meta SET value = '1' WHERE key = 'schema_version'`,
		`PRAGMA user_version = 1`,
	)
	return p
}

func queryRaw(t *testing.T, path, query string, args ...any) [][]string {
	t.Helper()
	db, err := sql.Open("sqlite", fileDSN(path, url.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatalf("raw query %q: %v", query, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			switch x := v.(type) {
			case nil:
				row[i] = "NULL"
			case []byte:
				row[i] = string(x)
			default:
				row[i] = fmt.Sprintf("%v", x)
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSchemaConstants(t *testing.T) {
	if SchemaVersion != 4 {
		t.Fatalf("SchemaVersion = %d, want 4", SchemaVersion)
	}
	if MinSchemaVersion != 1 {
		t.Fatalf("MinSchemaVersion = %d, want 1", MinSchemaVersion)
	}
}

func TestV1DatabaseMigratesToCurrent(t *testing.T) {
	p := makeV1Database(t)
	info, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.SchemaVersion != 1 {
		t.Fatalf("pre-migration schema = %d, want 1", info.SchemaVersion)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatalf("Open(v1): %v", err)
	}
	if s.SchemaVersion() != 4 {
		t.Fatalf("SchemaVersion after migration = %d, want 4", s.SchemaVersion())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err = Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.SchemaVersion != 4 {
		t.Fatalf("post-migration schema = %d, want 4", info.SchemaVersion)
	}
	if rows := queryRaw(t, p, `SELECT value FROM meta WHERE key = 'schema_version'`); len(rows) != 1 || rows[0][0] != "4" {
		t.Fatalf("meta schema_version = %v", rows)
	}
	if rows := queryRaw(t, p, `PRAGMA user_version`); len(rows) != 1 || rows[0][0] != "4" {
		t.Fatalf("user_version = %v", rows)
	}
	for _, table := range []string{"settings", "sessions", "session_log", "shell_logs", "memories"} {
		if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table); len(rows) != 1 {
			t.Fatalf("table %s missing after migration: %v", table, rows)
		}
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'messages'`); len(rows) != 0 {
		t.Fatalf("legacy messages table still exists: %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_session_log_session_type_seq'`); len(rows) != 1 {
		t.Fatalf("session log index missing after migration: %v", rows)
	}
	// The migrated database is fully usable through the append-only API.
	s, err = Open(p)
	if err != nil {
		t.Fatalf("reopen migrated database: %v", err)
	}
	defer s.Close()
	created, err := s.CreateSession(context.Background(), "migrated")
	if err != nil {
		t.Fatalf("CreateSession on migrated database: %v", err)
	}
	if _, err := s.AppendLog(context.Background(), created.ID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "hi"}); err != nil {
		t.Fatalf("AppendLog on migrated database: %v", err)
	}
	if err := s.SetSetting(context.Background(), SettingLLMModel, "test-model"); err != nil {
		t.Fatalf("SetSetting on migrated database: %v", err)
	}
}

func TestMigrationRollsBackOnFailure(t *testing.T) {
	p := makeV1Database(t)
	// A conflicting settings table makes the v2 migration fail midway.
	rawExec(t, p, `CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`)
	if s, err := Open(p); err == nil {
		_ = s.Close()
		t.Fatal("Open succeeded despite conflicting schema object")
	}
	if rows := queryRaw(t, p, `SELECT value FROM meta WHERE key = 'schema_version'`); len(rows) != 1 || rows[0][0] != "1" {
		t.Fatalf("meta schema_version after failed migration = %v", rows)
	}
	if rows := queryRaw(t, p, `PRAGMA user_version`); len(rows) != 1 || rows[0][0] != "1" {
		t.Fatalf("user_version after failed migration = %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'sessions'`); len(rows) != 0 {
		t.Fatalf("sessions table survived a failed migration: %v", rows)
	}
	info, err := Inspect(p)
	if err != nil {
		t.Fatalf("Inspect after failed migration: %v", err)
	}
	if info.SchemaVersion != 1 {
		t.Fatalf("schema after failed migration = %d, want 1", info.SchemaVersion)
	}
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	first, err := s.CreateSession(ctx, "First")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first.ID, "ses_") || len(first.ID) <= len("ses_") {
		t.Fatalf("session id = %q, want ses_ prefix", first.ID)
	}
	if first.Title != "First" || first.CreatedAt != first.UpdatedAt {
		t.Fatalf("created session = %+v", first)
	}
	for _, stamp := range []string{first.CreatedAt, first.UpdatedAt} {
		parsed, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || parsed.Location() != time.UTC {
			t.Fatalf("timestamp %q not UTC RFC3339Nano: %v", stamp, err)
		}
	}
	time.Sleep(2 * time.Millisecond)
	second, err := s.CreateSession(ctx, "Second")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatal("session ids are not unique")
	}

	list, err := s.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("ListSessions order = %+v, want second then first", list)
	}

	got, err := s.GetSession(ctx, first.ID)
	if err != nil || got != first {
		t.Fatalf("GetSession = %+v, %v; want %+v", got, err, first)
	}

	time.Sleep(2 * time.Millisecond)
	if err := s.RenameSession(ctx, first.ID, "Renamed"); err != nil {
		t.Fatal(err)
	}
	renamed, err := s.GetSession(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "Renamed" || renamed.CreatedAt != first.CreatedAt {
		t.Fatalf("renamed session = %+v", renamed)
	}
	if renamed.UpdatedAt == first.UpdatedAt {
		t.Fatal("RenameSession did not refresh updated_at")
	}
	list, err = s.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].ID != first.ID {
		t.Fatalf("ListSessions after rename = %+v, want renamed session first", list)
	}

	if err := s.DeleteSession(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, second.ID); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("GetSession after delete err = %v", err)
	}
	list, err = s.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("ListSessions after delete = %+v", list)
	}
}

func TestMissingSessionReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepathJoinTemp(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const missing = "ses_missing"

	if _, err := s.GetSession(ctx, missing); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("GetSession err = %v, want NotFound", err)
	}
	if err := s.RenameSession(ctx, missing, "x"); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("RenameSession err = %v, want NotFound", err)
	}
	if err := s.DeleteSession(ctx, missing); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("DeleteSession err = %v, want NotFound", err)
	}
	if _, err := s.AppendLog(ctx, missing, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "x"}); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("AppendLog err = %v, want NotFound", err)
	}
	if _, err := s.ListMessages(ctx, missing); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("ListMessages err = %v, want NotFound", err)
	}
}

func TestSessionLogRoundTripOrderingAndProjection(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess, err := s.CreateSession(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}

	calls := []llm.ToolCall{
		{ID: "call_1", Name: "read_file", Arguments: `{"path":"a.txt"}`},
		{ID: "call_2", Name: "list_dir", Arguments: `{}`},
	}
	usage := llm.Usage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28}
	events := []struct {
		typ  sessionlog.Type
		data any
	}{
		{sessionlog.TypeUser, sessionlog.UserMessageData{Text: "hello"}},
		{sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "checking", Reasoning: "private reasoning", ToolCalls: calls, FinishReason: "tool_calls", Usage: &usage}},
		{sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call_1", Name: "read_file", Arguments: `{"path":"a.txt"}`}},
		{sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call_2", Name: "list_dir", Arguments: `{}`}},
		{sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call_1", Name: "read_file", Content: "file body"}},
		{sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call_2", Name: "list_dir", Content: "entries"}},
		{sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "done"}},
	}
	for i, e := range events {
		if i == 3 {
			time.Sleep(2 * time.Millisecond)
		}
		got, err := s.AppendLog(ctx, sess.ID, e.typ, e.data)
		if err != nil {
			t.Fatalf("AppendLog(%d): %v", i, err)
		}
		if got.Seq != int64(i+1) || got.Type != e.typ || got.Time == "" || len(got.Data) == 0 {
			t.Fatalf("AppendLog(%d) = %+v", i, got)
		}
		if _, err := time.Parse(time.RFC3339Nano, got.Time); err != nil {
			t.Fatalf("AppendLog(%d) time %q: %v", i, got.Time, err)
		}
	}

	entries, err := s.ListLog(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(events) {
		t.Fatalf("ListLog len = %d, want %d", len(entries), len(events))
	}
	for i, e := range events {
		if entries[i].Seq != int64(i+1) || entries[i].Type != e.typ || entries[i].Time == "" {
			t.Fatalf("entry %d = %+v, want type %s seq %d", i, entries[i], e.typ, i+1)
		}
	}
	var assistant sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(entries[1], &assistant); err != nil {
		t.Fatal(err)
	}
	if assistant.Reasoning != "private reasoning" || len(assistant.ToolCalls) != 2 || assistant.FinishReason != "tool_calls" || assistant.Usage == nil || assistant.Usage.TotalTokens != 28 {
		t.Fatalf("persisted assistant log data = %+v", assistant)
	}

	wantVisible := []llm.Message{
		{Role: llm.RoleUser, Content: "hello"},
		{Role: llm.RoleAssistant, Content: "checking", ToolCalls: calls},
		{Role: llm.RoleTool, Content: "file body", ToolCallID: "call_1", Name: "read_file"},
		{Role: llm.RoleTool, Content: "entries", ToolCallID: "call_2", Name: "list_dir"},
		{Role: llm.RoleAssistant, Content: "done"},
	}
	got, err := s.ListModelMessages(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantVisible) {
		t.Fatalf("ListModelMessages = %+v\nwant %+v", got, wantVisible)
	}
	legacy, err := s.ListMessages(ctx, sess.ID)
	if err != nil || !reflect.DeepEqual(legacy, wantVisible) {
		t.Fatalf("ListMessages = %+v, %v; want model-visible projection", legacy, err)
	}
	encoded, _ := json.Marshal(got)
	if strings.Contains(string(encoded), "private reasoning") || strings.Contains(string(encoded), "reasoning") {
		t.Fatalf("model-visible projection leaked reasoning: %s", encoded)
	}

	after, err := s.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.UpdatedAt == sess.UpdatedAt {
		t.Fatal("AppendLog did not refresh session updated_at")
	}
	if after.CreatedAt != sess.CreatedAt || after.Title != sess.Title {
		t.Fatalf("session metadata changed unexpectedly: %+v", after)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rows := queryRaw(t, p, `SELECT seq, type, time, data FROM session_log WHERE session_id = ? ORDER BY seq ASC`, sess.ID)
	if len(rows) != len(events) {
		t.Fatalf("raw session_log rows = %d, want %d", len(rows), len(events))
	}
	for i, row := range rows {
		if row[0] != fmt.Sprintf("%d", i+1) || row[1] != string(events[i].typ) || row[2] == "" || row[3] == "" {
			t.Fatalf("raw session_log row %d = %v", i, row)
		}
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'messages'`); len(rows) != 0 {
		t.Fatalf("messages table should be gone: %v", rows)
	}
}

func TestDeleteSessionCascadesLog(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	keep, err := s.CreateSession(ctx, "keep")
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.CreateSession(ctx, "gone")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{keep.ID, gone.ID, gone.ID} {
		if _, err := s.AppendLog(ctx, id, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "msg"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteSession(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	if msgs, err := s.ListMessages(ctx, keep.ID); err != nil || len(msgs) != 1 {
		t.Fatalf("kept session messages = %+v, %v", msgs, err)
	}
	if _, err := s.ListLog(ctx, gone.ID); failure.CodeOf(err) != failure.NotFound {
		t.Fatalf("ListLog(deleted) err = %v, want NotFound", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if rows := queryRaw(t, p, `SELECT COUNT(*) FROM session_log WHERE session_id = ?`, gone.ID); len(rows) != 1 || rows[0][0] != "0" {
		t.Fatalf("deleted session still has log entries: %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT COUNT(*) FROM session_log WHERE session_id = ?`, keep.ID); len(rows) != 1 || rows[0][0] != "1" {
		t.Fatalf("kept session lost log entries: %v", rows)
	}
	if rows := queryRaw(t, p, `PRAGMA foreign_key_check`); len(rows) != 0 {
		t.Fatalf("foreign_key_check after delete = %v", rows)
	}
}

func TestSettingsUpsert(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepathJoinTemp(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if v, ok, err := s.GetSetting(ctx, SettingLLMBaseURL); err != nil || ok || v != "" {
		t.Fatalf("GetSetting(missing) = %q, %v, %v", v, ok, err)
	}
	if err := s.SetSetting(ctx, SettingLLMBaseURL, "http://localhost:1234/v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, SettingLLMModel, "model-a"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetSetting(ctx, SettingLLMBaseURL); err != nil || !ok || v != "http://localhost:1234/v1" {
		t.Fatalf("GetSetting = %q, %v, %v", v, ok, err)
	}
	if err := s.SetSetting(ctx, SettingLLMModel, "model-b"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetSetting(ctx, SettingLLMModel); err != nil || !ok || v != "model-b" {
		t.Fatalf("GetSetting after overwrite = %q, %v, %v", v, ok, err)
	}
	if err := s.SetSetting(ctx, SettingLLMAPIKey, ""); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetSetting(ctx, SettingLLMAPIKey); err != nil || !ok || v != "" {
		t.Fatalf("GetSetting(empty value) = %q, %v, %v", v, ok, err)
	}
	if v, ok, err := s.GetSetting(ctx, SettingLLMBaseURL); err != nil || !ok || v != "http://localhost:1234/v1" {
		t.Fatalf("unrelated setting changed: %q, %v, %v", v, ok, err)
	}
}

// filepathJoinTemp returns a fresh database path inside t.TempDir.
func filepathJoinTemp(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "main.db")
}
