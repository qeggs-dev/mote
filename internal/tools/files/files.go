// Package files provides workspace-scoped file tools for the mote agent.
//
// Every path accepted by a tool is interpreted relative to the toolkit root,
// and the resolved path (after following symlinks on any existing prefix) must
// stay inside that root.
package files

import (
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
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
)

// MaxReadSize is the largest file read_file will return.
const MaxReadSize = 1 << 20

const (
	toolListDir   = "list_dir"
	toolReadFile  = "read_file"
	toolWriteFile = "write_file"
	toolEditFile  = "edit_file"
)

// Toolkit exposes file tools confined to one workspace root.
type Toolkit struct {
	root string
	err  error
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

// resolveRoot makes the configured root absolute, follows symlinks on it and
// verifies it is a directory.
func (t *Toolkit) resolveRoot() (string, error) {
	if t == nil {
		return "", errors.New("files: toolkit is nil")
	}
	if t.err != nil {
		return "", t.err
	}
	abs, err := filepath.Abs(t.root)
	if err != nil {
		return "", fmt.Errorf("invalid workspace root %q: %w", t.root, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("workspace root %q is not accessible: %w", t.root, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("workspace root %q is not accessible: %w", t.root, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace root %q is not a directory", t.root)
	}
	return resolved, nil
}

// within reports whether p is root itself or lies beneath root.
func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolvePath validates a model-supplied relative path and resolves it inside
// the workspace root. Existing components are checked one by one with Lstat,
// so a symlink pointing outside the root is rejected even when its target does
// not exist. When allowMissing is true, a path whose remaining components do
// not exist yet is returned as a lexical child of the deepest verified parent.
func (t *Toolkit) resolvePath(input string, allowMissing bool) (string, error) {
	root, err := t.resolveRoot()
	if err != nil {
		return "", err
	}
	if input == "" {
		return "", errors.New("path is required")
	}
	if strings.IndexByte(input, 0) >= 0 {
		return "", errors.New("path contains a NUL byte")
	}
	if filepath.IsAbs(input) || filepath.VolumeName(input) != "" ||
		strings.HasPrefix(input, "/") || strings.HasPrefix(input, "\\") {
		return "", fmt.Errorf("path %q must be relative to the workspace root", input)
	}
	if runtime.GOOS == "windows" && strings.ContainsAny(input, ":") {
		return "", fmt.Errorf("path %q must be relative to the workspace root", input)
	}
	rel := filepath.Clean(filepath.FromSlash(input))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the workspace root", input)
	}
	if rel == "." {
		return root, nil
	}

	parts := strings.Split(rel, string(filepath.Separator))
	cur := root
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				if !allowMissing {
					return "", fmt.Errorf("path %q does not exist", filepath.ToSlash(rel))
				}
				for _, rest := range parts[i:] {
					cur = filepath.Join(cur, rest)
				}
				if !within(root, cur) {
					return "", fmt.Errorf("path %q escapes the workspace root", input)
				}
				return cur, nil
			}
			return "", fmt.Errorf("cannot access path %q: %w", filepath.ToSlash(rel), err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(next)
			if err != nil {
				return "", fmt.Errorf("cannot resolve symlink %q: %w", filepath.ToSlash(rel), err)
			}
			if !within(root, target) {
				return "", fmt.Errorf("path %q follows a symlink outside the workspace root", input)
			}
			if i < len(parts)-1 {
				tfi, err := os.Stat(target)
				if err != nil {
					return "", fmt.Errorf("cannot access path %q: %w", filepath.ToSlash(rel), err)
				}
				if !tfi.IsDir() {
					return "", fmt.Errorf("path %q is not a directory", filepath.ToSlash(rel))
				}
			}
			cur = target
			continue
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("path %q is not a directory", filepath.ToSlash(rel))
		}
		cur = next
	}
	if !within(root, cur) {
		return "", fmt.Errorf("path %q escapes the workspace root", input)
	}
	return cur, nil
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

type listDirTool struct{ tk *Toolkit }

type listDirArgs struct {
	Path string `json:"path"`
}

func (t *listDirTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        toolListDir,
		Description: "List the entries of a directory inside the workspace. Entries are sorted by name; directory names end with '/'. Paths are relative to the workspace root.",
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
	target, err := t.tk.resolvePath(path, false)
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

type readFileTool struct{ tk *Toolkit }

type readFileArgs struct {
	Path string `json:"path"`
}

func (t *readFileTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        toolReadFile,
		Description: "Read a UTF-8 text file inside the workspace and return its contents verbatim, without line numbers. The path is relative to the workspace root. Files larger than 1 MiB are rejected.",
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
	target, err := t.tk.resolvePath(a.Path, false)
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
	if info.Size() > MaxReadSize {
		return "", fmt.Errorf("file %q is too large (%d bytes); the limit is %d bytes", a.Path, info.Size(), MaxReadSize)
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
		return "", fmt.Errorf("file %q is too large; the limit is %d bytes", a.Path, MaxReadSize)
	}
	return string(data), nil
}

// ---- write_file ----

type writeFileTool struct{ tk *Toolkit }

type writeFileArgs struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func (t *writeFileTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        toolWriteFile,
		Description: "Create or overwrite a file inside the workspace with the given content. Missing parent directories are created. The path is relative to the workspace root and must not be the root itself.",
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
	root, err := t.tk.resolveRoot()
	if err != nil {
		return "", err
	}
	target, err := t.tk.resolvePath(a.Path, true)
	if err != nil {
		return "", err
	}
	if target == root {
		return "", fmt.Errorf("path %q refers to the workspace root; a file path is required", a.Path)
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

type editFileTool struct{ tk *Toolkit }

type editFileArgs struct {
	Path       string  `json:"path"`
	OldText    *string `json:"old_text"`
	NewText    *string `json:"new_text"`
	ReplaceAll bool    `json:"replace_all"`
}

func (t *editFileTool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        toolEditFile,
		Description: "Replace exact literal text in a file inside the workspace. By default old_text must occur exactly once; set replace_all to true to replace every occurrence. The path is relative to the workspace root.",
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
	target, err := t.tk.resolvePath(a.Path, false)
	if err != nil {
		return "", err
	}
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
      "description": "Complete new text content of the file. May be empty."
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
