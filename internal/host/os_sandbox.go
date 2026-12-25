package host

import (
	"context"
	"encoding/json"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// osSandboxTool routes ordinary file/search tools through a real OS-enforced
// helper process while the Host is in workspace mode. In no-sandbox mode or
// elevated mode (the wrapper is not applied to *_elevated tools) it delegates
// to the original tool. If the OS boundary cannot be established the call
// returns SandboxUnavailableError: it never silently falls back to pure path
// checks.
type osSandboxTool struct {
	inner tool.Tool
	owner string // "files" or "search"
	name  string
	api   *api
}

func (t *osSandboxTool) Definition() llm.ToolSpec { return t.inner.Definition() }

func (t *osSandboxTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	mode, root := t.api.sandboxStatus()
	if workspace.Mode(mode) == workspace.ModeWorkspace {
		boundary, err := workspace.GetOSBoundary(root)
		if err != nil {
			return "", workspace.SandboxUnavailableError(t.name, err)
		}
		return boundary.ExecuteTool(ctx, t.owner, t.name, args)
	}
	return t.inner.Execute(ctx, args)
}

func (a *api) wrapOSBoundaryTools(owner string, tools []tool.Tool) []tool.Tool {
	wrapped := make([]tool.Tool, 0, len(tools))
	for _, tl := range tools {
		wrapped = append(wrapped, &osSandboxTool{inner: tl, owner: owner, name: tl.Definition().Name, api: a})
	}
	return wrapped
}
