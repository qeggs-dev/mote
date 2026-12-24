package store

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
)

func columnNames(t *testing.T, path, table string) []string {
	t.Helper()
	rows := queryRaw(t, path, `PRAGMA table_info(`+table+`)`)
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) > 1 {
			names = append(names, r[1])
		}
	}
	return names
}

func TestSchemaV4TablesAndMigrationFromV3(t *testing.T) {
	ctx := context.Background()
	p := newDatabase(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.SchemaVersion() != 4 {
		t.Fatalf("new database schema = %d, want 4", s.SchemaVersion())
	}
	sess, err := s.CreateSession(ctx, "kept across v4 migration")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, SettingLLMModel, "v3-model"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Turn the database back into the shape a schema v3 binary would have left:
	// v4 tables absent and both version markers at 3.
	rawExec(t, p,
		`DROP TABLE shell_logs`,
		`DROP TABLE memories`,
		`UPDATE meta SET value = '3' WHERE key = 'schema_version'`,
		`PRAGMA user_version = 3`,
	)
	info, err := Inspect(p)
	if err != nil || info.SchemaVersion != 3 {
		t.Fatalf("downgraded Inspect = %+v, %v", info, err)
	}
	s, err = Open(p)
	if err != nil {
		t.Fatalf("Open(v3): %v", err)
	}
	if s.SchemaVersion() != 4 {
		t.Fatalf("schema after v3->v4 migration = %d, want 4", s.SchemaVersion())
	}
	if _, err := s.GetSession(ctx, sess.ID); err != nil {
		t.Fatalf("existing session lost during v3->v4 migration: %v", err)
	}
	if v, ok, err := s.GetSetting(ctx, SettingLLMModel); err != nil || !ok || v != "v3-model" {
		t.Fatalf("setting after migration = %q, %v, %v", v, ok, err)
	}
	if _, err := s.CreateMemory(ctx, "written after migration", []string{"m"}); err != nil {
		t.Fatalf("CreateMemory after migration: %v", err)
	}
	if id, err := s.SaveShellLog(ctx, ShellLog{Command: "echo hi", Cwd: "/ws", ExitCode: 0, Stdout: []byte("hi\n")}); err != nil || id != 1 {
		t.Fatalf("SaveShellLog after migration = %d, %v", id, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err = Inspect(p)
	if err != nil || info.SchemaVersion != 4 {
		t.Fatalf("post-migration Inspect = %+v, %v", info, err)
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

	wantShell := []string{"id", "command", "cwd", "exit_code", "timed_out", "truncated", "stdout", "stderr", "duration_ms", "created_at", "task_id"}
	if got := columnNames(t, p, "shell_logs"); strings.Join(got, ",") != strings.Join(wantShell, ",") {
		t.Fatalf("shell_logs columns = %v, want %v", got, wantShell)
	}
	wantMemories := []string{"id", "content", "tags", "created_at", "updated_at"}
	if got := columnNames(t, p, "memories"); strings.Join(got, ",") != strings.Join(wantMemories, ",") {
		t.Fatalf("memories columns = %v, want %v", got, wantMemories)
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'index' AND name IN ('idx_shell_logs_created_at','idx_memories_updated_at') ORDER BY name`); len(rows) != 2 {
		t.Fatalf("v4 indexes missing: %v", rows)
	}
}

func TestSchemaV4MigrationRollsBackOnFailure(t *testing.T) {
	p := newDatabase(t)
	rawExec(t, p,
		`DROP TABLE shell_logs`,
		`DROP TABLE memories`,
		`CREATE TABLE memories (id INTEGER PRIMARY KEY, junk TEXT)`,
		`UPDATE meta SET value = '3' WHERE key = 'schema_version'`,
		`PRAGMA user_version = 3`,
	)
	if s, err := Open(p); err == nil {
		_ = s.Close()
		t.Fatal("Open succeeded despite conflicting memories table")
	}
	if rows := queryRaw(t, p, `SELECT value FROM meta WHERE key = 'schema_version'`); len(rows) != 1 || rows[0][0] != "3" {
		t.Fatalf("meta schema_version after failed v4 migration = %v", rows)
	}
	if rows := queryRaw(t, p, `PRAGMA user_version`); len(rows) != 1 || rows[0][0] != "3" {
		t.Fatalf("user_version after failed v4 migration = %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'shell_logs'`); len(rows) != 0 {
		t.Fatalf("shell_logs survived a rolled back v4 migration: %v", rows)
	}
	if info, err := Inspect(p); err != nil || info.SchemaVersion != 3 {
		t.Fatalf("Inspect after failed migration = %+v, %v", info, err)
	}
}

func TestShellLogStoreRoundTripAndPersistence(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	stdout := []byte{0x00, 0xff, 'h', 'i', '\n'}
	stderr := []byte("warn: bad\n")
	id1, err := s.SaveShellLog(ctx, ShellLog{
		Command: "echo hi", Cwd: "/workspace", ExitCode: -1, TimedOut: true, Truncated: true,
		Stdout: stdout, Stderr: stderr, DurationMs: 1234, TaskID: "task-9",
	})
	if err != nil || id1 != 1 {
		t.Fatalf("SaveShellLog = %d, %v; want id 1", id1, err)
	}
	id2, err := s.SaveShellLog(ctx, ShellLog{Command: "true", Cwd: "/workspace", ExitCode: 0})
	if err != nil || id2 != 2 {
		t.Fatalf("SaveShellLog(empty streams) = %d, %v; want id 2", id2, err)
	}
	got, err := s.GetShellLog(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id1 || got.Command != "echo hi" || got.Cwd != "/workspace" || got.ExitCode != -1 ||
		!got.TimedOut || !got.Truncated || got.DurationMs != 1234 || got.TaskID != "task-9" {
		t.Fatalf("GetShellLog metadata = %+v", got)
	}
	if !bytes.Equal(got.Stdout, stdout) || !bytes.Equal(got.Stderr, stderr) {
		t.Fatalf("GetShellLog streams = %q / %q; want %q / %q", got.Stdout, got.Stderr, stdout, stderr)
	}
	if _, err := time.Parse(time.RFC3339Nano, got.CreatedAt); err != nil {
		t.Fatalf("created_at %q is not RFC3339Nano: %v", got.CreatedAt, err)
	}
	empty, err := s.GetShellLog(ctx, id2)
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Stdout) != 0 || len(empty.Stderr) != 0 || empty.TimedOut || empty.Truncated || empty.TaskID != "" {
		t.Fatalf("empty shell log = %+v", empty)
	}
	if _, err := s.GetShellLog(ctx, 999); failure.CodeOf(err) != failure.NotFound || !strings.Contains(err.Error(), "999") {
		t.Fatalf("GetShellLog(missing) err = %v, want NotFound mentioning 999", err)
	}
	list, err := s.ListShellLogs(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != 2 || list[1].ID != 1 {
		t.Fatalf("ListShellLogs order = %+v, want newest first", list)
	}
	if list[1].StdoutBytes != len(stdout) || list[1].StderrBytes != len(stderr) || !list[1].TimedOut || !list[1].Truncated || list[1].TaskID != "task-9" {
		t.Fatalf("ListShellLogs summary = %+v", list[1])
	}
	if limited, err := s.ListShellLogs(ctx, 1); err != nil || len(limited) != 1 || limited[0].ID != 2 {
		t.Fatalf("ListShellLogs(1) = %+v, %v", limited, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if rows := queryRaw(t, p, `SELECT typeof(stdout), length(stdout), typeof(stderr), length(stderr) FROM shell_logs WHERE id = ?`, id1); len(rows) != 1 || rows[0][0] != "blob" || rows[0][2] != "blob" {
		t.Fatalf("shell_logs storage = %v", rows)
	}
	if rows := queryRaw(t, p, `SELECT task_id IS NULL FROM shell_logs WHERE id = ?`, id2); len(rows) != 1 || rows[0][0] != "1" {
		t.Fatalf("task_id for synchronous log should be NULL: %v", rows)
	}

	// The log survives a close/reopen (same mote.db) and keeps raw bytes.
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	again, err := s.GetShellLog(ctx, id1)
	if err != nil {
		t.Fatalf("GetShellLog after reopen: %v", err)
	}
	if !bytes.Equal(again.Stdout, stdout) || !bytes.Equal(again.Stderr, stderr) || again.Command != "echo hi" || !again.Truncated {
		t.Fatalf("reopened shell log = %+v", again)
	}
	id3, err := s.SaveShellLog(ctx, ShellLog{Command: "next", Cwd: "/workspace"})
	if err != nil || id3 != 3 {
		t.Fatalf("SaveShellLog after reopen = %d, %v; want 3", id3, err)
	}
}

func TestMemoryStoreRoundTripSearchAndPersistence(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateMemory(ctx, "First note about goroutines and tests", []string{"go", "test"})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != 1 || first.CreatedAt == "" || first.CreatedAt != first.UpdatedAt || strings.Join(first.Tags, ",") != "go,test" {
		t.Fatalf("CreateMemory = %+v", first)
	}
	if _, err := time.Parse(time.RFC3339Nano, first.CreatedAt); err != nil {
		t.Fatalf("memory timestamp %q: %v", first.CreatedAt, err)
	}
	second, err := s.CreateMemory(ctx, "Second note: 100% done _under_ score !! bang", nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != 2 || second.Tags == nil || len(second.Tags) != 0 {
		t.Fatalf("second memory = %+v", second)
	}
	got, err := s.GetMemory(ctx, first.ID)
	if err != nil || got.Content != first.Content || strings.Join(got.Tags, ",") != "go,test" {
		t.Fatalf("GetMemory = %+v, %v", got, err)
	}
	if _, err := s.GetMemory(ctx, 999); failure.CodeOf(err) != failure.NotFound || !strings.Contains(err.Error(), "999") {
		t.Fatalf("GetMemory(missing) err = %v", err)
	}

	search := func(q string, limit int) []int64 {
		t.Helper()
		found, err := s.SearchMemories(ctx, q, limit)
		if err != nil {
			t.Fatalf("SearchMemories(%q): %v", q, err)
		}
		ids := make([]int64, 0, len(found))
		for _, m := range found {
			ids = append(ids, m.ID)
		}
		return ids
	}
	if ids := search("goroutines", 10); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("search goroutines = %v", ids)
	}
	if ids := search("FIRST", 10); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("search should be ASCII case-insensitive: %v", ids)
	}
	if ids := search("go test", 10); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("search by tags / multi-term = %v", ids)
	}
	if ids := search("first missing", 10); len(ids) != 0 {
		t.Fatalf("multi-term search must AND terms: %v", ids)
	}
	if ids := search("note", 10); len(ids) != 2 || ids[0] != 2 || ids[1] != 1 {
		t.Fatalf("search note order = %v, want newest first [2 1]", ids)
	}
	if ids := search("note", 1); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("search limit = %v", ids)
	}
	// LIKE wildcards in the query are literals, not patterns.
	if ids := search("100%", 10); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("literal %% search = %v", ids)
	}
	if ids := search("_under_", 10); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("literal _ search = %v", ids)
	}
	if ids := search("!!", 10); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("literal ! search = %v", ids)
	}
	if ids := search("%", 10); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("bare %% must not match everything: %v", ids)
	}
	if ids := search("_", 10); len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("bare _ must not match everything: %v", ids)
	}
	if ids := search("' OR 1=1 --", 10); len(ids) != 0 {
		t.Fatalf("SQL-looking query matched unexpectedly: %v", ids)
	}
	if ids := search("   ", 10); len(ids) != 0 {
		t.Fatalf("blank query = %v", ids)
	}
	all, err := s.ListMemories(ctx, 10)
	if err != nil || len(all) != 2 || all[0].ID != 2 || all[1].ID != 1 {
		t.Fatalf("ListMemories = %+v, %v", all, err)
	}
	if one, err := s.ListMemories(ctx, 1); err != nil || len(one) != 1 || one[0].ID != 2 {
		t.Fatalf("ListMemories(1) = %+v, %v", one, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if rows := queryRaw(t, p, `SELECT tags FROM memories WHERE id = 1`); len(rows) != 1 || rows[0][0] != `["go","test"]` {
		t.Fatalf("stored tags JSON = %v", rows)
	}

	// Memories live in mote.db and survive restart; the same DB also serves logs.
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	after, err := s.GetMemory(ctx, first.ID)
	if err != nil || after.Content != first.Content || strings.Join(after.Tags, ",") != "go,test" {
		t.Fatalf("memory after reopen = %+v, %v", after, err)
	}
	if ids := search("goroutines", 10); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("search after reopen = %v", ids)
	}
	third, err := s.CreateMemory(ctx, "third after restart", []string{"restart"})
	if err != nil || third.ID != 3 {
		t.Fatalf("CreateMemory after reopen = %+v, %v", third, err)
	}
	if id, err := s.SaveShellLog(ctx, ShellLog{Command: "echo", Cwd: "/w", Stdout: []byte("x")}); err != nil || id != 1 {
		t.Fatalf("shell log in same DB = %d, %v", id, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A row-level check that memory content itself was never treated as SQL.
	if rows := queryRaw(t, p, `SELECT COUNT(*) FROM memories`); len(rows) != 1 || rows[0][0] != "3" {
		t.Fatalf("memories count after SQL-looking search = %v", rows)
	}
}
func TestV4DataSurvivesEncryptionRoundTrip(t *testing.T) {
	ctx := context.Background()
	p := filepathJoinTemp(t)
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.SaveShellLog(ctx, ShellLog{Command: "echo secret", Cwd: "/ws", ExitCode: 0, Stdout: []byte("secret-stdout-bytes"), Stderr: []byte("secret-stderr-bytes")})
	if err != nil {
		t.Fatal(err)
	}
	mem, err := s.CreateMemory(ctx, "secret memory content", []string{"private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := EncryptDatabaseFile(p, "correct horse battery staple"); err != nil {
		t.Fatalf("EncryptDatabaseFile: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, plaintext := range []string{"secret memory content", "secret-stdout-bytes", "echo secret"} {
		if bytes.Contains(raw, []byte(plaintext)) {
			t.Fatalf("encrypted database still contains plaintext %q", plaintext)
		}
	}
	if enc, err := IsEncryptedFile(p); err != nil || !enc {
		t.Fatalf("IsEncryptedFile after encrypt = %v, %v", enc, err)
	}
	if err := DecryptDatabaseFile(p, "correct horse battery staple"); err != nil {
		t.Fatalf("DecryptDatabaseFile: %v", err)
	}
	s, err = Open(p)
	if err != nil {
		t.Fatalf("Open after decrypt: %v", err)
	}
	defer s.Close()
	entry, err := s.GetShellLog(ctx, id)
	if err != nil || string(entry.Stdout) != "secret-stdout-bytes" || string(entry.Stderr) != "secret-stderr-bytes" {
		t.Fatalf("shell log after encryption round trip = %+v, %v", entry, err)
	}
	got, err := s.GetMemory(ctx, mem.ID)
	if err != nil || got.Content != "secret memory content" || strings.Join(got.Tags, ",") != "private" {
		t.Fatalf("memory after encryption round trip = %+v, %v", got, err)
	}
}
