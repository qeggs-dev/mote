package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/workspace"
)

func newLogStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "mote.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func logIDFromOutput(t *testing.T, out string) int64 {
	t.Helper()
	const prefix = "shell_log_id: "
	i := strings.Index(out, prefix)
	if i < 0 {
		t.Fatalf("result has no shell_log_id line:\n%s", out)
	}
	rest := out[i+len(prefix):]
	if j := strings.IndexByte(rest, '\n'); j >= 0 {
		rest = rest[:j]
	}
	id, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("shell_log_id %q: %v", rest, err)
	}
	return id
}

func latestShellLog(t *testing.T, st *store.Store) store.ShellLog {
	t.Helper()
	list, err := st.ListShellLogs(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("ListShellLogs = %+v, want one row", list)
	}
	entry, err := st.GetShellLog(context.Background(), list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

// bigOutputCommand prints roughly 6 KiB across many lines on every platform.
func bigOutputCommand() string {
	if runtime.GOOS == "windows" {
		return "1..200 | ForEach-Object { '012345678901234567890123456789' }"
	}
	return "i=0; while [ $i -lt 200 ]; do echo 012345678901234567890123456789; i=$((i+1)); done"
}

func TestReadShellLogSchemaAndValidation(t *testing.T) {
	spec := NewLogTool(nil).Definition()
	if spec.Name != "read_shell_log" {
		t.Fatalf("name = %q", spec.Name)
	}
	var schema struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
		Additional *bool                     `json:"additionalProperties"`
	}
	if err := json.Unmarshal(spec.Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	req := map[string]bool{}
	for _, r := range schema.Required {
		req[r] = true
	}
	if !req["description"] || !req["id"] {
		t.Fatalf("required = %v, want description and id", schema.Required)
	}
	if schema.Additional == nil || *schema.Additional {
		t.Fatal("additionalProperties must be false")
	}
	for _, key := range []string{"description", "id", "stream", "offset", "limit"} {
		prop, ok := schema.Properties[key]
		if !ok {
			t.Fatalf("schema missing property %q", key)
		}
		if desc, _ := prop["description"].(string); strings.TrimSpace(desc) == "" {
			t.Errorf("property %q has an empty description", key)
		}
	}

	st := newLogStore(t)
	tl := NewLogTool(st)
	ctx := context.Background()
	bad := []string{
		`{"id":1}`,
		`{"description":"","id":1}`,
		`{"description":"read a log"}`,
		`{"description":"read a log","id":0}`,
		`{"description":"read a log","id":-2}`,
		`{"description":"read a log","id":"1"}`,
		`{"description":"read a log","id":1,"stream":"all"}`,
		`{"description":"read a log","id":1,"offset":-1}`,
		`{"description":"read a log","id":1,"limit":0}`,
		`{"description":"read a log","id":1,"limit":65537}`,
		`not json`,
	}
	for _, args := range bad {
		if _, err := tl.Execute(ctx, json.RawMessage(args)); err == nil {
			t.Errorf("Execute(%s) succeeded, want error", args)
		}
	}
	if _, err := tl.Execute(ctx, json.RawMessage(`{"description":"read missing","id":999}`)); err == nil || !strings.Contains(err.Error(), "shell log 999 not found") {
		t.Fatalf("missing id err = %v, want clear not-found error", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := tl.Execute(cancelled, json.RawMessage(`{"description":"cancelled","id":1}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled err = %v, want context.Canceled", err)
	}
}

func TestShellExecutionPersistsStdoutAndStderrSeparately(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'out-line'; [Console]::Error.WriteLine('err-line')"
	} else {
		cmd = "printf 'out-line\n'; printf 'err-line\n' >&2"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Print to both streams", "command": cmd})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "timed_out: false") {
		t.Fatalf("shell result = %q", out)
	}
	if !strings.Contains(out, "shell_log_view: use read_shell_log(") {
		t.Fatalf("shell result lacks viewing hint: %q", out)
	}
	id := logIDFromOutput(t, out)
	entry, err := st.GetShellLog(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Command != cmd || entry.ExitCode != 0 || entry.TimedOut || entry.Truncated {
		t.Fatalf("stored shell log metadata = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "out-line") || strings.Contains(string(entry.Stdout), "err-line") {
		t.Fatalf("stored stdout = %q, want only out-line", entry.Stdout)
	}
	if !strings.Contains(string(entry.Stderr), "err-line") || strings.Contains(string(entry.Stderr), "out-line") {
		t.Fatalf("stored stderr = %q, want only err-line", entry.Stderr)
	}
	wantRoot, err := workspace.Canonical(root)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Cwd != wantRoot {
		t.Fatalf("stored cwd = %q, want %q", entry.Cwd, wantRoot)
	}
	if entry.DurationMs < 0 || entry.CreatedAt == "" {
		t.Fatalf("stored timing = %+v", entry)
	}
	if _, err := time.Parse(time.RFC3339Nano, entry.CreatedAt); err != nil {
		t.Fatalf("stored created_at %q: %v", entry.CreatedAt, err)
	}

	// The persisted log can be read back through read_shell_log immediately.
	lt := NewLogTool(st)
	rawArgs, _ := json.Marshal(map[string]any{"description": "Inspect the just-run log", "id": id, "stream": "stdout"})
	got, err := lt.Execute(context.Background(), rawArgs)
	if err != nil {
		t.Fatalf("read_shell_log: %v", err)
	}
	body := got[strings.Index(got, "\n\n")+2:]
	if !strings.Contains(body, "out-line") || strings.Contains(body, "err-line") || !strings.Contains(got, "has_more: false") {
		t.Fatalf("read_shell_log stdout = %q", got)
	}
}

func TestShellLogPersistsNonZeroExit(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'out-before-fail'; [Console]::Error.WriteLine('bad-news'); exit 7"
	} else {
		cmd = "printf 'out-before-fail\n'; printf 'bad-news\n' >&2; exit 7"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Exit nonzero after writing both streams", "command": cmd})
	if err != nil {
		t.Fatalf("non-zero exit returned Go error: %v", err)
	}
	if !strings.Contains(out, "exit_code: 7") || !strings.Contains(out, "shell_log_id: ") {
		t.Fatalf("non-zero result = %q", out)
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if entry.ExitCode != 7 || entry.TimedOut || entry.Truncated {
		t.Fatalf("stored non-zero log = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "out-before-fail") || !strings.Contains(string(entry.Stderr), "bad-news") {
		t.Fatalf("stored streams = %q / %q", entry.Stdout, entry.Stderr)
	}
}

func TestShellLogPersistsTimeoutPartialOutput(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'before-timeout'; Start-Sleep -Seconds 10"
	} else {
		cmd = "printf 'before-timeout\n'; sleep 5"
	}
	// Give the PowerShell wrapper enough startup time to emit the first line
	// even under a loaded parallel test run; Start-Sleep still keeps the
	// command alive until the timeout fires.
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Time out after partial output", "command": cmd, "timeout_seconds": 4})
	if err != nil {
		t.Fatalf("timeout returned error: %v", err)
	}
	if !strings.Contains(out, "timed_out: true") || !strings.Contains(out, "exit_code: -1") || !strings.Contains(out, "shell_log_id: ") {
		t.Fatalf("timeout result = %q", out)
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if !entry.TimedOut || entry.ExitCode != -1 {
		t.Fatalf("stored timeout metadata = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "before-timeout") {
		t.Fatalf("timeout log lost partial stdout: %q", entry.Stdout)
	}
}

func TestShellLogPersistsOnContextCancellation(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'before-cancel'; Set-Content -LiteralPath 'ready.flag' -Value 'ready'; Start-Sleep -Seconds 10"
	} else {
		cmd = "printf 'before-cancel\n'; touch ready.flag; sleep 5"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(root, "ready.flag")); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()
	out, err := callShell(t, tl, ctx, map[string]any{"description": "Cancel after printing partial output", "command": cmd})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Execute = %q, %v; want context.Canceled", out, err)
	}
	entry := latestShellLog(t, st)
	if entry.Command != cmd || entry.Cwd == "" {
		t.Fatalf("cancelled log metadata = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "before-cancel") {
		t.Fatalf("cancelled log lost partial stdout: %q", entry.Stdout)
	}
}

func TestShellPreviewTruncatedButFullCapturePersisted(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	tl.previewBytes = 100
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Produce a long captured output", "command": bigOutputCommand(), "timeout_seconds": 30})
	if err != nil {
		t.Fatalf("long-output command: %v", err)
	}
	if !strings.Contains(out, "preview truncated") || !strings.Contains(out, "read_shell_log(") {
		t.Fatalf("result lacks preview truncation hint: %q", out)
	}
	if len(out) > 4000 {
		t.Fatalf("preview result is not bounded: %d bytes", len(out))
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Truncated || entry.TimedOut || entry.ExitCode != 0 {
		t.Fatalf("preview-only truncation must not mark the capture truncated: %+v", entry)
	}
	if len(entry.Stdout) <= 1000 || !strings.Contains(string(entry.Stdout), "012345678901234567890123456789") {
		t.Fatalf("full capture was not stored: %d bytes", len(entry.Stdout))
	}
	// The full stored stream is reachable via read_shell_log offset paging.
	lt := NewLogTool(st)
	offset := len(entry.Stdout) - 40
	args, _ := json.Marshal(map[string]any{"description": "Read the tail of the stored log", "id": entry.ID, "stream": "stdout", "offset": offset, "limit": 40})
	got, err := lt.Execute(context.Background(), args)
	if err != nil {
		t.Fatalf("read_shell_log tail: %v", err)
	}
	if !strings.Contains(got, "has_more: false") || !strings.Contains(got, "next_stdout_offset: none") {
		t.Fatalf("tail read metadata = %q", got)
	}
	lines := strings.Split(got, "\n")
	tailLine := lines[len(lines)-2]
	if strings.TrimRight(tailLine, "\r") != "012345678901234567890123456789" {
		t.Fatalf("tail line = %q, want the last generated line", tailLine)
	}
}

func TestShellCaptureLimitTruncationIsRecorded(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithLogStore(root, st)
	tl.maxOutputBytes = 512
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Exceed the capture limit", "command": bigOutputCommand(), "timeout_seconds": 30})
	if err != nil {
		t.Fatalf("capture-limit command: %v", err)
	}
	if !strings.Contains(out, "capture limit") || !strings.Contains(out, "truncated") || !strings.Contains(out, "exit_code: -1") {
		t.Fatalf("capture-limit result = %q", out)
	}
	entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
	if err != nil {
		t.Fatal(err)
	}
	if !entry.Truncated || entry.TimedOut || len(entry.Stdout) != 512 {
		t.Fatalf("capture-limit log = truncated %v, timedOut %v, stdout %d bytes", entry.Truncated, entry.TimedOut, len(entry.Stdout))
	}
	lt := NewLogTool(st)
	args, _ := json.Marshal(map[string]any{"description": "Check the truncated marker", "id": entry.ID})
	got, err := lt.Execute(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "truncated: true") || !strings.Contains(got, "stdout_bytes: 512") {
		t.Fatalf("read_shell_log on capture-truncated log = %q", got)
	}
}

type failingLogSink struct{}

func (failingLogSink) SaveShellLog(context.Context, store.ShellLog) (int64, error) {
	return 0, errors.New("disk full")
}

func TestShellLogSaveFailureIsReportedWithoutLosingOutput(t *testing.T) {
	root := t.TempDir()
	tl := NewWithLogStore(root, failingLogSink{})
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Run with an unusable log sink", "command": "echo still-here"})
	if err != nil {
		t.Fatalf("save failure turned the command into an error: %v", err)
	}
	if !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "still-here") {
		t.Fatalf("command output lost on save failure: %q", out)
	}
	if !strings.Contains(out, "shell_log_id: unavailable") || !strings.Contains(out, "shell_log_error: disk full") {
		t.Fatalf("save failure not reported: %q", out)
	}
}

func TestReadShellLogPagingStreamsAndBounds(t *testing.T) {
	st := newLogStore(t)
	stdout := bytes.Repeat([]byte("0123456789"), 100) // 1000 bytes
	stderr := []byte("ERR!")
	id, err := st.SaveShellLog(context.Background(), store.ShellLog{
		Command: "false", Cwd: "/w", ExitCode: -5, TimedOut: false, Truncated: true,
		Stdout: stdout, Stderr: stderr, DurationMs: 42,
	})
	if err != nil {
		t.Fatal(err)
	}
	tl := NewLogTool(st)
	read := func(args map[string]any) string {
		t.Helper()
		args["description"] = "Read the stored log for inspection"
		args["id"] = id
		raw, _ := json.Marshal(args)
		out, err := tl.Execute(context.Background(), raw)
		if err != nil {
			t.Fatalf("read_shell_log(%v): %v", args, err)
		}
		return out
	}
	out := read(map[string]any{"stream": "stdout", "offset": 100, "limit": 50})
	for _, want := range []string{
		"shell_log_id: 1", "command: false", "cwd: /w", "exit_code: -5", "timed_out: false",
		"truncated: true", "duration_ms: 42", "stdout_bytes: 1000", "stderr_bytes: 4",
		"stream: stdout", "offset: 100", "limit: 50", "has_more: true",
		"next_stdout_offset: 150", "next_stderr_offset: none",
		"stdout (offset 100, 50 of 1000 bytes):",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("page output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "stderr (offset") {
		t.Errorf("stream=stdout included stderr text:\n%s", out)
	}
	if !strings.Contains(out, strings.Repeat("0123456789", 5)) {
		t.Errorf("stdout chunk missing expected digits:\n%s", out)
	}
	if strings.Contains(out, strings.Repeat("0123456789", 6)) {
		t.Errorf("stdout chunk exceeded limit:\n%s", out)
	}

	out = read(map[string]any{"stream": "stdout", "offset": 950, "limit": 100})
	if !strings.Contains(out, "has_more: false") || !strings.Contains(out, "next_stdout_offset: none") || !strings.Contains(out, "stdout (offset 950, 50 of 1000 bytes):") {
		t.Fatalf("final page metadata = %q", out)
	}
	out = read(map[string]any{"stream": "stdout", "offset": 1000, "limit": 100})
	if !strings.Contains(out, "has_more: false") || !strings.Contains(out, "(no bytes at offset 1000; stdout is 1000 bytes)") {
		t.Fatalf("past-end page = %q", out)
	}
	out = read(map[string]any{"stream": "stderr"})
	if !strings.Contains(out, "ERR!") || !strings.Contains(out, "has_more: false") || strings.Contains(out, "stdout (offset") {
		t.Fatalf("stderr page = %q", out)
	}
	out = read(map[string]any{"stream": "both", "limit": 100})
	if !strings.Contains(out, "has_more: true") || !strings.Contains(out, "next_stdout_offset: 100") || !strings.Contains(out, "next_stderr_offset: none") {
		t.Fatalf("both-stream page metadata = %q", out)
	}
	if !strings.Contains(out, "stdout (offset 0, 100 of 1000 bytes):") || !strings.Contains(out, "stderr (offset 0, 4 of 4 bytes):") {
		t.Fatalf("both-stream sections missing: %q", out)
	}

	// A large log is never returned whole by the default page.
	bigStdout := bytes.Repeat([]byte("abcdefghij"), 20000) // 200000 bytes
	bigID, err := st.SaveShellLog(context.Background(), store.ShellLog{Command: "yes", Cwd: "/w", Stdout: bigStdout})
	if err != nil {
		t.Fatal(err)
	}
	bigRaw, _ := json.Marshal(map[string]any{"description": "Read the default page of the big log", "id": bigID})
	bigOut, err := tl.Execute(context.Background(), bigRaw)
	if err != nil {
		t.Fatal(err)
	}
	if len(bigOut) > 40000 {
		t.Fatalf("default page is not bounded: %d bytes", len(bigOut))
	}
	if !strings.Contains(bigOut, "has_more: true") || !strings.Contains(bigOut, "stdout_bytes: 200000") || !strings.Contains(bigOut, "next_stdout_offset: 16384") {
		t.Fatalf("big log default page metadata = %q", bigOut[:min(500, len(bigOut))])
	}
	maxRaw, _ := json.Marshal(map[string]any{"description": "Read the maximum page of the big log", "id": bigID, "stream": "stdout", "limit": 65536})
	maxOut, err := tl.Execute(context.Background(), maxRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(maxOut, "stdout (offset 0, 65536 of 200000 bytes):") || !strings.Contains(maxOut, "next_stdout_offset: 65536") {
		t.Fatalf("max page metadata = %q", maxOut[:min(500, len(maxOut))])
	}
}
