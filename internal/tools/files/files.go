// Package files provides workspace-scoped file tools for the mote agent and
// their explicit elevated (unsandboxed, approval-gated) counterparts.
//
// Ordinary tools interpret every path relative to the toolkit root; after
// following symlinks on any existing prefix, a target that resolves outside
// the workspace is rejected with a sandbox denied error. The *_elevated tools
// share the same implementation but ask the user for approval and then run
// without the workspace boundary. In no-sandbox mode both forms run directly.
package files

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// MaxReadSize is the largest file read_file returns without offset/limit.
const MaxReadSize = 1 << 20

const (
	// DefaultReadChunkLines is the number of lines returned when chunk mode is
	// requested without limit.
	DefaultReadChunkLines = 200
	// MaxReadChunkLines is the largest accepted read_file limit.
	MaxReadChunkLines = 1000
	// MaxReadChunkBytes bounds the raw bytes of one chunk-mode result.
	MaxReadChunkBytes = 1 << 20
)

const (
	toolListDir   = "list_dir"
	toolReadFile  = "read_file"
	toolWriteFile = "write_file"
	toolEditFile  = "edit_file"
)

// Elevated tool names: the explicit approval-gated, unsandboxed route for
// operations outside the workspace.
const (
	toolListDirElevated   = "list_dir_elevated"
	toolReadFileElevated  = "read_file_elevated"
	toolWriteFileElevated = "write_file_elevated"
	toolEditFileElevated  = "edit_file_elevated"
)

// init registers the in-OS-sandbox helper entrypoint for the ordinary file
// tools. When the Host re-execs this binary under the OS boundary (Windows
// WRITE_RESTRICTED token, Linux Landlock), HelperMainIfRequested verifies the
// self-boundary, executes the requested ordinary file tool and exits. In a
// normal process this is a no-op.
func init() {
	workspace.RegisterOSHelperHandler("files", executeOSHelperFileTool)
	workspace.HelperMainIfRequested("files")
}

func executeOSHelperFileTool(ctx context.Context, root, name string, args json.RawMessage) (string, error) {
	tk := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeWorkspace, Root: root}))
	for _, tl := range tk.Tools() {
		if tl.Definition().Name == name {
			return tl.Execute(ctx, args)
		}
	}
	return "", fmt.Errorf("unknown file tool %q in OS sandbox helper", name)
}

// Toolkit exposes file tools confined to one workspace root.
type Toolkit struct {
	root   string
	err    error
	access workspace.Accessor

	// writeMu serializes in-process overwrite/append/edit mutations so a
	// read-modify-write chunk append cannot lose another call's content.
	writeMu sync.Mutex
}

// New returns a Toolkit rooted at root. root is expected to be an absolute
// workspace directory; an empty root yields a toolkit whose tools return a
// clear error when executed.
func New(root string) *Toolkit {
	t := &Toolkit{root: root}
	if strings.TrimSpace(root) == "" {
		t.err = errors.New("files: workspace root is required")
	}
	return t
}

// NewWithAccess returns a Toolkit whose root and boundary enforcement follow a
// dynamic access policy. The Host uses it so the pending -> workspace/none
// sandbox decision is observed by the very call that triggered it. In
// no-sandbox mode paths are unrestricted and no approval is requested.
func NewWithAccess(access workspace.Accessor) *Toolkit {
	t := &Toolkit{access: access}
	if access == nil {
		t.err = errors.New("files: workspace access is required")
	}
	return t
}

// Tools returns the four file tools: list_dir, read_file, write_file and
// edit_file.
func (t *Toolkit) Tools() []tool.Tool {
	return []tool.Tool{
		describedTool{inner: &listDirTool{tk: t}},
		describedTool{inner: &readFileTool{tk: t}},
		describedTool{inner: &writeFileTool{tk: t}},
		describedTool{inner: &editFileTool{tk: t}},
	}
}

// ElevatedTools returns the four elevated (unsandboxed) file tools. Each call
// in workspace mode asks the user for approval before touching a path; after
// approval the shared implementation runs without the workspace boundary. In
// no-sandbox mode they run directly without approval.
func (t *Toolkit) ElevatedTools() []tool.Tool {
	return []tool.Tool{
		describedTool{inner: &listDirTool{tk: t, elevated: true}},
		describedTool{inner: &readFileTool{tk: t, elevated: true}},
		describedTool{inner: &writeFileTool{tk: t, elevated: true}},
		describedTool{inner: &editFileTool{tk: t, elevated: true}},
	}
}

// describedTool enforces the required description parameter before delegating
// to a file tool. The schema advertises it and every tool call must carry a
// non-empty single-line purpose (max 500 characters).
type describedTool struct{ inner tool.Tool }

func (d describedTool) Definition() llm.ToolSpec { return d.inner.Definition() }

func (d describedTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if _, err := tool.RequireDescription(args); err != nil {
		return "", err
	}
	return d.inner.Execute(ctx, args)
}

// currentAccess returns the access policy for this call.
func (t *Toolkit) currentAccess() (workspace.Access, error) {
	if t == nil {
		return workspace.Access{}, errors.New("files: toolkit is nil")
	}
	if t.err != nil {
		return workspace.Access{}, t.err
	}
	if t.access != nil {
		return t.access.Current(), nil
	}
	return workspace.Access{Mode: workspace.ModeWorkspace, Root: t.root}, nil
}

// canonicalRoot validates and canonicalizes a workspace-mode root directory.
func canonicalRoot(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("invalid workspace root %q: %w", raw, err)
	}
	if runtime.GOOS == "windows" && workspace.InOSHelper() {
		// The Host passed a root that is already canonical. Under the Windows
		// WRITE_RESTRICTED token, EvalSymlinks would call FindFirstFile on every
		// ancestor (including D:\ and temp roots) to normalize case, which
		// needs list-directory permission those ancestors do not grant.
		// Trusting the already-canonical root here avoids that ancestor listing;
		// symlink safety for all targets is still enforced by workspace.Resolve's
		// helper-scoped resolver.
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

// resolveRoot makes the configured root absolute, follows symlinks on it and
// verifies it is a directory.
func (t *Toolkit) resolveRoot() (string, error) {
	access, err := t.currentAccess()
	if err != nil {
		return "", err
	}
	return canonicalRoot(access.Root)
}

// accessRoot returns the base directory relative paths resolve against and
// whether the workspace boundary is enforced. In no-sandbox mode the base is
// just the working directory and the boundary is not enforced.
func (t *Toolkit) accessRoot() (root string, enforced bool, err error) {
	access, err := t.currentAccess()
	if err != nil {
		return "", false, err
	}
	switch access.Mode {
	case workspace.ModeWorkspace:
		root, err := canonicalRoot(access.Root)
		if err != nil {
			return "", false, err
		}
		return root, true, nil
	case workspace.ModeNone:
		base := strings.TrimSpace(access.Root)
		if base == "" {
			return "", false, errors.New("files: workspace root is required")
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

// isWorkspaceRoot reports whether target is the canonical sandbox root. In
// no-sandbox mode there is no protected root path.
func (t *Toolkit) isWorkspaceRoot(target string) bool {
	access, err := t.currentAccess()
	if err != nil || access.Mode != workspace.ModeWorkspace {
		return false
	}
	root, err := canonicalRoot(access.Root)
	if err != nil {
		return false
	}
	return workspace.Same(target, root)
}

// resolveAccess resolves a model-supplied path relative to the workspace root
// (absolute paths are accepted too) and applies the workspace boundary when a
// sandbox is active. Symlinks on the longest existing prefix are followed
// before containment is evaluated.
//
// Ordinary tools: a target inside the root runs immediately; a target outside
// the root is rejected with a sandbox denied error that points at the matching
// *_elevated tool. No approval is requested on this path.
//
// Elevated tools: in workspace mode approval.Ask is called for every call
// (inside or outside); after approval the target is re-resolved and compared
// so a swapped symlink cannot redirect execution. A rejected, cancelled or
// unavailable approval is an error and nothing runs.
//
// In no-sandbox mode the path is unrestricted and no approval is requested for
// either form.
func (t *Toolkit) resolveAccess(ctx context.Context, input, toolName, action, description string, elevated bool) (string, error) {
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
			Tool: toolName, Description: description, Action: "elevated_" + action,
			Target: target, Reason: "Elevation requested: this operation will run WITHOUT the workspace sandbox (unsandboxed) and may access paths outside the workspace.", Workspace: root,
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
	elevatedTool := ""
	switch toolName {
	case toolListDir:
		elevatedTool = toolListDirElevated
	case toolReadFile:
		elevatedTool = toolReadFileElevated
	case toolWriteFile:
		elevatedTool = toolWriteFileElevated
	case toolEditFile:
		elevatedTool = toolEditFileElevated
	}
	return "", fmt.Errorf("sandbox denied: path %q resolves to %q, outside workspace %q; ordinary file tools cannot access it. Use %s to request user approval to run this operation unsandboxed.", input, target, root, elevatedTool)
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

// ---- list_dir ----

type listDirTool struct {
	tk       *Toolkit
	elevated bool
}

func (t *listDirTool) toolName() string {
	if t.elevated {
		return toolListDirElevated
	}
	return toolListDir
}

type listDirArgs struct {
	Path string `json:"path"`
}

func (t *listDirTool) Definition() llm.ToolSpec {
	description := "List the entries of a directory inside the workspace. Entries are sorted by name; directory names end with '/'. Paths are relative to the workspace root. A path outside the workspace is rejected with a sandbox denied error; use list_dir_elevated to request approval for an unsandboxed listing. In no-sandbox mode any directory on the machine may be listed without approval."
	if t.elevated {
		description = "Elevated (unsandboxed) version of list_dir. In workspace mode each call first asks the user for approval; once approved, it may list any directory on the machine outside the workspace with the same arguments and output format as list_dir. A rejected or unavailable approval does not run. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(listDirSchema),
	}
}

func (t *listDirTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a listDirArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	path := a.Path
	if path == "" {
		path = "."
	}
	target, err := t.tk.resolveAccess(ctx, path, t.toolName(), "list", tool.Purpose(args), t.elevated)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("cannot access %q: %w", path, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", path)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", fmt.Errorf("cannot list %q: %w", path, err)
	}
	if len(entries) == 0 {
		return "(empty directory)", nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			lines = append(lines, entry.Name()+"/")
			continue
		}
		line := entry.Name()
		if fi, err := entry.Info(); err == nil {
			line = fmt.Sprintf("%s (%d bytes)", entry.Name(), fi.Size())
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

// ---- read_file ----

type readFileTool struct {
	tk       *Toolkit
	elevated bool
}

func (t *readFileTool) toolName() string {
	if t.elevated {
		return toolReadFileElevated
	}
	return toolReadFile
}

type readFileArgs struct {
	Path   string `json:"path"`
	Offset *int   `json:"offset"`
	Limit  *int   `json:"limit"`
}

func (t *readFileTool) Definition() llm.ToolSpec {
	description := "Read a text file inside the workspace. Without offset/limit the raw file contents are returned verbatim (no line numbers) and files over 1 MiB are rejected. With offset (1-based line number) and/or limit (1..1000 lines; default 200 in chunk mode) the result is one header line beginning [read_file chunk] followed by a --- separator line and then the raw text of those lines including original line endings. The header reports the line range, total_lines, bytes, next_offset (or none) and byte_limit_hit. For edit_file old_text use only the raw text after the --- line, never the header. An offset beyond the end is an error; offset 1 of an empty file returns an empty chunk. A path outside the workspace is rejected with a sandbox denied error; use read_file_elevated to request approval for an unsandboxed read. In no-sandbox mode any file on the machine may be read without approval."
	if t.elevated {
		description = "Elevated (unsandboxed) version of read_file. In workspace mode each call first asks the user for approval; once approved, it may read any file on the machine outside the workspace with the same arguments, chunking, limits and output format as read_file. A rejected or unavailable approval does not run. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(readFileSchema),
	}
}

func (t *readFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a readFileArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", errors.New("path is required")
	}
	target, err := t.tk.resolveAccess(ctx, a.Path, t.toolName(), "read", tool.Purpose(args), t.elevated)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", a.Path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a file", a.Path)
	}
	if a.Offset != nil || a.Limit != nil {
		offset := 1
		if a.Offset != nil {
			offset = *a.Offset
		}
		if offset < 1 {
			return "", errors.New("offset must be >= 1 (1-based line number)")
		}
		limit := DefaultReadChunkLines
		if a.Limit != nil {
			limit = *a.Limit
		}
		if limit < 1 || limit > MaxReadChunkLines {
			return "", fmt.Errorf("limit must be between 1 and %d lines", MaxReadChunkLines)
		}
		return readFileChunk(target, a.Path, offset, limit)
	}
	if info.Size() > MaxReadSize {
		return "", fmt.Errorf("file %q is too large (%d bytes); the limit is %d bytes without chunking; pass offset and limit (1-based line numbers) to read it in chunks", a.Path, info.Size(), MaxReadSize)
	}
	f, err := os.Open(target)
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", a.Path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxReadSize+1))
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", a.Path, err)
	}
	if len(data) > MaxReadSize {
		return "", fmt.Errorf("file %q is too large (%d bytes); the limit is %d bytes without chunking; pass offset and limit (1-based line numbers) to read it in chunks", a.Path, len(data), MaxReadSize)
	}
	return string(data), nil
}

// readFileChunk streams the file once, keeping at most limit lines and at most
// MaxReadChunkBytes of raw text. Lines are returned byte-for-byte (including
// their original newline bytes) so edit_file old_text can match the chunk.
func readFileChunk(target, displayPath string, offset, limit int) (string, error) {
	f, err := os.Open(target)
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", displayPath, err)
	}
	defer f.Close()
	reader := bufio.NewReaderSize(f, 64*1024)
	lineNo := 0
	totalLines := 0
	chunk := &strings.Builder{}
	chunkBytes := 0
	chunkLines := 0
	firstLine, lastLine := 0, 0
	nextOffset := 0
	byteLimitHit := false
	for {
		line, n, tooLong, rerr := readLineLimited(reader, MaxReadChunkBytes+1)
		if n > 0 {
			lineNo++
			totalLines = lineNo
			if lineNo >= offset && nextOffset == 0 && !byteLimitHit {
				switch {
				case chunkLines >= limit:
					nextOffset = lineNo
				case tooLong || chunkBytes+len(line) > MaxReadChunkBytes:
					if chunkLines == 0 {
						return "", fmt.Errorf("line %d of %q is %d bytes, exceeding the %d-byte read chunk byte limit; read_file cannot return this line in a chunk", lineNo, displayPath, n, MaxReadChunkBytes)
					}
					byteLimitHit = true
					nextOffset = lineNo
				default:
					chunk.Write(line)
					chunkBytes += len(line)
					chunkLines++
					if firstLine == 0 {
						firstLine = lineNo
					}
					lastLine = lineNo
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", fmt.Errorf("cannot read %q: %w", displayPath, rerr)
		}
	}
	if totalLines == 0 {
		if offset != 1 {
			return "", fmt.Errorf("offset %d is beyond the end of %q (0 lines)", offset, displayPath)
		}
	} else if offset > totalLines {
		return "", fmt.Errorf("offset %d is beyond the end of %q (%d lines)", offset, displayPath, totalLines)
	}
	nextText := "none"
	if nextOffset > 0 {
		nextText = strconv.Itoa(nextOffset)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[read_file chunk] path=%q offset=%d limit=%d lines=%d-%d total_lines=%d bytes=%d next_offset=%s byte_limit_hit=%t\n---\n",
		displayPath, offset, limit, firstLine, lastLine, totalLines, chunkBytes, nextText, byteLimitHit)
	b.WriteString(chunk.String())
	return b.String(), nil
}

// readLineLimited reads one line from r. It retains at most keepLimit bytes in
// buf (nil when the line is longer) while draining and counting the whole line,
// so a single huge line cannot exhaust memory. err is io.EOF with the final
// line's data, like bufio.Reader.ReadBytes.
func readLineLimited(r *bufio.Reader, keepLimit int) (buf []byte, n int, tooLong bool, err error) {
	for {
		frag, rerr := r.ReadSlice('\n')
		n += len(frag)
		if !tooLong {
			if len(buf)+len(frag) > keepLimit {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if rerr == nil {
			return buf, n, tooLong, nil
		}
		if rerr == bufio.ErrBufferFull {
			continue
		}
		return buf, n, tooLong, rerr
	}
}

// ---- write_file ----

type writeFileTool struct {
	tk       *Toolkit
	elevated bool
}

func (t *writeFileTool) toolName() string {
	if t.elevated {
		return toolWriteFileElevated
	}
	return toolWriteFile
}

type writeFileArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
	Append  bool    `json:"append"`
}

func (t *writeFileTool) Definition() llm.ToolSpec {
	description := "Create, overwrite, or append to a file inside the workspace. By default (append false) the file is overwritten with content. With append true the content is appended atomically to the existing file (or a new file is created), preserving its permission bits; use repeated append calls for large content. Missing parent directories are created, writes are atomic (same-directory temp file + rename), and concurrent in-process writes are serialized so appended chunks are not lost. The path is relative to the workspace root and must not be the root itself. A path outside the workspace is rejected with a sandbox denied error; use write_file_elevated to request approval for an unsandboxed write. In no-sandbox mode any path on the machine may be written without approval."
	if t.elevated {
		description = "Elevated (unsandboxed) version of write_file. In workspace mode each call first asks the user for approval; once approved, it may create, overwrite or append to any file on the machine outside the workspace with the same arguments, atomic-write and permission semantics as write_file. A rejected or unavailable approval does not run. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(writeFileSchema),
	}
}

func (t *writeFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a writeFileArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", errors.New("path is required")
	}
	if a.Content == nil {
		return "", errors.New("content is required")
	}
	target, err := t.tk.resolveAccess(ctx, a.Path, t.toolName(), "write", tool.Purpose(args), t.elevated)
	if err != nil {
		return "", err
	}
	if t.tk.isWorkspaceRoot(target) {
		return "", fmt.Errorf("path %q refers to the workspace root; a file path is required", a.Path)
	}
	t.tk.writeMu.Lock()
	defer t.tk.writeMu.Unlock()
	if a.Append {
		perm := fs.FileMode(0o644)
		var existing int64
		info, err := os.Stat(target)
		if err == nil {
			if info.IsDir() {
				return "", fmt.Errorf("%q is a directory", a.Path)
			}
			perm = info.Mode().Perm()
			existing = info.Size()
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("cannot access %q: %w", a.Path, err)
		}
		data := []byte(*a.Content)
		if err := appendFileAtomic(target, data, perm); err != nil {
			return "", fmt.Errorf("cannot append to %q: %w", a.Path, err)
		}
		return fmt.Sprintf("Appended %d bytes to %q (total %d bytes).", len(data), a.Path, existing+int64(len(data))), nil
	}
	perm := fs.FileMode(0o644)
	info, err := os.Stat(target)
	if err == nil {
		if info.IsDir() {
			return "", fmt.Errorf("%q is a directory", a.Path)
		}
		perm = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("cannot access %q: %w", a.Path, err)
	}
	data := []byte(*a.Content)
	if err := writeFileAtomic(target, data, perm); err != nil {
		return "", fmt.Errorf("cannot write %q: %w", a.Path, err)
	}
	return fmt.Sprintf("Wrote %d bytes to %q.", len(data), a.Path), nil
}

// ---- edit_file ----

type editFileTool struct {
	tk       *Toolkit
	elevated bool
}

func (t *editFileTool) toolName() string {
	if t.elevated {
		return toolEditFileElevated
	}
	return toolEditFile
}

type editFileArgs struct {
	Path       string  `json:"path"`
	OldText    *string `json:"old_text"`
	NewText    *string `json:"new_text"`
	ReplaceAll bool    `json:"replace_all"`
}

func (t *editFileTool) Definition() llm.ToolSpec {
	description := "Replace exact literal text in a file inside the workspace. By default old_text must occur exactly once; set replace_all to true to replace every occurrence. The path is relative to the workspace root. A path outside the workspace is rejected with a sandbox denied error; use edit_file_elevated to request approval for an unsandboxed edit. In no-sandbox mode any file on the machine may be edited without approval."
	if t.elevated {
		description = "Elevated (unsandboxed) version of edit_file. In workspace mode each call first asks the user for approval; once approved, it may edit any file on the machine outside the workspace with the same arguments, matching and atomic-write semantics as edit_file. A rejected or unavailable approval does not run. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(editFileSchema),
	}
}

func (t *editFileTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	var a editFileArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	if a.Path == "" {
		return "", errors.New("path is required")
	}
	if a.OldText == nil {
		return "", errors.New("old_text is required")
	}
	if a.NewText == nil {
		return "", errors.New("new_text is required")
	}
	if *a.OldText == "" {
		return "", errors.New("old_text must not be empty")
	}
	target, err := t.tk.resolveAccess(ctx, a.Path, t.toolName(), "edit", tool.Purpose(args), t.elevated)
	if err != nil {
		return "", err
	}
	t.tk.writeMu.Lock()
	defer t.tk.writeMu.Unlock()
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("cannot access %q: %w", a.Path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a file", a.Path)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", fmt.Errorf("cannot read %q: %w", a.Path, err)
	}
	content := string(data)
	count := strings.Count(content, *a.OldText)
	if count == 0 {
		return "", fmt.Errorf("old_text was not found in %q", a.Path)
	}
	if count > 1 && !a.ReplaceAll {
		return "", fmt.Errorf("old_text occurs %d times in %q; provide more context or set replace_all to true", count, a.Path)
	}
	var updated string
	if a.ReplaceAll {
		updated = strings.ReplaceAll(content, *a.OldText, *a.NewText)
	} else {
		updated = strings.Replace(content, *a.OldText, *a.NewText, 1)
	}
	if err := writeFileAtomic(target, []byte(updated), info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("cannot write %q: %w", a.Path, err)
	}
	return fmt.Sprintf("Replaced %d occurrence(s) in %q.", count, a.Path), nil
}

// writeFileAtomic writes data to a temporary file in the destination directory
// and renames it over path, preserving the permission bits in perm.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mote-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// appendFileAtomic copies the existing file into a same-directory temporary
// file, appends addition and renames it over path, preserving perm. The caller
// must hold Toolkit.writeMu so concurrent in-process appends cannot lose data.
func appendFileAtomic(path string, addition []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mote-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if src, oerr := os.Open(path); oerr == nil {
		_, cerr := io.Copy(tmp, src)
		_ = src.Close()
		if cerr != nil {
			cleanup()
			return cerr
		}
	} else if !errors.Is(oerr, fs.ErrNotExist) {
		cleanup()
		return oerr
	}
	if _, err := tmp.Write(addition); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

const listDirSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this tool call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "path": {
      "type": "string",
      "description": "Directory path relative to the workspace root. Defaults to \".\"."
    }
  },
  "required": ["description"],
  "additionalProperties": false
}`

const readFileSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this tool call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "path": {
      "type": "string",
      "description": "Relative path of the file to read, using forward slashes."
    },
    "offset": {
      "type": "integer",
      "minimum": 1,
      "description": "Optional 1-based line number to start a chunk read from. Providing offset and/or limit switches to chunk mode; the result has a [read_file chunk] header, a --- line, then raw text. The default is 1."
    },
    "limit": {
      "type": "integer",
      "minimum": 1,
      "maximum": 1000,
      "description": "Optional maximum number of lines in chunk mode (1..1000). Defaults to 200. A chunk also stops early at 1 MiB of raw bytes and reports byte_limit_hit plus next_offset."
    }
  },
  "required": ["description", "path"],
  "additionalProperties": false
}`

const writeFileSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this tool call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "path": {
      "type": "string",
      "description": "Relative path of the file to create or overwrite, using forward slashes."
    },
    "content": {
      "type": "string",
      "description": "Text to write or append. May be empty."
    },
    "append": {
      "type": "boolean",
      "description": "When true, atomically append content to the existing file (creating it if missing) instead of overwriting. Defaults to false. Use repeated append calls to build large files in chunks."
    }
  },
  "required": ["description", "path", "content"],
  "additionalProperties": false
}`

const editFileSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this tool call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "path": {
      "type": "string",
      "description": "Relative path of the file to edit, using forward slashes."
    },
    "old_text": {
      "type": "string",
      "description": "Exact literal text to replace. Must occur in the file; non-empty."
    },
    "new_text": {
      "type": "string",
      "description": "Replacement text. May be empty to delete old_text."
    },
    "replace_all": {
      "type": "boolean",
      "description": "Replace every occurrence when true. When false or omitted, old_text must occur exactly once. Defaults to false."
    }
  },
  "required": ["description", "path", "old_text", "new_text"],
  "additionalProperties": false
}`
