package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
)

type grepTool struct {
	tk       *Toolkit
	elevated bool
}

func (t *grepTool) toolName() string {
	if t.elevated {
		return GrepToolNameElevated
	}
	return GrepToolName
}

type grepArgs struct {
	Description   string `json:"description"`
	Pattern       string `json:"pattern"`
	Path          string `json:"path"`
	Include       string `json:"include"`
	Limit         *int   `json:"limit"`
	CaseSensitive *bool  `json:"case_sensitive"`
}

type grepMatch struct {
	rel     string
	line    int
	col     int
	snippet string
}

func (t *grepTool) Definition() llm.ToolSpec {
	description := "Search file contents inside the workspace with a Go RE2 regular expression and return matches as path:line:col: excerpt (1-based line and byte column, first match per line, sorted by path then line). Optional include is a glob filter relative to path (e.g. *.go or **/*.ts); case_sensitive defaults to true. Skips binary files, files over 2 MiB, lines over 64 KiB, .git/.hg/.svn/node_modules and symlinks. A start path outside the workspace is rejected with a sandbox denied error; use grep_elevated to request approval for an unsandboxed search. In no-sandbox mode any start path is allowed without approval. limit defaults to 100 and is capped at 1000; truncation and skipped files are marked in the result."
	if t.elevated {
		description = "Elevated (unsandboxed) version of grep. In workspace mode each call first asks the user for approval; once approved, it may search any start path on the machine outside the workspace with the same RE2 regular expressions, include filter, limits, skips and output format as grep. A rejected or unavailable approval does not run. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(grepSchemaFor(t.elevated)),
	}
}

func (t *grepTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a grepArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Pattern) == "" {
		return "", errors.New("pattern is required and must not be empty")
	}
	caseSensitive := true
	if a.CaseSensitive != nil {
		caseSensitive = *a.CaseSensitive
	}
	source := a.Pattern
	if !caseSensitive {
		source = "(?i)" + source
	}
	re, err := regexp.Compile(source)
	if err != nil {
		return "", fmt.Errorf("invalid regular expression %q: %v", a.Pattern, err)
	}
	limit := DefaultGrepLimit
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > MaxGrepLimit {
		return "", fmt.Errorf("limit must be between 1 and %d", MaxGrepLimit)
	}
	var includeRe *regexp.Regexp
	if strings.TrimSpace(a.Include) != "" {
		includeRe, err = compileGlob(a.Include)
		if err != nil {
			return "", fmt.Errorf("invalid include glob: %v", err)
		}
	}
	pathArg := a.Path
	if pathArg == "" {
		pathArg = "."
	}
	root, _, err := t.tk.accessRoot()
	if err != nil {
		return "", err
	}
	target, err := t.tk.resolveAccess(ctx, pathArg, t.toolName(), tool.Purpose(args), t.elevated)
	if err != nil {
		return "", err
	}
	files, scanLimited, unreadable, err := t.tk.collectFiles(ctx, root, target)
	if err != nil {
		return "", err
	}
	truncated := scanLimited
	skippedLarge := 0
	skippedBinary := 0
	skippedLongLines := 0
	matches := []grepMatch{}

scan:
	for _, wf := range files {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}
		if includeRe != nil && !includeRe.MatchString(wf.relFromStart) {
			continue
		}
		if wf.size > MaxGrepFileBytes {
			skippedLarge++
			continue
		}
		f, oerr := os.Open(wf.abs)
		if oerr != nil {
			unreadable++
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(f, MaxGrepFileBytes+1))
		_ = f.Close()
		if rerr != nil {
			unreadable++
			continue
		}
		if len(data) > MaxGrepFileBytes {
			skippedLarge++
			continue
		}
		probe := data
		if len(probe) > 8000 {
			probe = probe[:8000]
		}
		if bytes.IndexByte(probe, 0) >= 0 {
			skippedBinary++
			continue
		}
		lineNo := 0
		for pos := 0; pos < len(data); {
			nl := bytes.IndexByte(data[pos:], '\n')
			var line []byte
			if nl < 0 {
				line = data[pos:]
				pos = len(data)
			} else {
				line = data[pos : pos+nl]
				pos += nl + 1
			}
			lineNo++
			if n := len(line); n > 0 && line[n-1] == '\r' {
				line = line[:n-1]
			}
			if len(line) > MaxGrepLineBytes {
				skippedLongLines++
				continue
			}
			loc := re.FindIndex(line)
			if loc == nil {
				continue
			}
			if len(matches) >= limit {
				truncated = true
				break scan
			}
			matches = append(matches, grepMatch{
				rel:     wf.relWorkspace,
				line:    lineNo,
				col:     loc[0] + 1,
				snippet: grepSnippet(line, loc[0]),
			})
		}
	}

	var b strings.Builder
	opts := fmt.Sprintf("case_sensitive=%t", caseSensitive)
	if strings.TrimSpace(a.Include) != "" {
		opts = fmt.Sprintf("include=%q, %s", a.Include, opts)
	}
	if len(matches) == 0 && !truncated {
		fmt.Fprintf(&b, "No matches for pattern %q under %q (%s).\n", a.Pattern, pathArg, opts)
	} else {
		fmt.Fprintf(&b, "grep %q under %q (%s): %d match(es), truncated=%t\n", a.Pattern, pathArg, opts, len(matches), truncated)
		for _, m := range matches {
			fmt.Fprintf(&b, "%s:%d:%d: %s\n", m.rel, m.line, m.col, m.snippet)
		}
	}
	if truncated {
		fmt.Fprintf(&b, "\n[truncated: reached limit %d; more matches may exist — narrow path/include or raise limit (max %d)]\n", limit, MaxGrepLimit)
	}
	if scanLimited {
		fmt.Fprintf(&b, "\n[note: stopped scanning after %d files]\n", t.tk.effectiveMaxScanFiles())
	}
	if skippedLarge > 0 {
		fmt.Fprintf(&b, "\n[note: skipped %d file(s) larger than %d bytes]\n", skippedLarge, MaxGrepFileBytes)
	}
	if skippedBinary > 0 {
		fmt.Fprintf(&b, "\n[note: skipped %d binary file(s)]\n", skippedBinary)
	}
	if skippedLongLines > 0 {
		fmt.Fprintf(&b, "\n[note: skipped %d line(s) longer than %d bytes]\n", skippedLongLines, MaxGrepLineBytes)
	}
	if unreadable > 0 {
		fmt.Fprintf(&b, "\n[note: skipped %d unreadable file(s)/entries]\n", unreadable)
	}
	return b.String(), nil
}

// grepSnippet bounds the displayed excerpt of a matching line while keeping the
// match visible inside a centered window.
func grepSnippet(line []byte, matchStart int) string {
	if len(line) <= MaxGrepSnippetBytes {
		return string(line)
	}
	const before = 120
	start := matchStart - before
	if start < 0 {
		start = 0
	}
	end := start + MaxGrepSnippetBytes
	if end > len(line) {
		end = len(line)
		start = end - MaxGrepSnippetBytes
		if start < 0 {
			start = 0
		}
	}
	s := string(line[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(line) {
		s += "…"
	}
	return s
}

func grepSchemaFor(elevated bool) string {
	pathDescription := "Optional directory (or regular file) to search under, relative to the workspace root. Defaults to '.'. A path outside the workspace is rejected with a sandbox denied error; use grep_elevated to request approval for an unsandboxed search."
	if elevated {
		pathDescription = "Optional directory (or regular file) to search under, relative to the workspace root or as an absolute path outside it. Defaults to '.'. In workspace mode every grep_elevated call asks the user for approval before searching; once approved any start path is allowed."
	}
	return strings.Replace(grepSchemaTemplate, "__PATH_DESCRIPTION__", pathDescription, 1)
}

const grepSchemaTemplate = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this search is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "pattern": {
      "type": "string",
      "description": "Required. Go RE2 regular expression to search for in file contents (no backreferences or lookaround). Case-sensitive unless case_sensitive is false."
    },
    "path": {
      "type": "string",
      "description": "__PATH_DESCRIPTION__"
    },
    "include": {
      "type": "string",
      "description": "Optional glob filter for candidate file paths relative to path (e.g. *.go, **/*.ts, internal/**). Same glob syntax as glob. Matched before any file is opened; can never point outside the search root."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 1000,
      "description": "Optional maximum number of matching lines to return. Defaults to 100; maximum 1000. The result is marked truncated when the limit is reached and more matches may exist."
    },
    "case_sensitive": {
      "type": "boolean",
      "description": "Whether the regular expression is case-sensitive. Defaults to true; false compiles it with (?i)."
    }
  },
  "required": ["description", "pattern"],
  "additionalProperties": false
}`
