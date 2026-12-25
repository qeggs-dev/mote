// Package title provides the built-in title tool. It updates the title of the
// session that the Host bound to the tool at construction time; the model can
// never choose or address a session id.
package title

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tool"
)

const (
	// ToolName is the model-visible name of the title tool.
	ToolName = "title"
	// MaxTitleRunes is the maximum rune length accepted for a title.
	MaxTitleRunes = store.MaxSessionTitleRunes
)

// Store is the persistence slice the title tool needs. *store.Store satisfies
// it. UpdateSessionTitle performs the store-level title validation again.
type Store interface {
	UpdateSessionTitle(ctx context.Context, id, title string) error
}

// Tool updates the title of one Host-bound session.
type Tool struct {
	store     Store
	sessionID string
}

// New returns a title tool permanently bound to sessionID. A blank session id
// or nil store makes Execute fail with a clear setup error.
func New(st Store, sessionID string) *Tool {
	return &Tool{store: st, sessionID: strings.TrimSpace(sessionID)}
}

// Definition exposes the title function schema to the model.
func (t *Tool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ToolName,
		Description: "Set the title of the current conversation to a short, recognizable label. Only the session this tool belongs to can be changed; there is no session id argument. Use this after the topic of the conversation is clear. The new title is shown in the session list.",
		Parameters:  json.RawMessage(titleSchema),
	}
}

// Execute validates description and title, updates the bound session, and
// returns a short confirmation containing the normalized title.
func (t *Tool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	if t == nil || t.store == nil {
		return "", errors.New("title: session store is not configured")
	}
	if t.sessionID == "" {
		return "", errors.New("title: no current session is bound to this tool")
	}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var in struct {
		Title json.RawMessage `json:"title"`
	}
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	raw := bytes.TrimSpace(in.Title)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", errors.New("title is required and must be a non-empty string")
	}
	var requested string
	if err := json.Unmarshal(raw, &requested); err != nil {
		return "", errors.New("title must be a string")
	}
	normalized, err := store.NormalizeSessionTitle(requested)
	if err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := t.store.UpdateSessionTitle(ctx, t.sessionID, normalized); err != nil {
		return "", fmt.Errorf("update current session title: %w", err)
	}
	return "Session title updated to: " + normalized, nil
}

const titleSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this title change is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "title": {
      "type": "string",
      "description": "Required. The new title for the current conversation, trimmed of surrounding whitespace. Must be non-empty, single line (no newline, tab or other control characters), and at most 120 characters. Keep it concise and recognizable; aim for a few words describing the session topic."
    }
  },
  "required": ["description", "title"],
  "additionalProperties": false
}`
