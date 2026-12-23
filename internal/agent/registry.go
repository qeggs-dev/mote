package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
)

// Registry is an in-memory tool.Registry keyed by tool name. Definitions
// preserve registration order; a later duplicate replaces the earlier one.
type Registry struct {
	tools map[string]tool.Tool
	order []string
}

// NewRegistry builds a registry from the given tools. Nil tools are ignored.
func NewRegistry(tools ...tool.Tool) *Registry {
	r := &Registry{tools: make(map[string]tool.Tool, len(tools))}
	for _, t := range tools {
		if t == nil {
			continue
		}
		name := t.Definition().Name
		if _, exists := r.tools[name]; !exists {
			r.order = append(r.order, name)
		}
		r.tools[name] = t
	}
	return r
}

// Definitions returns the registered tool schemas in registration order.
func (r *Registry) Definitions() []llm.ToolSpec {
	if r == nil || len(r.order) == 0 {
		return nil
	}
	defs := make([]llm.ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		if t, ok := r.tools[name]; ok {
			defs = append(defs, t.Definition())
		}
	}
	return defs
}

// Execute dispatches args to the named tool. Unknown names return an error.
func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if r != nil {
		if t, ok := r.tools[name]; ok {
			return t.Execute(ctx, args)
		}
	}
	return "", fmt.Errorf("agent: unknown tool %q", name)
}
