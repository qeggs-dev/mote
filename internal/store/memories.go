package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
)

// Memory is one durable note stored in the shared mote.db database. Tags is a
// JSON string array in SQLite and a decoded slice in Go.
type Memory struct {
	ID        int64    `json:"id"`
	Content   string   `json:"content"`
	Tags      []string `json:"tags"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

func memoryNotFound(id int64) error {
	return failure.New(failure.NotFound, "memory %d not found", id)
}

func encodeMemoryTags(tags []string) (string, error) {
	if tags == nil {
		tags = []string{}
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return "", failure.Wrap(failure.Internal, err, "encode memory tags")
	}
	return string(raw), nil
}

func decodeMemoryTags(raw string) ([]string, error) {
	tags := []string{}
	if strings.TrimSpace(raw) == "" || raw == "null" {
		return tags, nil
	}
	if err := json.Unmarshal([]byte(raw), &tags); err != nil {
		return nil, failure.Wrap(failure.DBCorrupt, err, "decode memory tags")
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, nil
}

func scanMemory(scanner interface{ Scan(...any) error }) (Memory, error) {
	var m Memory
	var rawTags string
	if err := scanner.Scan(&m.ID, &m.Content, &rawTags, &m.CreatedAt, &m.UpdatedAt); err != nil {
		return Memory{}, err
	}
	tags, err := decodeMemoryTags(rawTags)
	if err != nil {
		return Memory{}, err
	}
	m.Tags = tags
	return m, nil
}

// CreateMemory stores one memory and returns the complete persisted record.
func (s *Store) CreateMemory(ctx context.Context, content string, tags []string) (Memory, error) {
	encoded, err := encodeMemoryTags(tags)
	if err != nil {
		return Memory{}, err
	}
	now := nowStamp(time.Now())
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO memories(content, tags, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		content, encoded, now, now)
	if err != nil {
		return Memory{}, classifyOp(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Memory{}, classifyOp(err)
	}
	decoded, err := decodeMemoryTags(encoded)
	if err != nil {
		return Memory{}, err
	}
	return Memory{ID: id, Content: content, Tags: decoded, CreatedAt: now, UpdatedAt: now}, nil
}

// GetMemory returns one memory by id or failure.NotFound.
func (s *Store) GetMemory(ctx context.Context, id int64) (Memory, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, content, tags, created_at, updated_at FROM memories WHERE id = ?`, id)
	m, err := scanMemory(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Memory{}, memoryNotFound(id)
	}
	if err != nil {
		var fe *failure.Error
		if errors.As(err, &fe) {
			return Memory{}, err
		}
		return Memory{}, classifyOp(err)
	}
	return m, nil
}

// escapeLike escapes a literal search term for a LIKE ... ESCAPE '!' pattern.
func escapeLike(term string) string {
	replacer := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return replacer.Replace(term)
}

// SearchMemories returns memories whose content or tags contain every
// whitespace-separated term. Matching uses SQLite LIKE (ASCII case-insensitive)
// with all terms bound as parameters; %/_/! in the query are matched literally.
// Results are ordered newest first (id descending).
func (s *Store) SearchMemories(ctx context.Context, query string, limit int) ([]Memory, error) {
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return []Memory{}, nil
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	var b strings.Builder
	b.WriteString(`SELECT id, content, tags, created_at, updated_at FROM memories WHERE `)
	args := make([]any, 0, len(terms)*2+1)
	for i, term := range terms {
		if i > 0 {
			b.WriteString(` AND `)
		}
		b.WriteString(`(content LIKE ? ESCAPE '!' OR tags LIKE ? ESCAPE '!')`)
		pattern := "%" + escapeLike(term) + "%"
		args = append(args, pattern, pattern)
	}
	b.WriteString(` ORDER BY id DESC LIMIT ?`)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []Memory{}
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, classifyOp(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}

// ListMemories returns the newest memories first (id descending), up to limit.
func (s *Store) ListMemories(ctx context.Context, limit int) ([]Memory, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, content, tags, created_at, updated_at FROM memories ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, classifyOp(err)
	}
	defer rows.Close()
	out := []Memory{}
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, classifyOp(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyOp(err)
	}
	return out, nil
}
