// Package search provides workspace-scoped filename and content search tools
// and their explicit elevated (unsandboxed, approval-gated) counterparts.
//
// Ordinary tools reject a start path outside the workspace with a sandbox
// denied error. The *_elevated tools ask the user for approval and then search
// without the workspace boundary. Traversal never follows symlinks and skips
// common dependency / VCS directories (.git, .hg, .svn, node_modules).
package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

const (
	// GlobToolName is the model-visible filename search tool name.
	GlobToolName = "glob"
	// GrepToolName is the model-visible content search tool name.
	GrepToolName = "grep"
	// GlobToolNameElevated is the explicit unsandboxed filename search tool.
	GlobToolNameElevated = "glob_elevated"
	// GrepToolNameElevated is the explicit unsandboxed content search tool.
	GrepToolNameElevated = "grep_elevated"

	// DefaultGlobLimit is used when glob.limit is omitted.
	DefaultGlobLimit = 200
	// MaxGlobLimit is the largest accepted glob.limit.
	MaxGlobLimit = 2000
	// DefaultGrepLimit is used when grep.limit is omitted.
	DefaultGrepLimit = 100
	// MaxGrepLimit is the largest accepted grep.limit.
	MaxGrepLimit = 1000
	// MaxGrepFileBytes skips files larger than this during grep.
	MaxGrepFileBytes = 2 << 20
	// MaxGrepLineBytes skips lines longer than this during grep.
	MaxGrepLineBytes = 64 * 1024
	// MaxGrepSnippetBytes bounds the displayed excerpt of a matching line.
	MaxGrepSnippetBytes = 400
	// MaxScanFiles bounds how many regular files one search visit reads.
	MaxScanFiles = 200000
)

// init registers the in-OS-sandbox helper entrypoint for the ordinary search
// tools. See the matching files package init: a helper re-exec applies the OS
// boundary before running the requested tool; normal processes are unaffected.
func init() {
	workspace.RegisterOSHelperHandler("search", executeOSHelperSearchTool)
	workspace.HelperMainIfRequested("search")
}

func executeOSHelperSearchTool(ctx context.Context, root, name string, args json.RawMessage) (string, error) {
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeWorkspace, Root: root}))
	for _, tl := range tk.Tools() {
		if tl.Definition().Name == name {
			return tl.Execute(ctx, args)
		}
	}
	return "", fmt.Errorf("unknown search tool %q in OS sandbox helper", name)
}

// skipDirs are directory names never descended into during search, unless the
// directory is the explicitly supplied start path itself.
var skipDirs = map[string]bool{
	".git":         true,
	".hg":          true,
	".svn":         true,
	"node_modules": true,
}

// Toolkit exposes the glob and grep tools confined to one workspace root.
type Toolkit struct {
	root         string
	err          error
	access       workspace.Accessor
	maxScanFiles int // test hook; <= 0 means MaxScanFiles
}

// New returns a search Toolkit rooted at root.
func New(root string) *Toolkit {
	t := &Toolkit{root: root}
	if strings.TrimSpace(root) == "" {
		t.err = errors.New("search: workspace root is required")
	}
	return t
}

// NewWithAccess returns a search Toolkit whose root and boundary enforcement
// follow a dynamic access policy. In no-sandbox mode any start path is allowed
// without approval; in pending mode the Host resolves consent before the tool
// runs.
func NewWithAccess(access workspace.Accessor) *Toolkit {
	t := &Toolkit{access: access}
	if access == nil {
		t.err = errors.New("search: workspace access is required")
	}
	return t
}

// Tools returns the two search tools, in order: glob then grep.
func (t *Toolkit) Tools() []tool.Tool {
	return []tool.Tool{
		describedTool{inner: &globTool{tk: t}},
		describedTool{inner: &grepTool{tk: t}},
	}
}

// ElevatedTools returns the two elevated (unsandboxed) search tools. In
// workspace mode each call first asks the user for approval; once approved it
// searches any start path with the same implementation as the ordinary tool.
// In no-sandbox mode they run directly without approval.
func (t *Toolkit) ElevatedTools() []tool.Tool {
	return []tool.Tool{
		describedTool{inner: &globTool{tk: t, elevated: true}},
		describedTool{inner: &grepTool{tk: t, elevated: true}},
	}
}

// describedTool enforces the required description parameter before delegating.
type describedTool struct{ inner tool.Tool }

func (d describedTool) Definition() llm.ToolSpec { return d.inner.Definition() }

func (d describedTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	return d.inner.Execute(ctx, args)
}

func (t *Toolkit) effectiveMaxScanFiles() int {
	if t != nil && t.maxScanFiles > 0 {
		return t.maxScanFiles
	}
	return MaxScanFiles
}

func (t *Toolkit) currentAccess() (workspace.Access, error) {
	if t == nil {
		return workspace.Access{}, errors.New("search: toolkit is nil")
	}
	if t.err != nil {
		return workspace.Access{}, t.err
	}
	if t.access != nil {
		return t.access.Current(), nil
	}
	return workspace.Access{Mode: workspace.ModeWorkspace, Root: t.root}, nil
}

func searchCanonicalRoot(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("invalid workspace root %q: %w", raw, err)
	}
	if runtime.GOOS == "windows" && workspace.InOSHelper() {
		// Host already canonicalized root; avoid EvalSymlinks ancestor FindFirstFile.
		resolved := filepath.Clean(abs)
		info, err := os.Stat(resolved)
		if err != nil {
			return "", fmt.Errorf("workspace root %q is not accessible: Stat(%q): %w", raw, resolved, err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("workspace root %q is not a directory", raw)
		}
		return resolved, nil
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("workspace root %q is not accessible: EvalSymlinks(%q): %w", raw, abs, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("workspace root %q is not accessible: Stat(%q): %w", raw, resolved, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace root %q is not a directory", raw)
	}
	return resolved, nil
}

func (t *Toolkit) resolveRoot() (string, error) {
	access, err := t.currentAccess()
	if err != nil {
		return "", err
	}
	return searchCanonicalRoot(access.Root)
}

// accessRoot returns the base directory search results are reported relative
// to and whether the workspace boundary applies. No-sandbox mode uses the
// working directory as the base without enforcing a boundary.
func (t *Toolkit) accessRoot() (root string, enforced bool, err error) {
	access, err := t.currentAccess()
	if err != nil {
		return "", false, err
	}
	switch access.Mode {
	case workspace.ModeWorkspace:
		root, err := searchCanonicalRoot(access.Root)
		if err != nil {
			return "", false, err
		}
		return root, true, nil
	case workspace.ModeNone:
		base := strings.TrimSpace(access.Root)
		if base == "" {
			return "", false, errors.New("search: workspace root is required")
		}
		abs, err := filepath.Abs(base)
		if err != nil {
			return "", false, fmt.Errorf("invalid working directory %q: %w", base, err)
		}
		return filepath.Clean(abs), false, nil
	case workspace.ModePending:
		return "", false, errors.New("workspace sandbox consent is pending: the Host must resolve the workspace sandbox before this tool can run")
	default:
		return "", false, fmt.Errorf("unknown workspace sandbox mode %q", access.Mode)
	}
}

// resolveAccess resolves a model-supplied start path relative to the workspace
// root. An ordinary tool rejects an outside target with a sandbox denied error
// (no approval is requested). An elevated tool asks for approval in workspace
// mode and is re-resolved after approval to avoid a swapped symlink redirecting
// the search. In no-sandbox mode the path is unrestricted and neither form asks
// for approval.
func (t *Toolkit) resolveAccess(ctx context.Context, input, toolName, description string, elevated bool) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	root, enforced, err := t.accessRoot()
	if err != nil {
		return "", err
	}
	target, err := workspace.Resolve(root, input)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path %q: %w", input, err)
	}
	if !enforced {
		return target, nil
	}
	if elevated {
		req := approval.Request{
			Tool: toolName, Description: description, Action: "elevated_search",
			Target: target, Reason: "Elevation requested: this search will run WITHOUT the workspace sandbox (unsandboxed) and may access paths outside the workspace.", Workspace: root,
		}
		if err := approval.Ask(ctx, req); err != nil {
			return "", err
		}
		again, err := workspace.Resolve(root, input)
		if err != nil {
			return "", fmt.Errorf("cannot resolve path %q: %w", input, err)
		}
		if !workspace.Same(again, target) {
			return "", fmt.Errorf("path %q changed while awaiting approval", input)
		}
		return target, nil
	}
	if workspace.Within(root, target) {
		return target, nil
	}
	elevatedTool := GlobToolNameElevated
	if toolName == GrepToolName {
		elevatedTool = GrepToolNameElevated
	}
	return "", fmt.Errorf("sandbox denied: search path %q resolves to %q, outside workspace %q; ordinary search tools cannot access it. Use %s to request user approval to run this search unsandboxed.", input, target, root, elevatedTool)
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

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// compileGlob translates a glob pattern into an anchored regular expression.
// It supports *, ?, [...] and ** (crossing directory separators). A pattern
// without '/' matches the basename at any depth. Matching is case-sensitive.
func compileGlob(pattern string) (*regexp.Regexp, error) {
	p := strings.ReplaceAll(strings.TrimSpace(pattern), "\\", "/")
	if p == "" {
		return nil, errors.New("pattern is required and must not be empty")
	}
	if strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':') {
		return nil, fmt.Errorf("glob pattern %q must be relative (no leading / or drive)", pattern)
	}
	p = strings.TrimPrefix(p, "./")
	if p == "" {
		return nil, fmt.Errorf("invalid glob pattern %q", pattern)
	}
	var b strings.Builder
	b.WriteString("^")
	if !strings.Contains(p, "/") {
		b.WriteString("(?:.*/)?")
	}
	for i := 0; i < len(p); {
		switch p[i] {
		case '*':
			j := i
			for j < len(p) && p[j] == '*' {
				j++
			}
			if j-i >= 2 {
				if j < len(p) && p[j] == '/' {
					b.WriteString("(?:.*/)?")
					j++
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
			i = j
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			j := i + 1
			if j < len(p) && (p[j] == '!' || p[j] == '^') {
				j++
			}
			if j < len(p) && p[j] == ']' {
				j++
			}
			for j < len(p) && p[j] != ']' {
				j++
			}
			if j >= len(p) {
				return nil, fmt.Errorf("invalid glob pattern %q: unterminated character class", pattern)
			}
			cls := p[i : j+1]
			if len(cls) > 1 && cls[1] == '!' {
				cls = "[^" + cls[2:]
			}
			b.WriteString(cls)
			i = j + 1
		default:
			b.WriteString(regexp.QuoteMeta(string(p[i])))
			i++
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, fmt.Errorf("invalid glob pattern %q: %v", pattern, err)
	}
	return re, nil
}

type walkFile struct {
	abs          string
	relFromStart string
	relWorkspace string
	size         int64
}

var errScanLimit = errors.New("search scan limit reached")

// collectFiles returns regular files below start (never following symlinks),
// sorted by workspace-relative path. The second result reports that the scan
// stopped at the file budget; the third counts unreadable entries skipped.
func (t *Toolkit) collectFiles(ctx context.Context, root, start string) ([]walkFile, bool, int, error) {
	info, err := os.Stat(start)
	if err != nil {
		return nil, false, 0, fmt.Errorf("cannot access search path: %w", err)
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, false, 0, errors.New("search path is not a regular file or directory")
		}
		rel, err := filepath.Rel(root, start)
		if err != nil {
			return nil, false, 0, err
		}
		return []walkFile{{abs: start, relFromStart: filepath.Base(start), relWorkspace: filepath.ToSlash(rel), size: info.Size()}}, false, 0, nil
	}
	limit := t.effectiveMaxScanFiles()
	scanLimited := false
	unreadable := 0
	seen := 0
	files := []walkFile{}
	walkErr := filepath.WalkDir(start, func(path string, d fs.DirEntry, werr error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if werr != nil {
			unreadable++
			return nil
		}
		if path == start {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		seen++
		if seen > limit {
			scanLimited = true
			return errScanLimit
		}
		relStart, rerr := filepath.Rel(start, path)
		if rerr != nil {
			unreadable++
			return nil
		}
		relWS, rerr := filepath.Rel(root, path)
		if rerr != nil {
			unreadable++
			return nil
		}
		var size int64
		if fi, ierr := d.Info(); ierr == nil {
			size = fi.Size()
		} else {
			unreadable++
			return nil
		}
		files = append(files, walkFile{abs: path, relFromStart: filepath.ToSlash(relStart), relWorkspace: filepath.ToSlash(relWS), size: size})
		return nil
	})
	if errors.Is(walkErr, errScanLimit) {
		walkErr = nil
	}
	if walkErr != nil {
		return nil, scanLimited, unreadable, walkErr
	}
	sort.Slice(files, func(i, j int) bool { return files[i].relWorkspace < files[j].relWorkspace })
	return files, scanLimited, unreadable, nil
}
