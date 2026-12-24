package store

import (
	"context"
	"database/sql"

	"github.com/qeggs-dev/mote/internal/failure"
)

// applySchemaV4 creates the schema version 4 objects: durable shell logs with
// separate stdout/stderr byte streams and durable memories. The caller owns the
// surrounding transaction and the schema_version/user_version update.
func applySchemaV4(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE shell_logs (
		  id          INTEGER PRIMARY KEY AUTOINCREMENT,
		  command     TEXT NOT NULL,
		  cwd         TEXT NOT NULL,
		  exit_code   INTEGER NOT NULL,
		  timed_out   INTEGER NOT NULL CHECK (timed_out IN (0, 1)),
		  truncated   INTEGER NOT NULL CHECK (truncated IN (0, 1)),
		  stdout      BLOB NOT NULL,
		  stderr      BLOB NOT NULL,
		  duration_ms INTEGER NOT NULL,
		  created_at  TEXT NOT NULL,
		  task_id     TEXT
		)`,
		`CREATE INDEX idx_shell_logs_created_at ON shell_logs(created_at)`,
		`CREATE TABLE memories (
		  id         INTEGER PRIMARY KEY AUTOINCREMENT,
		  content    TEXT NOT NULL,
		  tags       TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tags)),
		  created_at TEXT NOT NULL,
		  updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX idx_memories_updated_at ON memories(updated_at)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return classify(err, failure.DBCorrupt)
		}
	}
	return nil
}
