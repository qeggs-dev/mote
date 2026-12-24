package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// AppendLog appends one validated event to the append-only session log and
// returns the entry with its assigned per-session sequence number. There is no
// API to update or remove a single log line: corrections are new events, and
// deleting a whole session cascades its log.
func (s *Store) AppendLog(ctx context.Context, sessionID string, typ sessionlog.Type, data any) (sessionlog.Entry, error) {
	if !typ.Valid() {
		return sessionlog.Entry{}, failure.New(failure.Internal, "unknown session log type %q", typ)
	}
	if data == nil {
		return sessionlog.Entry{}, failure.New(failure.Internal, "session log data is required")
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return sessionlog.Entry{}, failure.Wrap(failure.Internal, err, "encode session log data")
	}
	now := nowStamp(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return sessionlog.Entry{}, classifyOp(err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sessionlog.Entry{}, sessionNotFound(sessionID)
		}
		return sessionlog.Entry{}, classifyOp(err)
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM session_log WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return sessionlog.Entry{}, classifyOp(err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO session_log(session_id, seq, type, time, data) VALUES (?, ?, ?, ?, ?)`,
		sessionID, seq, string(typ), now, string(encoded)); err != nil {
		return sessionlog.Entry{}, classifyOp(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE id = ?`, now, sessionID); err != nil {
		return sessionlog.Entry{}, classifyOp(err)
	}
	if err := tx.Commit(); err != nil {
		return sessionlog.Entry{}, classifyOp(err)
	}
	return sessionlog.Entry{Seq: seq, Type: typ, Time: now, Data: json.RawMessage(encoded)}, nil
}

// ListLog returns the complete append-only session log in seq order. It is the
// full audit/display view and includes reasoning, tool/call and tool/result
// records. Model context loading uses ListModelMessages instead.
func (s *Store) ListLog(ctx context.Context, sessionID string) ([]sessionlog.Entry, error) {
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT seq, type, time, data FROM session_log WHERE session_id = ? ORDER BY seq ASC`, sessionID)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []sessionlog.Entry{}
	for rows.Next() {
		var seq int64
		var typ, at, data string
		if err := rows.Scan(&seq, &typ, &at, &data); err != nil {
			return nil, classifyOp(err)
		}
		out = append(out, sessionlog.Entry{
			Seq:  seq,
			Type: sessionlog.Type(typ),
			Time: at,
			Data: json.RawMessage(data),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}

// ListModelMessages returns only the model-visible context projection of a
// session log: user/message, system/message, assistant/message (content and
// tool_calls only) and tool/result. It filters in SQL so reasoning, tool/call
// audit lines and other non-model data are never loaded for inference. It is
// the default reasoning-free projection.
func (s *Store) ListModelMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	return s.listModelMessages(ctx, sessionID, false)
}

// ListModelMessagesWithReasoning is the opt-in counterpart used by an Agent
// configured with SendReasoning. The SQL type filter is the same as
// ListModelMessages; the projection additionally keeps assistant reasoning
// (including a persisted compaction ack's reasoning and kept-message reasoning)
// so the Provider layer can replay it only when Request.SendReasoning is true.
func (s *Store) ListModelMessagesWithReasoning(ctx context.Context, sessionID string) ([]llm.Message, error) {
	return s.listModelMessages(ctx, sessionID, true)
}

func (s *Store) listModelMessages(ctx context.Context, sessionID string, includeReasoning bool) ([]llm.Message, error) {
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT type, data FROM session_log
		  WHERE session_id = ? AND type IN (?, ?, ?, ?)
		  ORDER BY seq ASC`,
		sessionID, string(sessionlog.TypeSystem), string(sessionlog.TypeUser), string(sessionlog.TypeAssistant), string(sessionlog.TypeToolResult))
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	projection := []sessionlog.Entry{}
	for rows.Next() {
		var typ, data string
		if err := rows.Scan(&typ, &data); err != nil {
			return nil, classifyOp(err)
		}
		projection = append(projection, sessionlog.Entry{Type: sessionlog.Type(typ), Data: json.RawMessage(data)})
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	msgs, err := sessionlog.ModelMessagesWithReasoning(projection, includeReasoning)
	if err != nil {
		return nil, failure.Wrap(failure.DBCorrupt, err, "project model-visible session context")
	}
	return msgs, nil
}

// ListMessages is the legacy name for the model-visible context projection.
func (s *Store) ListMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	return s.ListModelMessages(ctx, sessionID)
}
