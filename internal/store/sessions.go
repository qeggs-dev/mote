package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/failure"
)

// MaxSessionTitleRunes is the maximum number of Unicode code points accepted
// for a session title.
const MaxSessionTitleRunes = 120

// NormalizeSessionTitle rejects any Unicode control character in the raw input
// (including a leading or trailing newline or tab), trims surrounding
// whitespace, and validates that the result is non-empty and at most
// MaxSessionTitleRunes runes. Control characters are rejected rather than
// normalized. The returned error is a plain validation error; Store methods
// wrap it as failure.BadRequest.
func NormalizeSessionTitle(raw string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", errors.New("title must be a single line without control characters")
		}
	}
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", errors.New("title must not be empty")
	}
	if utf8.RuneCountInString(title) > MaxSessionTitleRunes {
		return "", fmt.Errorf("title must be at most %d characters", MaxSessionTitleRunes)
	}
	return title, nil
}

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

// RenameSession changes a session title and refreshes updated_at. It is a
// compatibility alias for UpdateSessionTitle and applies the same title
// validation. A missing session returns failure.NotFound.
func (s *Store) RenameSession(ctx context.Context, id, title string) error {
	return s.UpdateSessionTitle(ctx, id, title)
}

// UpdateSessionTitle trims and validates title, then updates sessions.title and
// sessions.updated_at (UTC RFC3339Nano, like CreateSession) for id. Invalid
// titles return failure.BadRequest; a missing session returns
// failure.NotFound.
func (s *Store) UpdateSessionTitle(ctx context.Context, id, title string) error {
	normalized, err := NormalizeSessionTitle(title)
	if err != nil {
		return failure.New(failure.BadRequest, "invalid session title: %v", err)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET title = ?, updated_at = ? WHERE id = ?`, normalized, nowStamp(time.Now()), id)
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

// DeleteSession removes a session and its append-only log via the ON DELETE
// CASCADE foreign key. A missing session returns failure.NotFound.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classifyOp(err)
	}
	defer func() { _ = tx.Rollback() }()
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
