package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
)

// nowStamp returns the UTC RFC3339Nano timestamp used for persisted rows.
func nowStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func sessionNotFound(id string) error {
	return failure.New(failure.NotFound, "session %q not found", id)
}

func newSessionID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", failure.Wrap(failure.Internal, err, "generate session id")
	}
	return "ses_" + hex.EncodeToString(b), nil
}

// CreateSession inserts a new session with a random ses_ id and UTC
// RFC3339Nano timestamps.
func (s *Store) CreateSession(ctx context.Context, title string) (Session, error) {
	now := nowStamp(time.Now())
	for attempt := 0; ; attempt++ {
		id, err := newSessionID()
		if err != nil {
			return Session{}, err
		}
		_, err = s.db.ExecContext(ctx,
			`INSERT INTO sessions(id, title, created_at, updated_at) VALUES (?, ?, ?, ?)`,
			id, title, now, now)
		if err == nil {
			return Session{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}, nil
		}
		if attempt < 8 && strings.Contains(strings.ToLower(err.Error()), "unique") {
			continue
		}
		return Session{}, classifyOp(err)
	}
}

// ListSessions returns all sessions ordered by updated_at descending.
func (s *Store) ListSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, created_at, updated_at FROM sessions ORDER BY updated_at DESC, id ASC`)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var se Session
		if err := rows.Scan(&se.ID, &se.Title, &se.CreatedAt, &se.UpdatedAt); err != nil {
			return nil, classifyOp(err)
		}
		out = append(out, se)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}

// GetSession returns one session or failure.NotFound.
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	var se Session
	err := s.db.QueryRowContext(ctx, `SELECT id, title, created_at, updated_at FROM sessions WHERE id = ?`, id).
		Scan(&se.ID, &se.Title, &se.CreatedAt, &se.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, sessionNotFound(id)
	}
	if err != nil {
		return Session{}, classifyOp(err)
	}
	return se, nil
}

// RenameSession changes a session title and refreshes updated_at. A missing
// session returns failure.NotFound.
func (s *Store) RenameSession(ctx context.Context, id, title string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?`, title, nowStamp(time.Now()), id)
	if err != nil {
		return classifyOp(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return classifyOp(err)
	}
	if n == 0 {
		return sessionNotFound(id)
	}
	return nil
}

// DeleteSession removes a session and all of its messages. A missing session
// returns failure.NotFound.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classifyOp(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_id = ?`, id); err != nil {
		return classifyOp(err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return classifyOp(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return classifyOp(err)
	}
	if n == 0 {
		return sessionNotFound(id)
	}
	if err := tx.Commit(); err != nil {
		return classifyOp(err)
	}
	return nil
}

// AppendMessage stores one message in a session and refreshes the session's
// updated_at in the same transaction. It returns the assigned seq.
func (s *Store) AppendMessage(ctx context.Context, sessionID string, m llm.Message) (int64, error) {
	toolCalls := m.ToolCalls
	if len(toolCalls) == 0 {
		toolCalls = []llm.ToolCall{}
	}
	encodedCalls, err := json.Marshal(toolCalls)
	if err != nil {
		return 0, failure.Wrap(failure.Internal, err, "encode tool calls")
	}
	now := nowStamp(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, classifyOp(err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, sessionNotFound(sessionID)
		}
		return 0, classifyOp(err)
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO messages(session_id, role, content, tool_calls, tool_call_id, name, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sessionID, string(m.Role), m.Content, string(encodedCalls), m.ToolCallID, m.Name, now)
	if err != nil {
		return 0, classifyOp(err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return 0, classifyOp(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, now, sessionID); err != nil {
		return 0, classifyOp(err)
	}
	if err := tx.Commit(); err != nil {
		return 0, classifyOp(err)
	}
	return seq, nil
}

// ListMessages returns all messages of a session in ascending seq order.
func (s *Store) ListMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	var exists int
	if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sessionNotFound(sessionID)
		}
		return nil, classifyOp(err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT role, content, tool_calls, tool_call_id, name FROM messages WHERE session_id = ? ORDER BY seq ASC`, sessionID)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []llm.Message{}
	for rows.Next() {
		var role, content, calls, callID, name string
		if err := rows.Scan(&role, &content, &calls, &callID, &name); err != nil {
			return nil, classifyOp(err)
		}
		m := llm.Message{Role: llm.Role(role), Content: content, ToolCallID: callID, Name: name}
		if strings.TrimSpace(calls) != "" && calls != "null" {
			var tc []llm.ToolCall
			if err := json.Unmarshal([]byte(calls), &tc); err != nil {
				return nil, failure.Wrap(failure.Internal, err, "decode tool calls")
			}
			if len(tc) > 0 {
				m.ToolCalls = tc
			}
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}

// classifyOp maps a storage error to a mote failure, preserving context
// cancellation as the underlying cause.
func classifyOp(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return failure.Wrap(failure.Internal, err, "operation canceled")
	}
	return classify(err, failure.Internal)
}
