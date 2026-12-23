// Package tool defines the shape shared by agent tools and their registries.
package tool

import (
	"context"
	"encoding/json"

	"github.com/qeggs-dev/mote/internal/llm"
)

// Tool is one callable capability exposed to a model.
type Tool interface {
	Definition() llm.ToolSpec
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

// Registry resolves model tool names to implementations and lists their schemas.
type Registry interface {
	Definitions() []llm.ToolSpec
	Execute(ctx context.Context, name string, args json.RawMessage) (string, error)
}
