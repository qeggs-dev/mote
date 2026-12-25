package shell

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
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
)

type askRecord struct {
	mu       sync.Mutex
	reqs     []approval.Request
	decision int // 0 approve, 1 deny, 2 block until ctx
}

func (a *askRecord) Ask(ctx context.Context, req approval.Request) error {
	a.mu.Lock()
	a.reqs = append(a.reqs, req)
	d := a.decision
	a.mu.Unlock()
	switch d {
	case 1:
		return &approval.DeniedError{Request: req}
	case 2:
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (a *askRecord) requests() []approval.Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]approval.Request(nil), a.reqs...)
}

func recordsApproving() *askRecord { return &askRecord{} }

func ctxWith(a *askRecord) context.Context {
	return approval.WithApprover(context.Background(), a)
}

func callShell(t *testing.T, tl *Tool, ctx context.Context, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return tl.Execute(ctx, raw)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaRequiresDescriptionAndCommand(t *testing.T) {
	tl := New(t.TempDir())
	spec := tl.Definition()
	if spec.Name != "shell" {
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
	if !req["description"] || !req["command"] {
		t.Fatalf("required = %v, want description and command", schema.Required)
	}
	if schema.Additional == nil || *schema.Additional {
		t.Fatal("additionalProperties must be false")
	}
	for _, key := range []string{"description", "command", "cwd", "timeout_seconds", "encoding"} {
		prop, ok := schema.Properties[key]
		if !ok {
			t.Fatalf("schema missing property %q", key)
		}
		desc, _ := prop["description"].(string)
		if strings.TrimSpace(desc) == "" || strings.ContainsAny(desc, "中文测试") {
			t.Errorf("property %q description must be non-empty English: %q", key, desc)
		}
	}

	ctx := context.Background()
	for _, raw := range []string{
		`{"command":"echo hi"}`,
		`{"description":"","command":"echo hi"}`,
		`{"description":"run echo"}`,
		`{"description":"run echo","command":"   "}`,
		`{"description":"run echo","command":"echo hi","timeout_seconds":0}`,
		`{"description":"run echo","command":"echo hi","timeout_seconds":301}`,
		`{"description":"run echo","command":"echo hi","cwd":"does-not-exist-xyz"}`,
		`{"description":"run echo","command":"echo hi","encoding":"definitely-not-an-encoding"}`,
	} {
		if _, err := tl.Execute(ctx, json.RawMessage(raw)); err == nil {
			t.Errorf("Execute(%s) succeeded, want error", raw)
		}
	}
}

func TestWorkspaceCommandsRunWithoutApproval(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "inside.txt"), "inside-data")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "sub", "deep.txt"), "deep-data")
	tl := New(root)

	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Echo a greeting in the workspace", "command": "echo hello"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "hello") {
		t.Fatalf("echo output = %q", out)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("inside command asked for approval: %+v", rec.requests())
	}

	cat := "cat inside.txt"
	if runtime.GOOS == "windows" {
		cat = "Get-Content -LiteralPath inside.txt"
	}
	out, err = callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read the inside note", "command": cat})
	if err != nil || !strings.Contains(out, "inside-data") {
		t.Fatalf("read output = %q, %v", out, err)
	}

	// cwd is resolved relative to the workspace and the command still runs
	// without approval.
	cat2 := "cat deep.txt"
	if runtime.GOOS == "windows" {
		cat2 = "Get-Content -LiteralPath deep.txt"
	}
	out, err = callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read a file from the subdirectory", "command": cat2, "cwd": "sub"})
	if err != nil || !strings.Contains(out, "deep-data") {
		t.Fatalf("cwd output = %q, %v", out, err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("workspace cwd asked for approval: %+v", rec.requests())
	}
}

func TestNonZeroExitIsReturnedAsNormalResult(t *testing.T) {
	tl := New(t.TempDir())
	cmd := "exit 3"
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Exit with status 3", "command": cmd})
	if err != nil {
		t.Fatalf("non-zero exit returned error: %v", err)
	}
	if !strings.Contains(out, "exit_code: 3") || !strings.Contains(out, "timed_out: false") {
		t.Fatalf("non-zero output = %q", out)
	}
}

func TestOutsideCommandDeniedWithoutApproval(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	writeFile(t, outside, "outside-secret")
	tl := New(root)

	var cmd string
	if runtime.GOOS == "windows" {
		cmd = `Get-Content -LiteralPath "` + outside + `"`
	} else {
		cmd = "cat " + outside
	}

	// No approver: ordinary outside shell is a direct sandbox denial, not an
	// approval error, and must not run.
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Read the external file", "command": cmd})
	if err == nil || out != "" {
		t.Fatalf("ordinary outside shell = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "outside workspace") || !strings.Contains(err.Error(), "shell_elevated") {
		t.Fatalf("ordinary outside shell err = %v, want sandbox denied naming shell_elevated", err)
	}
	if errors.Is(err, approval.ErrUnavailable) || errors.Is(err, approval.ErrDenied) {
		t.Fatalf("ordinary outside shell err = %v, want a direct sandbox denial, not an approval error", err)
	}

	// Even when an approver would approve, ordinary shell must not prompt.
	rec := recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read the external file", "command": cmd}); err == nil || out != "" {
		t.Fatalf("ordinary outside shell with approver = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") {
		t.Fatalf("ordinary outside shell with approver err = %v, want sandbox denied", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary outside shell called the approver: %+v", rec.requests())
	}

	// A denied command must never start: this one would create a marker file if
	// the sandbox check were missing.
	marker := filepath.Join(parent, "should-not-exist.txt")
	badCmd := "echo bad > \"" + marker + "\""
	rec = recordsApproving()
	if _, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Create an external marker", "command": badCmd}); err == nil || !strings.Contains(err.Error(), "sandbox denied") {
		t.Fatalf("ordinary external write shell err = %v, want sandbox denied", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary external write shell called the approver: %+v", rec.requests())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("denied shell command started and created %q (stat err %v)", marker, err)
	}
}

func TestRelativeTraversalAndCwdOutsideDenied(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "outside.txt"), "escape-data")
	if err := os.MkdirAll(filepath.Join(parent, "outside-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "outside-dir", "x.txt"), "x-data")
	tl := New(root)

	var traversal, catX string
	if runtime.GOOS == "windows" {
		traversal = `Get-Content -LiteralPath '..\..\outside.txt'`
		catX = "Get-Content -LiteralPath 'x.txt'"
	} else {
		traversal = "cat ../../outside.txt"
		catX = "cat x.txt"
	}
	// Parent traversal is a static-scan finding: denied without approval.
	rec := recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read via parent traversal", "command": traversal, "cwd": "sub"}); err == nil || out != "" {
		t.Fatalf("ordinary traversal = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "outside workspace") || !strings.Contains(err.Error(), "shell_elevated") {
		t.Fatalf("ordinary traversal err = %v, want sandbox denied naming shell_elevated", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary traversal called the approver: %+v", rec.requests())
	}

	// A cwd outside the workspace is denied on its own (no path token in the
	// command) and nothing runs there.
	outsideDir := filepath.Join(parent, "outside-dir")
	rec = recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "List the external directory", "command": catX, "cwd": outsideDir}); err == nil || out != "" {
		t.Fatalf("ordinary outside cwd = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "cwd") || !strings.Contains(err.Error(), "outside workspace") || !strings.Contains(err.Error(), "shell_elevated") {
		t.Fatalf("ordinary outside cwd err = %v, want sandbox denied naming shell_elevated", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary outside cwd called the approver: %+v", rec.requests())
	}
	// No approver makes no difference for ordinary tools.
	if _, err := callShell(t, tl, context.Background(), map[string]any{"description": "Run in external cwd", "command": catX, "cwd": outsideDir}); err == nil || !strings.Contains(err.Error(), "sandbox denied") {
		t.Fatalf("ordinary outside cwd no-approver err = %v, want sandbox denied", err)
	}
	// Prove the process never started with the outside cwd.
	marker := filepath.Join(outsideDir, "made.txt")
	rec = recordsApproving()
	if _, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Try to write in the external cwd", "command": "echo bad > made.txt", "cwd": outsideDir}); err == nil || !strings.Contains(err.Error(), "sandbox denied") {
		t.Fatalf("ordinary external cwd write err = %v, want sandbox denied", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("denied outside-cwd command created %q (stat err %v)", marker, err)
	}
}

func TestEnvAndTildeReferencesDenied(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output $env:USERPROFILE"
	} else {
		cmd = "echo $HOME"
	}
	rec := recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print the home variable", "command": cmd}); err == nil || out != "" {
		t.Fatalf("ordinary env command = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "environment variable") || !strings.Contains(err.Error(), "shell_elevated") {
		t.Fatalf("ordinary env command err = %v, want sandbox denied naming shell_elevated", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary env command called the approver: %+v", rec.requests())
	}

	rec = recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print the tilde", "command": "echo ~"}); err == nil || out != "" {
		t.Fatalf("ordinary tilde command = %q, %v; want sandbox denied", out, err)
	} else if !strings.Contains(err.Error(), "sandbox denied") || !strings.Contains(err.Error(), "home directory") || !strings.Contains(err.Error(), "shell_elevated") {
		t.Fatalf("ordinary tilde command err = %v, want sandbox denied naming shell_elevated", err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("ordinary tilde command called the approver: %+v", rec.requests())
	}
}

func TestTimeoutKillsCommandAndReturnsPartialResult(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	cmd := "sleep 5"
	if runtime.GOOS == "windows" {
		cmd = "Start-Sleep -Seconds 10"
	}
	started := time.Now()
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Sleep longer than the timeout", "command": cmd, "timeout_seconds": 1})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("timeout returned error: %v", err)
	}
	if !strings.Contains(out, "timed_out: true") || !strings.Contains(out, "exit_code: -1") {
		t.Fatalf("timeout output = %q", out)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout took %s, want under 4s", elapsed)
	}
}

func TestLargeOutputIsTruncatedAndTerminatesCommand(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	tl.maxOutputBytes = 1024
	cmd := "seq 1 5000"
	if runtime.GOOS == "windows" {
		cmd = "1..5000 | ForEach-Object { '012345678901234567890123456789012345678901234567890123456789' }"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Produce more output than the capture limit", "command": cmd, "timeout_seconds": 20})
	if err != nil {
		t.Fatalf("truncated command error: %v", err)
	}
	if !strings.Contains(out, "truncated") || !strings.Contains(out, "exit_code: -1") {
		t.Fatalf("truncated output = %q", out)
	}
	if len(out) > 8*1024 {
		t.Fatalf("captured output %d bytes is not bounded", len(out))
	}
}

func TestChildEnvironmentStripsMoteVariables(t *testing.T) {
	t.Setenv("MOTE_HOST_TOKEN", "super-secret-host-token")
	t.Setenv("MOTE_CONTEXT_LIMIT_TOKENS", "999")
	root := t.TempDir()
	tl := New(root)
	cmd := "env"
	if runtime.GOOS == "windows" {
		cmd = "Get-ChildItem Env: | ForEach-Object { $_.Name + '=' + $_.Value }"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "List the child environment", "command": cmd})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "super-secret-host-token") || strings.Contains(strings.ToUpper(out), "MOTE_HOST_TOKEN") || strings.Contains(strings.ToUpper(out), "MOTE_CONTEXT_LIMIT_TOKENS=") {
		t.Fatalf("child environment leaked MOTE_* variables: %q", out)
	}
	if !strings.Contains(strings.ToUpper(out), "PATH=") {
		t.Fatalf("child environment lacks PATH: %q", out)
	}
}

func TestCanceledContextDoesNotRun(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := callShell(t, tl, ctx, map[string]any{"description": "Run after cancel", "command": "echo hi"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Execute = %v, want context.Canceled", err)
	}
}

func TestElevatedApprovalCancelIsContextError(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	tl := New(root).Elevated()
	rec := &askRecord{decision: 2}
	ctx, cancel := context.WithCancel(ctxWith(rec))
	go func() {
		for len(rec.requests()) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	cmd := "echo /outside"
	if runtime.GOOS == "windows" {
		cmd = `Write-Output 'C:\outside'`
	}
	_, err := callShell(t, tl, ctx, map[string]any{"description": "Echo outside path", "command": cmd})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled elevated approval = %v, want context.Canceled", err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != ElevatedToolName || reqs[0].Action != "elevated_shell" {
		t.Fatalf("elevated cancel approval requests = %+v", reqs)
	}
}
