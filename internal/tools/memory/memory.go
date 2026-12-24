// Package memory provides the model-facing, deliberately limited interface to
// mote's SQLite-backed memory store. Tools only accept structured arguments and
// call parameterized store methods; no model-supplied SQL is ever executed.
package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tool"
)

const (
	// WriteToolName stores a memory.
	WriteToolName = "memory_write"
	// SearchToolName searches memories and returns id + bounded summary.
	SearchToolName = "memory_search"
	// ReadToolName returns one complete memory by id.
	ReadToolName = "memory_read"
	// ListToolName lists recent memories (metadata + summary).
	ListToolName = "memory_list"

	// MaxMemoryContentBytes bounds one memory's content.
	MaxMemoryContentBytes = 64 * 1024
	// MaxMemoryTags is the largest number of tags accepted per memory.
	MaxMemoryTags = 16
	// MaxMemoryTagRunes bounds one tag.
	MaxMemoryTagRunes = 64
	// MaxMemoryQueryBytes bounds a search query.
	MaxMemoryQueryBytes = 1024
	// DefaultMemorySearchLimit is used when memory_search.limit is omitted.
	DefaultMemorySearchLimit = 10
	// MaxMemorySearchLimit is the largest accepted memory_search.limit.
	MaxMemorySearchLimit = 50
	// DefaultMemoryListLimit is used when memory_list.limit is omitted.
	DefaultMemoryListLimit = 20
	// MaxMemoryListLimit is the largest accepted memory_list.limit.
	MaxMemoryListLimit = 50
	// MaxMemorySnippetRunes bounds one search/list summary.
	MaxMemorySnippetRunes = 240
)

// Store is the limited persistence interface used by the memory tools. The
// shared *store.Store implementation satisfies it; callers cannot supply SQL.
type Store interface {
	CreateMemory(ctx context.Context, content string, tags []string) (store.Memory, error)
	GetMemory(ctx context.Context, id int64) (store.Memory, error)
	SearchMemories(ctx context.Context, query string, limit int) ([]store.Memory, error)
	ListMemories(ctx context.Context, limit int) ([]store.Memory, error)
}

// Toolkit exposes memory_write, memory_search, memory_read and memory_list.
type Toolkit struct{ store Store }

// New returns the memory tools backed by st. A nil store yields an error on
// execution rather than panicking.
func New(st Store) *Toolkit { return &Toolkit{store: st} }

// Tools returns the four memory tools in registration order.
func (t *Toolkit) Tools() []tool.Tool {
	return []tool.Tool{
		&writeTool{tk: t},
		&searchTool{tk: t},
		&readTool{tk: t},
		&listTool{tk: t},
	}
}

func decodeArgs(args json.RawMessage, dst any) error {
	trimmed := strings.TrimSpace(string(args))
	if trimmed == "" {
		trimmed = "{}"
	}
	if err := json.Unmarshal([]byte(trimmed), dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// tagList accepts either a JSON array of strings or one comma-separated string.
type tagList []string

func (t *tagList) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*t = nil
		return nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*t = strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ';' })
		return nil
	case '[':
		var arr []string
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return errors.New("tags must be an array of strings or a comma-separated string")
		}
		*t = arr
		return nil
	default:
		return errors.New("tags must be an array of strings or a comma-separated string")
	}
}

func normalizeTags(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > MaxMemoryTagRunes {
			return nil, fmt.Errorf("tag %q is longer than %d characters", tag, MaxMemoryTagRunes)
		}
		for _, r := range tag {
			if unicode.IsControl(r) {
				return nil, fmt.Errorf("tag %q contains control characters", tag)
			}
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
		if len(out) > MaxMemoryTags {
			return nil, fmt.Errorf("at most %d tags are allowed", MaxMemoryTags)
		}
	}
	return out, nil
}

func tagsText(tags []string) string {
	if len(tags) == 0 {
		return "(none)"
	}
	return strings.Join(tags, ", ")
}

// summarize collapses whitespace and bounds a memory content preview.
func summarize(content string) string {
	collapsed := strings.Join(strings.Fields(content), " ")
	if utf8.RuneCountInString(collapsed) <= MaxMemorySnippetRunes {
		return collapsed
	}
	runes := []rune(collapsed)
	return string(runes[:MaxMemorySnippetRunes]) + "…"
}

// ---- memory_write ----

type writeTool struct{ tk *Toolkit }

type writeArgs struct {
	Description string  `json:"description"`
	Content     *string `json:"content"`
	Tags        tagList `json:"tags"`
}

func (t *writeTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        WriteToolName,
		Description: "Store a durable memory (a note, decision or fact) in the shared SQLite database so later sessions and restarts can recall it. Required: description and non-empty content (max 64 KiB). Optional tags accept an array of strings or one comma-separated string (max 16 tags, 64 characters each). Returns the new numeric memory_id; use memory_search, memory_read and memory_list to retrieve memories. The memory store exposes only these structured tools, never raw SQL.",
		Parameters:  json.RawMessage(writeSchema),
	}
}

func (t *writeTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var a writeArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Content == nil {
		return "", errors.New("content is required")
	}
	content := *a.Content
	if strings.TrimSpace(content) == "" {
		return "", errors.New("content must not be empty")
	}
	if len(content) > MaxMemoryContentBytes {
		return "", fmt.Errorf("content is too large (%d bytes); the limit is %d bytes", len(content), MaxMemoryContentBytes)
	}
	if strings.IndexByte(content, 0) >= 0 {
		return "", errors.New("content must not contain NUL bytes")
	}
	tags, err := normalizeTags(a.Tags)
	if err != nil {
		return "", err
	}
	if t.tk == nil || t.tk.store == nil {
		return "", errors.New("memory store is not configured")
	}
	m, err := t.tk.store.CreateMemory(ctx, content, tags)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("memory_id: %d\nSaved memory %d (%d bytes; tags: %s).\n", m.ID, m.ID, len(m.Content), tagsText(m.Tags)), nil
}

// ---- memory_search ----

type searchTool struct{ tk *Toolkit }

type searchArgs struct {
	Description string `json:"description"`
	Query       string `json:"query"`
	Limit       *int   `json:"limit"`
}

func (t *searchTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        SearchToolName,
		Description: "Search stored memories by keywords. query is required and is split on whitespace; every term must appear in the content or tags (SQLite LIKE, ASCII case-insensitive; %, _ and ! in the query are matched literally). Returns up to limit (default 10, max 50) entries newest first, each with id, tags, updated_at and a bounded summary. Use memory_read with an id for the full content. The query is always bound as a parameter, never executed as SQL.",
		Parameters:  json.RawMessage(searchSchema),
	}
}

func (t *searchTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var a searchArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	query := strings.TrimSpace(a.Query)
	if query == "" {
		return "", errors.New("query is required and must not be empty")
	}
	if len(query) > MaxMemoryQueryBytes {
		return "", fmt.Errorf("query is too long (%d bytes); the limit is %d bytes", len(query), MaxMemoryQueryBytes)
	}
	limit := DefaultMemorySearchLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > MaxMemorySearchLimit {
		return "", fmt.Errorf("limit must be between 1 and %d", MaxMemorySearchLimit)
	}
	if t.tk == nil || t.tk.store == nil {
		return "", errors.New("memory store is not configured")
	}
	found, err := t.tk.store.SearchMemories(ctx, query, limit+1)
	if err != nil {
		return "", err
	}
	truncated := false
	if len(found) > limit {
		found = found[:limit]
		truncated = true
	}
	var b strings.Builder
	if len(found) == 0 {
		fmt.Fprintf(&b, "No memories matched query %q (limit %d).\n", query, limit)
	} else {
		fmt.Fprintf(&b, "memory_search: query=%q results=%d (newest first, limit %d)\n", query, len(found), limit)
		for _, m := range found {
			fmt.Fprintf(&b, "- id: %d | tags: %s | updated_at: %s\n  %s\n", m.ID, tagsText(m.Tags), m.UpdatedAt, summarize(m.Content))
		}
	}
	if truncated {
		fmt.Fprintf(&b, "\n[truncated: reached limit %d; refine the query or raise limit (max %d)]\n", limit, MaxMemorySearchLimit)
	}
	return b.String(), nil
}

// ---- memory_read ----

type readTool struct{ tk *Toolkit }

type readArgs struct {
	Description string `json:"description"`
	ID          *int64 `json:"id"`
}

func (t *readTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ReadToolName,
		Description: "Read one stored memory in full by its numeric id. Returns memory_id, created_at, updated_at, tags and the complete content (memories are capped at 64 KiB when written). A missing id is a clear error listing the requested id. Use memory_search or memory_list to discover ids.",
		Parameters:  json.RawMessage(readSchema),
	}
}

func (t *readTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var a readArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.ID == nil {
		return "", errors.New("id is required")
	}
	if *a.ID <= 0 {
		return "", errors.New("id must be a positive integer")
	}
	if t.tk == nil || t.tk.store == nil {
		return "", errors.New("memory store is not configured")
	}
	m, err := t.tk.store.GetMemory(ctx, *a.ID)
	if err != nil {
		if failure.CodeOf(err) == failure.NotFound {
			return "", fmt.Errorf("memory %d not found", *a.ID)
		}
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "memory_id: %d\n", m.ID)
	fmt.Fprintf(&b, "created_at: %s\n", m.CreatedAt)
	fmt.Fprintf(&b, "updated_at: %s\n", m.UpdatedAt)
	fmt.Fprintf(&b, "tags: %s\n", tagsText(m.Tags))
	b.WriteString("content:\n")
	b.WriteString(m.Content)
	if !strings.HasSuffix(m.Content, "\n") {
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// ---- memory_list ----

type listTool struct{ tk *Toolkit }

type listArgs struct {
	Description string `json:"description"`
	Limit       *int   `json:"limit"`
}

func (t *listTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ListToolName,
		Description: "List stored memories newest first with id, tags, updated_at and a bounded summary. Optional limit defaults to 20 and is capped at 50. This returns metadata and summaries only; call memory_read with an id to get the full content.",
		Parameters:  json.RawMessage(listSchema),
	}
}

func (t *listTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var a listArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	limit := DefaultMemoryListLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > MaxMemoryListLimit {
		return "", fmt.Errorf("limit must be between 1 and %d", MaxMemoryListLimit)
	}
	if t.tk == nil || t.tk.store == nil {
		return "", errors.New("memory store is not configured")
	}
	all, err := t.tk.store.ListMemories(ctx, limit+1)
	if err != nil {
		return "", err
	}
	truncated := false
	if len(all) > limit {
		all = all[:limit]
		truncated = true
	}
	var b strings.Builder
	if len(all) == 0 {
		b.WriteString("No memories stored.\n")
		return b.String(), nil
	}
	fmt.Fprintf(&b, "memory_list: %d memories (newest first, limit %d)\n", len(all), limit)
	for _, m := range all {
		fmt.Fprintf(&b, "- id: %d | tags: %s | updated_at: %s\n  %s\n", m.ID, tagsText(m.Tags), m.UpdatedAt, summarize(m.Content))
	}
	if truncated {
		fmt.Fprintf(&b, "\n[truncated: reached limit %d; raise limit (max %d)]\n", limit, MaxMemoryListLimit)
	}
	return b.String(), nil
}

var writeSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this memory operation is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "content": {
      "type": "string",
      "description": "Required. The memory text to store. Non-empty, at most 65536 bytes, no NUL bytes. Newlines are allowed."
    },
    "tags": {
      "type": "array",
      "items": {"type": "string"},
      "description": "Optional tags as an array of strings (a single comma-separated string is also accepted at runtime). Up to 16 unique tags, each trimmed, single-line and at most 64 characters."
    }
  },
  "required": ["description", "content"],
  "additionalProperties": false
}`

var searchSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this memory operation is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "query": {
      "type": "string",
      "description": "Required. Keywords to search for. Whitespace separates terms; every term must match content or tags (ASCII case-insensitive). At most 1024 bytes."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 50,
      "description": "Optional maximum number of memories to return. Defaults to 10; maximum 50. The result marks truncation when the limit is reached."
    }
  },
  "required": ["description", "query"],
  "additionalProperties": false
}`

var readSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this memory operation is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "id": {
      "type": "integer",
      "description": "Required. Numeric memory id returned by memory_write or shown by memory_search / memory_list. Must be a positive integer."
    }
  },
  "required": ["description", "id"],
  "additionalProperties": false
}`

var listSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this memory operation is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 50,
      "description": "Optional maximum number of memories to list. Defaults to 20; maximum 50."
    }
  },
  "required": ["description"],
  "additionalProperties": false
}`
