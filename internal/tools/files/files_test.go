package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newToolkit(t *testing.T) (*Toolkit, string) {
	t.Helper()
	root := t.TempDir()
	return New(root), root
}

// call invokes one tool by name. args may be a JSON string or any marshallable
// value; nil means an empty argument object. Map arguments without an explicit
// description get a default test purpose, because every file tool now requires
// one; negative description tests pass raw JSON instead.
func call(t *testing.T, tk *Toolkit, name string, args any) (string, error) {
	t.Helper()
	if args == nil {
		args = map[string]any{"description": "test operation"}
	}
	if m, ok := args.(map[string]any); ok {
		if _, exists := m["description"]; !exists {
			copy := make(map[string]any, len(m)+1)
			for k, v := range m {
				copy[k] = v
			}
			copy["description"] = "test operation"
			args = copy
		}
	}
	var raw json.RawMessage
	switch v := args.(type) {
	case nil:
		raw = nil
	case string:
		raw = json.RawMessage(v)
	case json.RawMessage:
		raw = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal args: %v", err)
		}
		raw = b
	}
	for _, tl := range append(tk.Tools(), tk.ElevatedTools()...) {
		if tl.Definition().Name == name {
			return tl.Execute(context.Background(), raw)
		}
	}
	t.Fatalf("unknown tool %q", name)
	return "", nil
}

func mustCall(t *testing.T, tk *Toolkit, name string, args any) string {
	t.Helper()
	out, err := call(t, tk, name, args)
	if err != nil {
		t.Fatalf("%s(%v) failed: %v", name, args, err)
	}
	return out
}

func mustFail(t *testing.T, tk *Toolkit, name string, args any) error {
	t.Helper()
	out, err := call(t, tk, name, args)
	if err == nil {
		t.Fatalf("%s(%v) unexpectedly succeeded: %q", name, args, out)
	}
	return err
}

func readRaw(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestToolDefinitions(t *testing.T) {
	tk := New(t.TempDir())
	tools := tk.Tools()
	if len(tools) != 4 {
		t.Fatalf("Tools() returned %d tools, want 4", len(tools))
	}
	type want struct {
		required []string
		props    []string
	}
	wants := map[string]want{
		"list_dir":   {required: []string{"description"}, props: []string{"description", "path"}},
		"read_file":  {required: []string{"description", "path"}, props: []string{"description", "path"}},
		"write_file": {required: []string{"description", "path", "content"}, props: []string{"description", "path", "content"}},
		"edit_file": {
			required: []string{"description", "path", "old_text", "new_text"},
			props:    []string{"description", "path", "old_text", "new_text", "replace_all"},
		},
	}
	seen := map[string]bool{}
	for _, tl := range tools {
		def := tl.Definition()
		if def.Name == "" {
			t.Fatal("tool definition has an empty name")
		}
		if seen[def.Name] {
			t.Fatalf("duplicate tool name %q", def.Name)
		}
		seen[def.Name] = true
		if def.Description == "" {
			t.Fatalf("%s: empty description", def.Name)
		}
		w, ok := wants[def.Name]
		if !ok {
			t.Fatalf("unexpected tool name %q", def.Name)
		}
		var schema struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatalf("%s: invalid parameters JSON: %v", def.Name, err)
		}
		if schema.Type != "object" {
			t.Fatalf("%s: schema type = %q, want object", def.Name, schema.Type)
		}
		for _, p := range w.props {
			if _, ok := schema.Properties[p]; !ok {
				t.Errorf("%s: schema missing property %q", def.Name, p)
			}
		}
		if len(schema.Required) != len(w.required) {
			t.Errorf("%s: required = %v, want %v", def.Name, schema.Required, w.required)
		} else {
			for _, r := range w.required {
				found := false
				for _, got := range schema.Required {
					if got == r {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: required missing %q", def.Name, r)
				}
			}
		}
	}
	for name := range wants {
		if !seen[name] {
			t.Errorf("missing tool %q", name)
		}
	}
}

func TestReadWriteRoundTrip(t *testing.T) {
	tk, root := newToolkit(t)
	content := "hello\nworld\n"
	out := mustCall(t, tk, "write_file", map[string]any{"path": "hello.txt", "content": content})
	if !strings.Contains(out, "hello.txt") {
		t.Errorf("write result %q does not mention the path", out)
	}
	got := mustCall(t, tk, "read_file", map[string]any{"path": "hello.txt"})
	if got != content {
		t.Fatalf("read_file = %q, want %q", got, content)
	}
	if raw := readRaw(t, filepath.Join(root, "hello.txt")); raw != content {
		t.Fatalf("on-disk content = %q, want %q", raw, content)
	}

	// Overwrite, including shrinking the file.
	mustCall(t, tk, "write_file", map[string]any{"path": "hello.txt", "content": "x"})
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "hello.txt"}); got != "x" {
		t.Fatalf("after overwrite read_file = %q, want x", got)
	}

	// Empty content is allowed and creates an empty file.
	mustCall(t, tk, "write_file", map[string]any{"path": "empty.txt", "content": ""})
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "empty.txt"}); got != "" {
		t.Fatalf("empty file read = %q", got)
	}

	// Missing parent directories are created.
	mustCall(t, tk, "write_file", map[string]any{"path": "a/b/c.txt", "content": "nested"})
	if got := readRaw(t, filepath.Join(root, "a", "b", "c.txt")); got != "nested" {
		t.Fatalf("nested file content = %q", got)
	}
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "a/b/c.txt"}); got != "nested" {
		t.Fatalf("nested read = %q", got)
	}

	// Forward slashes work for nested paths.
	mustCall(t, tk, "write_file", map[string]any{"path": "x/y.txt", "content": "slash"})
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "x/y.txt"}); got != "slash" {
		t.Fatalf("slash read = %q", got)
	}

	// No temporary files are left behind.
	entries, err := os.ReadDir(filepath.Join(root, "a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mote-tmp-") {
			t.Fatalf("leftover temp file %q", e.Name())
		}
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(root, "hello.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Errorf("new file perm = %o, want 644", perm)
		}
	}
}

func TestReadFileErrors(t *testing.T) {
	tk, root := newToolkit(t)

	mustFail(t, tk, "read_file", map[string]any{"path": "missing.txt"})
	mustFail(t, tk, "read_file", map[string]any{"path": ""})
	mustFail(t, tk, "read_file", map[string]any{})
	mustFail(t, tk, "read_file", "{not-json")
	mustFail(t, tk, "read_file", map[string]any{"path": 42})

	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustFail(t, tk, "read_file", map[string]any{"path": "dir"})

	// Exactly 1 MiB is allowed, one byte more is rejected.
	atLimit := strings.Repeat("a", MaxReadSize)
	if err := os.WriteFile(filepath.Join(root, "limit.txt"), []byte(atLimit), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "limit.txt"}); len(got) != MaxReadSize {
		t.Fatalf("at-limit read length = %d, want %d", len(got), MaxReadSize)
	}
	over := strings.Repeat("a", MaxReadSize+1)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(over), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, tk, "read_file", map[string]any{"path": "big.txt"}); err == nil {
		t.Fatal("oversized file was read without error")
	} else if !strings.Contains(strings.ToLower(err.Error()), "large") {
		t.Errorf("oversized error = %v, want it to mention size", err)
	}
}

func TestWriteFileErrors(t *testing.T) {
	tk, root := newToolkit(t)

	mustFail(t, tk, "write_file", map[string]any{"path": "a.txt"})
	mustFail(t, tk, "write_file", map[string]any{"content": "x"})
	mustFail(t, tk, "write_file", map[string]any{"path": "", "content": "x"})
	mustFail(t, tk, "write_file", map[string]any{"path": ".", "content": "x"})
	mustFail(t, tk, "write_file", map[string]any{"path": "sub/..", "content": "x"})
	mustFail(t, tk, "write_file", "{bad")
	mustFail(t, tk, "write_file", map[string]any{"path": "a.txt", "content": 123})

	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustFail(t, tk, "write_file", map[string]any{"path": "dir", "content": "x"})
	// A path whose parent is a regular file fails cleanly.
	mustCall(t, tk, "write_file", map[string]any{"path": "file.txt", "content": "x"})
	mustFail(t, tk, "write_file", map[string]any{"path": "file.txt/child.txt", "content": "x"})

	if _, err := os.Stat(filepath.Join(root, "dir")); err != nil {
		t.Fatalf("directory was unexpectedly removed: %v", err)
	}
}

func TestEditFile(t *testing.T) {
	tk, root := newToolkit(t)
	path := filepath.Join(root, "doc.txt")
	initial := "alpha beta alpha"
	mustCall(t, tk, "write_file", map[string]any{"path": "doc.txt", "content": initial})

	// Multiple occurrences are rejected without modifying the file.
	err := mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "alpha", "new_text": "A"})
	if !strings.Contains(err.Error(), "2") {
		t.Errorf("multiple-occurrence error %q does not mention the count", err)
	}
	if got := readRaw(t, path); got != initial {
		t.Fatalf("file changed after rejected multi-match edit: %q", got)
	}

	// replace_all replaces every occurrence.
	out := mustCall(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "alpha", "new_text": "A", "replace_all": true})
	if !strings.Contains(out, "2") {
		t.Errorf("replace_all result %q does not mention 2 replacements", out)
	}
	if got := readRaw(t, path); got != "A beta A" {
		t.Fatalf("after replace_all = %q", got)
	}

	// A unique occurrence is replaced by default.
	out = mustCall(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "beta", "new_text": "B"})
	if !strings.Contains(out, "1") {
		t.Errorf("unique replace result %q does not mention 1 replacement", out)
	}
	if got := readRaw(t, path); got != "A B A" {
		t.Fatalf("after unique edit = %q", got)
	}

	// Zero occurrences fail and leave the file untouched.
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "missing", "new_text": "x"})
	if got := readRaw(t, path); got != "A B A" {
		t.Fatalf("file changed after zero-match edit: %q", got)
	}

	// Empty old_text is rejected; empty new_text deletes.
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "", "new_text": "x"})
	mustCall(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "A B A", "new_text": ""})
	if got := readRaw(t, path); got != "" {
		t.Fatalf("after deleting content = %q", got)
	}

	// Missing arguments and missing files.
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "x"})
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "new_text": "x"})
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt"})
	mustFail(t, tk, "edit_file", map[string]any{"path": "", "old_text": "a", "new_text": "b"})
	mustFail(t, tk, "edit_file", map[string]any{"path": "missing.txt", "old_text": "a", "new_text": "b"})
	mustFail(t, tk, "edit_file", map[string]any{"path": ".", "old_text": "a", "new_text": "b"})
	mustFail(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": "x", "new_text": "y", "replace_all": "yes"})
	mustFail(t, tk, "edit_file", "not json")
}

func TestFilePermissionsPreserved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	tk, root := newToolkit(t)
	path := filepath.Join(root, "script.sh")
	if err := os.WriteFile(path, []byte("echo old\n"), 0o751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o751); err != nil {
		t.Fatal(err)
	}

	mustCall(t, tk, "write_file", map[string]any{"path": "script.sh", "content": "echo new\n"})
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if perm := info.Mode().Perm(); perm != 0o751 {
		t.Errorf("write_file changed perm to %o, want 751", perm)
	}

	mustCall(t, tk, "edit_file", map[string]any{"path": "script.sh", "old_text": "new", "new_text": "newer"})
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if perm := info.Mode().Perm(); perm != 0o751 {
		t.Errorf("edit_file changed perm to %o, want 751", perm)
	}
	if got := readRaw(t, path); got != "echo newer\n" {
		t.Fatalf("content after edit = %q", got)
	}
}

func TestListDir(t *testing.T) {
	tk, root := newToolkit(t)
	if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "nested.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := mustCall(t, tk, "list_dir", map[string]any{})
	lines := strings.Split(out, "\n")
	want := []string{
		"a.txt (5 bytes)",
		"b.txt (2 bytes)",
		"emptydir/",
		"sub/",
	}
	if len(lines) != len(want) {
		t.Fatalf("list_dir returned %q, want lines %q", out, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, lines[i], want[i])
		}
	}

	if got := mustCall(t, tk, "list_dir", map[string]any{"path": "."}); got != out {
		t.Errorf("list_dir(.) = %q, want %q", got, out)
	}
	if got := mustCall(t, tk, "list_dir", map[string]any{"path": "sub"}); got != "deep/\nnested.txt (3 bytes)" {
		t.Errorf("list_dir(sub) = %q", got)
	}
	if got := mustCall(t, tk, "list_dir", map[string]any{"path": "emptydir"}); got != "(empty directory)" {
		t.Errorf("list_dir(emptydir) = %q", got)
	}
	mustFail(t, tk, "list_dir", map[string]any{"path": "nope"})
	mustFail(t, tk, "list_dir", map[string]any{"path": "a.txt"})
	mustFail(t, tk, "list_dir", map[string]any{"path": "" + string([]byte{0})})
}

func TestPathConfinement(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)

	bad := []struct {
		name string
		args map[string]any
	}{
		{"read_file", map[string]any{"path": "../outside.txt"}},
		{"read_file", map[string]any{"path": "sub/../../outside.txt"}},
		{"read_file", map[string]any{"path": outside}},
		{"read_file", map[string]any{"path": filepath.ToSlash(outside)}},
		{"read_file", map[string]any{"path": "..\\outside.txt"}},
		{"write_file", map[string]any{"path": "../outside.txt", "content": "pwn"}},
		{"write_file", map[string]any{"path": "../new-outside.txt", "content": "pwn"}},
		{"write_file", map[string]any{"path": outside, "content": "pwn"}},
		{"edit_file", map[string]any{"path": "../outside.txt", "old_text": "secret", "new_text": "pwn"}},
		{"edit_file", map[string]any{"path": outside, "old_text": "secret", "new_text": "pwn"}},
	}
	for _, b := range bad {
		if _, err := call(t, tk, b.name, b.args); err == nil {
			t.Errorf("%s(%v) unexpectedly succeeded", b.name, b.args)
		}
	}
	if got := readRaw(t, outside); got != "secret" {
		t.Fatalf("outside file was modified: %q", got)
	}
	if _, err := os.Stat(filepath.Join(parent, "new-outside.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("escaping write created a file outside the root: %v", err)
	}
	// The root itself still works through a normal relative path.
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "inside.txt"}); got != "ok" {
		t.Fatalf("inside read = %q", got)
	}
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "sub/../inside.txt"}); got != "ok" {
		t.Fatalf("dot-dot inside root read = %q", got)
	}
	// Absolute paths and .. forms that resolve back inside the workspace are pre-authorized.
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "../root/inside.txt"}); got != "ok" {
		t.Fatalf("dot-dot inside root read = %q", got)
	}
	if got := mustCall(t, tk, "write_file", map[string]any{"path": filepath.Join(root, "abs.txt"), "content": "abs"}); !strings.Contains(got, "Wrote 3 bytes") {
		t.Fatalf("absolute inside write = %q", got)
	}
	if got := readRaw(t, filepath.Join(root, "abs.txt")); got != "abs" {
		t.Fatalf("absolute inside write content = %q", got)
	}
}

func TestSymlinkConfinement(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(parent, "outside-dir")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("inner"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)

	if err := os.Symlink(outsideFile, filepath.Join(root, "escape.txt")); err != nil {
		t.Skipf("symlinks unavailable on this platform: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(parent, "missing-outside.txt"), filepath.Join(root, "dangle.txt")); err != nil {
		t.Skipf("dangling symlinks unavailable: %v", err)
	}

	if _, err := call(t, tk, "read_file", map[string]any{"path": "escape.txt"}); err == nil {
		t.Error("read_file followed an escaping symlink")
	}
	if _, err := call(t, tk, "write_file", map[string]any{"path": "escape.txt", "content": "pwn"}); err == nil {
		t.Error("write_file followed an escaping symlink")
	}
	if _, err := call(t, tk, "edit_file", map[string]any{"path": "escape.txt", "old_text": "secret", "new_text": "pwn"}); err == nil {
		t.Error("edit_file followed an escaping symlink")
	}
	if got := readRaw(t, outsideFile); got != "secret" {
		t.Fatalf("outside file was modified through symlink: %q", got)
	}

	if _, err := call(t, tk, "list_dir", map[string]any{"path": "linkdir"}); err == nil {
		t.Error("list_dir followed an escaping directory symlink")
	}
	if _, err := call(t, tk, "read_file", map[string]any{"path": "linkdir/secret.txt"}); err == nil {
		t.Error("read_file traversed an escaping directory symlink")
	}
	if _, err := call(t, tk, "write_file", map[string]any{"path": "linkdir/new.txt", "content": "pwn"}); err == nil {
		t.Error("write_file traversed an escaping directory symlink")
	}
	if _, err := call(t, tk, "edit_file", map[string]any{"path": "linkdir/secret.txt", "old_text": "secret", "new_text": "pwn"}); err == nil {
		t.Error("edit_file traversed an escaping directory symlink")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("write through escaping symlink created %v", err)
	}

	if _, err := call(t, tk, "write_file", map[string]any{"path": "dangle.txt", "content": "pwn"}); err == nil {
		t.Error("write_file followed a dangling symlink")
	}
	if _, err := os.Stat(filepath.Join(parent, "missing-outside.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dangling symlink write created an outside file: %v", err)
	}

	// Symlinks that stay inside the root are allowed.
	if err := os.Symlink("inside.txt", filepath.Join(root, "alias.txt")); err != nil {
		t.Skipf("relative symlinks unavailable: %v", err)
	}
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "alias.txt"}); got != "inner" {
		t.Fatalf("read through internal symlink = %q", got)
	}
	mustCall(t, tk, "write_file", map[string]any{"path": "alias.txt", "content": "updated"})
	if got := readRaw(t, filepath.Join(root, "inside.txt")); got != "updated" {
		t.Fatalf("write through internal symlink did not update target: %q", got)
	}

	// A self-referential symlink is reported as an error, not followed forever.
	if err := os.Symlink("loop.txt", filepath.Join(root, "loop.txt")); err == nil {
		if _, err := call(t, tk, "read_file", map[string]any{"path": "loop.txt"}); err == nil {
			t.Error("read_file followed a symlink loop")
		}
	}
}

func TestInvalidRoot(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "regular.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tk := range []*Toolkit{
		New(""),
		New("   "),
		New(filepath.Join(base, "does-not-exist")),
		New(file),
	} {
		if _, err := call(t, tk, "list_dir", map[string]any{}); err == nil {
			t.Errorf("New(%q) tool call unexpectedly succeeded", tk.root)
		}
		if _, err := call(t, tk, "write_file", map[string]any{"path": "a.txt", "content": "x"}); err == nil {
			t.Errorf("New(%q) write unexpectedly succeeded", tk.root)
		}
	}
}

func TestContextCancellation(t *testing.T) {
	tk, _ := newToolkit(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tl := range tk.Tools() {
		_, err := tl.Execute(ctx, json.RawMessage(`{"description":"cancel check"}`))
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: err = %v, want context.Canceled", tl.Definition().Name, err)
		}
	}
}
