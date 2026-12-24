package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
)

// createSessionLogTable creates the schema v3 append-only session log. The
// trigger rejects UPDATEs at the database boundary; UPDATE is never part of
// the public Store API either. Deleting a whole session cascades its log.
func createSessionLogTable(ctx context.Context, tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE session_log (
		  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		  seq INTEGER NOT NULL,
		  type TEXT NOT NULL CHECK (type IN ('system/message','user/message','assistant/message','tool/call','tool/result')),
		  time TEXT NOT NULL,
		  data TEXT NOT NULL CHECK (json_valid(data)),
		  PRIMARY KEY (session_id, seq)
		) WITHOUT ROWID`,
		`CREATE INDEX idx_session_log_session_type_seq ON session_log(session_id, type, seq)`,
		`CREATE TRIGGER session_log_append_only BEFORE UPDATE ON session_log BEGIN SELECT RAISE(ABORT, 'session_log is append-only'); END`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return classify(err, failure.DBCorrupt)
		}
	}
	return nil
}

type legacyMessageRow struct {
	sessionID, role, content, toolCalls, toolCallID, name, createdAt string
}

// migrateMessagesToLog implements schema v2 -> v3. Each legacy message becomes
// one or more append-only session log entries. Assistant messages with tool
// calls are expanded into an assistant/message plus explicit tool/call lines,
// while the assistant entry itself keeps the tool_calls needed for the
// model-visible projection. Sequence numbers restart at 1 per session.
func migrateMessagesToLog(ctx context.Context, tx *sql.Tx) error {
	if err := createSessionLogTable(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT session_id, role, content, tool_calls, tool_call_id, name, created_at FROM messages ORDER BY session_id ASC, seq ASC`)
	if err != nil {
		return classify(err, failure.DBCorrupt)
	}
	var legacy []legacyMessageRow
	for rows.Next() {
		var r legacyMessageRow
		if err := rows.Scan(&r.sessionID, &r.role, &r.content, &r.toolCalls, &r.toolCallID, &r.name, &r.createdAt); err != nil {
			_ = rows.Close()
			return classify(err, failure.DBCorrupt)
		}
		legacy = append(legacy, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return classify(err, failure.DBCorrupt)
	}
	if err := rows.Close(); err != nil {
		return classify(err, failure.DBCorrupt)
	}

	nextSeq := map[string]int64{}
	appendEntry := func(sessionID string, typ sessionlog.Type, at string, data any) error {
		encoded, err := json.Marshal(data)
		if err != nil {
			return failure.Wrap(failure.Internal, err, "encode migrated session log data")
		}
		seq := nextSeq[sessionID] + 1
		nextSeq[sessionID] = seq
		if _, err := tx.ExecContext(ctx, `INSERT INTO session_log(session_id, seq, type, time, data) VALUES (?, ?, ?, ?, ?)`, sessionID, seq, string(typ), at, string(encoded)); err != nil {
			return classify(err, failure.DBCorrupt)
		}
		return nil
	}
	for _, r := range legacy {
		switch llm.Role(r.role) {
		case llm.RoleUser:
			if err := appendEntry(r.sessionID, sessionlog.TypeUser, r.createdAt, sessionlog.UserMessageData{Text: r.content}); err != nil {
				return err
			}
		case llm.RoleSystem:
			if err := appendEntry(r.sessionID, sessionlog.TypeSystem, r.createdAt, sessionlog.SystemMessageData{Text: r.content}); err != nil {
				return err
			}
		case llm.RoleAssistant:
			var calls []llm.ToolCall
			if s := strings.TrimSpace(r.toolCalls); s != "" && s != "null" {
				if err := json.Unmarshal([]byte(s), &calls); err != nil {
					return failure.Wrap(failure.DBCorrupt, err, "decode legacy assistant tool calls")
				}
			}
			if err := appendEntry(r.sessionID, sessionlog.TypeAssistant, r.createdAt, sessionlog.AssistantMessageData{Content: r.content, ToolCalls: calls}); err != nil {
				return err
			}
			for _, call := range calls {
				if err := appendEntry(r.sessionID, sessionlog.TypeToolCall, r.createdAt, sessionlog.ToolCallData{CallID: call.ID, Name: call.Name, Arguments: call.Arguments}); err != nil {
					return err
				}
			}
		case llm.RoleTool:
			if err := appendEntry(r.sessionID, sessionlog.TypeToolResult, r.createdAt, sessionlog.ToolResultData{CallID: r.toolCallID, Name: r.name, Content: r.content}); err != nil {
				return err
			}
		default:
			return failure.New(failure.DBCorrupt, "cannot migrate legacy message with role %q", r.role)
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE messages`); err != nil {
		return classify(err, failure.DBCorrupt)
	}
	return nil
}
