package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
)

// ShellLog is one persisted shell execution captured by the shell tool. Stdout
// and Stderr are the raw captured bytes of each stream (stored as SQLite BLOB,
// so arbitrary non-UTF-8 output round-trips unchanged). TaskID is reserved for
// the background task pool and is empty for synchronous runs.
type ShellLog struct {
	ID         int64  `json:"id"`
	Command    string `json:"command"`
	Cwd        string `json:"cwd"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out"`
	Truncated  bool   `json:"truncated"`
	Stdout     []byte `json:"-"`
	Stderr     []byte `json:"-"`
	DurationMs int64  `json:"duration_ms"`
	CreatedAt  string `json:"created_at"`
	TaskID     string `json:"task_id,omitempty"`
}

// ShellLogSummary is the metadata-only view returned by ListShellLogs.
type ShellLogSummary struct {
	ID          int64  `json:"id"`
	Command     string `json:"command"`
	Cwd         string `json:"cwd"`
	ExitCode    int    `json:"exit_code"`
	TimedOut    bool   `json:"timed_out"`
	Truncated   bool   `json:"truncated"`
	StdoutBytes int    `json:"stdout_bytes"`
	StderrBytes int    `json:"stderr_bytes"`
	DurationMs  int64  `json:"duration_ms"`
	CreatedAt   string `json:"created_at"`
	TaskID      string `json:"task_id,omitempty"`
}

func shellLogNotFound(id int64) error {
	return failure.New(failure.NotFound, "shell log %d not found", id)
}

// SaveShellLog inserts one captured execution and returns its auto-increment
// id. CreatedAt is filled with the current UTC RFC3339Nano timestamp when empty.
func (s *Store) SaveShellLog(ctx context.Context, entry ShellLog) (int64, error) {
	if entry.CreatedAt == "" {
		entry.CreatedAt = nowStamp(time.Now())
	}
	stdout := entry.Stdout
	if stdout == nil {
		stdout = []byte{}
	}
	stderr := entry.Stderr
	if stderr == nil {
		stderr = []byte{}
	}
	var taskID any
	if entry.TaskID != "" {
		taskID = entry.TaskID
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO shell_logs(command, cwd, exit_code, timed_out, truncated, stdout, stderr, duration_ms, created_at, task_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.Command, entry.Cwd, entry.ExitCode, boolInt(entry.TimedOut), boolInt(entry.Truncated),
		stdout, stderr, entry.DurationMs, entry.CreatedAt, taskID)
	if err != nil {
		return 0, classifyOp(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, classifyOp(err)
	}
	return id, nil
}

// GetShellLog returns one complete shell log including raw stdout/stderr bytes.
// A missing id returns failure.NotFound.
func (s *Store) GetShellLog(ctx context.Context, id int64) (ShellLog, error) {
	var e ShellLog
	var timedOut, truncated int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, command, cwd, exit_code, timed_out, truncated, stdout, stderr, duration_ms, created_at, COALESCE(task_id, '')
		 FROM shell_logs WHERE id = ?`, id).
		Scan(&e.ID, &e.Command, &e.Cwd, &e.ExitCode, &timedOut, &truncated, &e.Stdout, &e.Stderr,
			&e.DurationMs, &e.CreatedAt, &e.TaskID)
	if errors.Is(err, sql.ErrNoRows) {
		return ShellLog{}, shellLogNotFound(id)
	}
	if err != nil {
		return ShellLog{}, classifyOp(err)
	}
	e.TimedOut = timedOut != 0
	e.Truncated = truncated != 0
	return e, nil
}

// ListShellLogs returns metadata for the newest shell logs first. It never
// loads the stdout/stderr blobs. A limit <= 0 defaults to 20; the maximum is 200.
func (s *Store) ListShellLogs(ctx context.Context, limit int) ([]ShellLogSummary, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, command, cwd, exit_code, timed_out, truncated,
		        length(stdout), length(stderr), duration_ms, created_at, COALESCE(task_id, '')
		 FROM shell_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []ShellLogSummary{}
	for rows.Next() {
		var e ShellLogSummary
		var timedOut, truncated int
		if err := rows.Scan(&e.ID, &e.Command, &e.Cwd, &e.ExitCode, &timedOut, &truncated,
			&e.StdoutBytes, &e.StderrBytes, &e.DurationMs, &e.CreatedAt, &e.TaskID); err != nil {
			return nil, classifyOp(err)
		}
		e.TimedOut = timedOut != 0
		e.Truncated = truncated != 0
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
