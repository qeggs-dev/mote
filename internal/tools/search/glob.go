package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
)

type globTool struct{ tk *Toolkit }

type globArgs struct {
	Description string `json:"description"`
	Pattern     string `json:"pattern"`
	Path        string `json:"path"`
	Limit       *int   `json:"limit"`
}

func (t *globTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        GlobToolName,
		Description: "Find files by filename pattern inside the workspace. Returns workspace-relative paths sorted lexicographically. Supports *, ?, [...] and ** for any number of directories; a pattern without '/' matches the basename at any depth. Traversal skips .git, .hg, .svn and node_modules (unless that directory is the explicit path) and never follows symlinks. Paths outside the workspace require approval; in no-sandbox mode any start path is allowed without approval. Use limit (default 200, max 2000) and check the truncated marker when more matches exist.",
		Parameters:  json.RawMessage(globSchema),
	}
}

func (t *globTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a globArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Pattern) == "" {
		return "", errors.New("pattern is required and must not be empty")
	}
	re, err := compileGlob(a.Pattern)
	if err != nil {
		return "", err
	}
	limit := DefaultGlobLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > MaxGlobLimit {
		return "", fmt.Errorf("limit must be between 1 and %d", MaxGlobLimit)
	}
	pathArg := a.Path
	if pathArg == "" {
		pathArg = "."
	}
	root, _, err := t.tk.accessRoot()
	if err != nil {
		return "", err
	}
	target, err := t.tk.resolveAccess(ctx, pathArg, GlobToolName, tool.Purpose(args))
	if err != nil {
		return "", err
	}
	files, scanLimited, unreadable, err := t.tk.collectFiles(ctx, root, target)
	if err != nil {
		return "", err
	}
	all := make([]string, 0)
	for _, f := range files {
		if re.MatchString(f.relFromStart) {
			all = append(all, f.relWorkspace)
		}
	}
	sort.Strings(all)
	total := len(all)
	if len(all) > limit {
		all = all[:limit]
	}
	truncated := total > limit || scanLimited

	var b strings.Builder
	if total == 0 && !scanLimited && unreadable == 0 {
		fmt.Fprintf(&b, "No files match pattern %q under %q.", a.Pattern, pathArg)
		return b.String(), nil
	}
	if truncated {
		fmt.Fprintf(&b, "%d match(es) shown for pattern %q under %q (truncated=true).\n", len(all), a.Pattern, pathArg)
	} else {
		fmt.Fprintf(&b, "%d match(es) for pattern %q under %q.\n", total, a.Pattern, pathArg)
	}
	for _, m := range all {
		b.WriteString(m)
		b.WriteByte('\n')
	}
	if total > limit {
		fmt.Fprintf(&b, "\n[truncated: showing first %d of %d match(es); raise limit (max %d) or narrow path/pattern]\n", limit, total, MaxGlobLimit)
	}
	if scanLimited {
		fmt.Fprintf(&b, "\n[truncated: stopped scanning after %d files]\n", t.tk.effectiveMaxScanFiles())
	}
	if unreadable > 0 {
		fmt.Fprintf(&b, "\n[note: skipped %d unreadable entries]\n", unreadable)
	}
	return b.String(), nil
}

const globSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this search is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "pattern": {
      "type": "string",
      "description": "Required. Glob pattern relative to path. Supports * (within one path segment), ? (one character), [abc] character classes, and ** (any number of directories). A pattern without a slash matches the basename at any depth. Matching is case-sensitive; use forward slashes."
    },
    "path": {
      "type": "string",
      "description": "Optional directory (or regular file) to start searching from, relative to the workspace root. Defaults to \".\". A path outside the workspace requires user approval."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 2000,
      "description": "Optional maximum number of matching paths to return. Defaults to 200; maximum 2000. The result marks truncation when more matches exist."
    }
  },
  "required": ["description", "pattern"],
  "additionalProperties": false
}`
