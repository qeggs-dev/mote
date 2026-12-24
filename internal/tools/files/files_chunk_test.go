package files

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/approval"
)

func numberedLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if i > 1 {
			b.WriteByte('\n')
		}
		b.WriteString("line")
		b.WriteString(itoa(i))
	}
	if n > 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func splitChunk(t *testing.T, out string) (header, raw string) {
	t.Helper()
	const sep = "\n---\n"
	i := strings.Index(out, sep)
	if i < 0 {
		t.Fatalf("chunk output has no header separator: %q", out)
	}
	return out[:i], out[i+len(sep):]
}

func TestReadWriteSchemaChunkAndAppend(t *testing.T) {
	tk := New(t.TempDir())
	for _, tl := range tk.Tools() {
		def := tl.Definition()
		var schema struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(def.Parameters, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Additional == nil || *schema.Additional {
			t.Fatalf("%s: additionalProperties must be false", def.Name)
		}
		switch def.Name {
		case "read_file":
			for _, p := range []string{"offset", "limit"} {
				if _, ok := schema.Properties[p]; !ok {
					t.Errorf("read_file schema missing %q", p)
				}
			}
			if strings.Join(schema.Required, ",") != "description,path" {
				t.Errorf("read_file required = %v", schema.Required)
			}
		case "write_file":
			if _, ok := schema.Properties["append"]; !ok {
				t.Error("write_file schema missing append")
			}
			if strings.Join(schema.Required, ",") != "description,path,content" {
				t.Errorf("write_file required = %v", schema.Required)
			}
		}
	}
}

func TestReadFileChunkLineRangesAndHeader(t *testing.T) {
	tk, root := newToolkit(t)
	if err := os.WriteFile(filepath.Join(root, "lines.txt"), []byte(numberedLines(10)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Legacy no-argument read is still the raw full file.
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt"}); got != numberedLines(10) {
		t.Fatalf("legacy read changed: %q", got)
	}

	out := mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt", "offset": 3, "limit": 2})
	header, raw := splitChunk(t, out)
	if raw != "line3\nline4\n" {
		t.Fatalf("chunk raw text = %q", raw)
	}
	for _, want := range []string{
		"[read_file chunk]", "path=\"lines.txt\"", "offset=3", "limit=2", "lines=3-4",
		"total_lines=10", "bytes=12", "next_offset=5", "byte_limit_hit=false",
	} {
		if !strings.Contains(header, want) {
			t.Errorf("chunk header missing %q: %q", want, header)
		}
	}

	// The final page ends cleanly with next_offset=none.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt", "offset": 9, "limit": 5})
	header, raw = splitChunk(t, out)
	if raw != "line9\nline10\n" || !strings.Contains(header, "lines=9-10") || !strings.Contains(header, "next_offset=none") {
		t.Fatalf("final page = header %q raw %q", header, raw)
	}
	// A limited page in the middle points at the next offset.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt", "offset": 10, "limit": 1})
	header, raw = splitChunk(t, out)
	if raw != "line10\n" || !strings.Contains(header, "lines=10-10") || !strings.Contains(header, "next_offset=none") {
		t.Fatalf("offset 10 page = header %q raw %q", header, raw)
	}
	// Only limit given: offset defaults to 1.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt", "limit": 2})
	header, raw = splitChunk(t, out)
	if raw != "line1\nline2\n" || !strings.Contains(header, "offset=1") || !strings.Contains(header, "next_offset=3") {
		t.Fatalf("limit-only chunk = header %q raw %q", header, raw)
	}
	// Only offset given: limit defaults to 200.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "lines.txt", "offset": 3})
	header, raw = splitChunk(t, out)
	if raw != numberedLines(10)[len("line1\nline2\n"):] || !strings.Contains(header, "limit=200") || !strings.Contains(header, "next_offset=none") {
		t.Fatalf("offset-only chunk = header %q raw %q", header, raw)
	}

	// Out-of-range offsets and limits are clear errors.
	if _, err := call(t, tk, "read_file", map[string]any{"path": "lines.txt", "offset": 11}); err == nil || !strings.Contains(err.Error(), "beyond the end") || !strings.Contains(err.Error(), "10 lines") {
		t.Fatalf("offset past end err = %v", err)
	}
	for _, args := range []map[string]any{
		{"path": "lines.txt", "offset": 0},
		{"path": "lines.txt", "offset": -1},
		{"path": "lines.txt", "limit": 0},
		{"path": "lines.txt", "limit": 1001},
		{"path": "lines.txt", "offset": "3"},
	} {
		if _, err := call(t, tk, "read_file", args); err == nil {
			t.Errorf("read_file(%v) succeeded, want error", args)
		}
	}
}

func TestReadFileChunkEdgeCasesPreserveBytes(t *testing.T) {
	tk, root := newToolkit(t)
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unterminated.txt"), []byte("a\nb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "crlf.txt"), []byte("x\r\ny\r\nz"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "newline.txt"), []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := mustCall(t, tk, "read_file", map[string]any{"path": "empty.txt", "offset": 1})
	header, raw := splitChunk(t, out)
	if raw != "" || !strings.Contains(header, "lines=0-0") || !strings.Contains(header, "total_lines=0") || !strings.Contains(header, "next_offset=none") {
		t.Fatalf("empty chunk = header %q raw %q", header, raw)
	}
	if _, err := call(t, tk, "read_file", map[string]any{"path": "empty.txt", "offset": 2}); err == nil || !strings.Contains(err.Error(), "beyond the end") {
		t.Fatalf("empty file offset 2 err = %v", err)
	}

	// Last line without trailing newline is returned exactly as-is.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "unterminated.txt", "offset": 2, "limit": 1})
	header, raw = splitChunk(t, out)
	if raw != "b" || !strings.Contains(header, "total_lines=2") || !strings.Contains(header, "bytes=1") {
		t.Fatalf("unterminated line chunk = header %q raw %q", header, raw)
	}
	// CRLF bytes are preserved, never normalized.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "crlf.txt", "offset": 1, "limit": 2})
	_, raw = splitChunk(t, out)
	if raw != "x\r\ny\r\n" {
		t.Fatalf("CRLF chunk = %q, want original bytes", raw)
	}
	if got := mustCall(t, tk, "read_file", map[string]any{"path": "crlf.txt"}); got != "x\r\ny\r\nz" {
		t.Fatalf("legacy CRLF read changed: %q", got)
	}
	// A file containing one empty line has one line.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "newline.txt", "offset": 1, "limit": 1})
	header, raw = splitChunk(t, out)
	if raw != "\n" || !strings.Contains(header, "total_lines=1") || !strings.Contains(header, "lines=1-1") {
		t.Fatalf("single empty-line chunk = header %q raw %q", header, raw)
	}
}

func TestReadFileChunkLargeFileByteLimitAndPaging(t *testing.T) {
	tk, root := newToolkit(t)
	line := strings.Repeat("a", 1399) + "\n" // 1400 bytes
	content := strings.Repeat(line, 1000)
	if err := os.WriteFile(filepath.Join(root, "big.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// Legacy read still rejects >1 MiB and now points at chunking.
	if _, err := call(t, tk, "read_file", map[string]any{"path": "big.txt"}); err == nil || !strings.Contains(err.Error(), "too large") || !strings.Contains(err.Error(), "offset") || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("legacy oversized read err = %v", err)
	}
	// Default chunk mode: offset 1, default 200 lines.
	out := mustCall(t, tk, "read_file", map[string]any{"path": "big.txt", "offset": 1})
	header, raw := splitChunk(t, out)
	if !strings.Contains(header, "limit=200") || !strings.Contains(header, "lines=1-200") || !strings.Contains(header, "next_offset=201") {
		t.Fatalf("default chunk header = %q", header)
	}
	if len(raw) != 200*1400 {
		t.Fatalf("default chunk raw bytes = %d, want %d", len(raw), 200*1400)
	}

	// Max lines with the 1 MiB byte cap stops early and reports the next line.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "big.txt", "offset": 1, "limit": 1000})
	header, raw = splitChunk(t, out)
	for _, want := range []string{
		"offset=1", "limit=1000", "lines=1-748", "total_lines=1000", "bytes=1047200",
		"next_offset=749", "byte_limit_hit=true",
	} {
		if !strings.Contains(header, want) {
			t.Errorf("byte-limited chunk header missing %q: %q", want, header)
		}
	}
	if len(raw) != 748*1400 {
		t.Fatalf("byte-limited raw = %d bytes, want %d", len(raw), 748*1400)
	}
	// Continue from the reported next_offset to the end.
	out = mustCall(t, tk, "read_file", map[string]any{"path": "big.txt", "offset": 749, "limit": 1000})
	header, raw = splitChunk(t, out)
	if !strings.Contains(header, "lines=749-1000") || !strings.Contains(header, "next_offset=none") || !strings.Contains(header, "byte_limit_hit=false") {
		t.Fatalf("second large chunk header = %q", header)
	}
	if len(raw) != 252*1400 {
		t.Fatalf("second large chunk raw = %d bytes, want %d", len(raw), 252*1400)
	}
	// An individual line over the chunk byte cap cannot be returned.
	huge := strings.Repeat("z", MaxReadChunkBytes+50)
	if err := os.WriteFile(filepath.Join(root, "oneline.txt"), []byte(huge), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, tk, "read_file", map[string]any{"path": "oneline.txt", "offset": 1, "limit": 1}); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("oversized single-line chunk err = %v", err)
	}
}

func TestReadFileChunkRawTextWorksWithEditFile(t *testing.T) {
	tk, root := newToolkit(t)
	initial := "alpha\nbeta\ngamma\ndelta\n"
	if err := os.WriteFile(filepath.Join(root, "doc.txt"), []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	out := mustCall(t, tk, "read_file", map[string]any{"path": "doc.txt", "offset": 2, "limit": 2})
	header, raw := splitChunk(t, out)
	if raw != "beta\ngamma\n" || !strings.Contains(header, "lines=2-3") {
		t.Fatalf("chunk = header %q raw %q", header, raw)
	}
	// Use only the raw text after the separator as old_text.
	editOut := mustCall(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": raw, "new_text": "BETA\nGAMMA\n"})
	if !strings.Contains(editOut, "Replaced 1 occurrence(s)") {
		t.Fatalf("edit after chunk read = %q", editOut)
	}
	if got := readRaw(t, filepath.Join(root, "doc.txt")); got != "alpha\nBETA\nGAMMA\ndelta\n" {
		t.Fatalf("file after chunk-based edit = %q", got)
	}
	// Passing the annotated chunk (header included) does not match.
	if _, err := call(t, tk, "edit_file", map[string]any{"path": "doc.txt", "old_text": out, "new_text": "x"}); err == nil {
		t.Fatal("edit_file accepted the chunk header as old_text")
	}
}

func TestWriteFileAppend(t *testing.T) {
	tk, root := newToolkit(t)
	path := filepath.Join(root, "appended.txt")
	out := mustCall(t, tk, "write_file", map[string]any{"path": "appended.txt", "content": "part1-", "append": true})
	if !strings.Contains(out, "Appended 6 bytes") || !strings.Contains(out, "(total 6 bytes)") {
		t.Fatalf("first append result = %q", out)
	}
	if got := readRaw(t, path); got != "part1-" {
		t.Fatalf("after first append = %q", got)
	}
	out = mustCall(t, tk, "write_file", map[string]any{"path": "appended.txt", "content": "part2", "append": true})
	if !strings.Contains(out, "Appended 5 bytes") || !strings.Contains(out, "(total 11 bytes)") {
		t.Fatalf("second append result = %q", out)
	}
	if got := readRaw(t, path); got != "part1-part2" {
		t.Fatalf("after second append = %q", got)
	}
	// append:false / omitted keeps the legacy overwrite behavior.
	mustCall(t, tk, "write_file", map[string]any{"path": "appended.txt", "content": "reset", "append": false})
	if got := readRaw(t, path); got != "reset" {
		t.Fatalf("append:false did not overwrite: %q", got)
	}
	mustCall(t, tk, "write_file", map[string]any{"path": "appended.txt", "content": "new", "append": false})
	if got := readRaw(t, path); got != "new" {
		t.Fatalf("overwrite = %q", got)
	}
	// Appending empty content is a successful no-op; missing parent dirs are created.
	mustCall(t, tk, "write_file", map[string]any{"path": "nested/dir/deep.txt", "content": "one", "append": true})
	mustCall(t, tk, "write_file", map[string]any{"path": "nested/dir/deep.txt", "content": "", "append": true})
	mustCall(t, tk, "write_file", map[string]any{"path": "nested/dir/deep.txt", "content": "two", "append": true})
	if got := readRaw(t, filepath.Join(root, "nested", "dir", "deep.txt")); got != "onetwo" {
		t.Fatalf("nested append = %q", got)
	}
	// Errors: append to a directory, wrong types, missing content.
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustFail(t, tk, "write_file", map[string]any{"path": "adir", "content": "x", "append": true})
	mustFail(t, tk, "write_file", map[string]any{"path": "a.txt", "append": true})
	mustFail(t, tk, "write_file", map[string]any{"path": "a.txt", "content": "x", "append": "yes"})
}

func TestWriteFileAppendPreservesPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits are not meaningful on Windows")
	}
	tk, root := newToolkit(t)
	path := filepath.Join(root, "mode.sh")
	if err := os.WriteFile(path, []byte("head\n"), 0o751); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o751); err != nil {
		t.Fatal(err)
	}
	mustCall(t, tk, "write_file", map[string]any{"path": "mode.sh", "content": "tail\n", "append": true})
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o751 {
		t.Fatalf("append changed perm to %o, want 751", info.Mode().Perm())
	}
	if got := readRaw(t, path); got != "head\ntail\n" {
		t.Fatalf("permission test content = %q", got)
	}
}

func TestWriteFileAppendConcurrentChunksAreNotLost(t *testing.T) {
	tk, root := newToolkit(t)
	const workers = 24
	chunk := "0123456789abcdef"
	raw, err := json.Marshal(map[string]any{"description": "Append one chunk concurrently", "path": "parts.txt", "content": chunk, "append": true})
	if err != nil {
		t.Fatal(err)
	}
	var tl interface {
		Execute(context.Context, json.RawMessage) (string, error)
	}
	for _, candidate := range tk.Tools() {
		if candidate.Definition().Name == "write_file" {
			tl = candidate
		}
	}
	if tl == nil {
		t.Fatal("write_file tool not found")
	}
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := tl.Execute(context.Background(), raw); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent append: %v", err)
	}
	got := readRaw(t, filepath.Join(root, "parts.txt"))
	if len(got) != workers*len(chunk) {
		t.Fatalf("concurrent append size = %d, want %d", len(got), workers*len(chunk))
	}
	if strings.Count(got, chunk) != workers {
		t.Fatalf("concurrent append lost a chunk: %q", got)
	}
}

func TestWriteFileAppendOutsideDeniedThenElevatedApproved(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	if err := os.WriteFile(outside, []byte("old-"), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := New(root)
	args := map[string]any{"description": "Append to the external log", "path": "../outside.txt", "content": "new", "append": true}

	var seen []approval.Request
	_, err := callWithContext(approving(t, &seen), tk, "write_file", args)
	assertSandboxDenied(t, err, "write_file_elevated")
	if len(seen) != 0 {
		t.Fatalf("ordinary append outside asked for approval: %+v", seen)
	}
	if got := readRaw(t, outside); got != "old-" {
		t.Fatalf("denied append changed outside file: %q", got)
	}

	elevatedArgs := map[string]any{"description": "Append to the external log with elevated access", "path": "../outside.txt", "content": "new", "append": true}
	if _, err := callWithContext(context.Background(), tk, "write_file_elevated", elevatedArgs); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("elevated append without approver err = %v, want ErrUnavailable", err)
	}
	if got := readRaw(t, outside); got != "old-" {
		t.Fatalf("unapproved elevated append changed outside file: %q", got)
	}
	if _, err := callWithContext(approving(t, &seen), tk, "write_file_elevated", elevatedArgs); err != nil {
		t.Fatalf("approved elevated append: %v", err)
	}
	if len(seen) != 1 || seen[0].Tool != "write_file_elevated" || seen[0].Action != "elevated_write" || seen[0].Description != "Append to the external log with elevated access" {
		t.Fatalf("elevated append approval request = %+v", seen)
	}
	if got := readRaw(t, outside); got != "old-new" {
		t.Fatalf("approved elevated append = %q", got)
	}
}
