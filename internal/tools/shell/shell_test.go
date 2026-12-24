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
	for _, key := range []string{"description", "command", "cwd", "timeout_seconds"} {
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
		cat = "type inside.txt"
	}
	out, err = callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read the inside note", "command": cat})
	if err != nil || !strings.Contains(out, "inside-data") {
		t.Fatalf("read output = %q, %v", out, err)
	}

	// cwd is resolved relative to the workspace and the command still runs
	// without approval.
	cat2 := "cat deep.txt"
	if runtime.GOOS == "windows" {
		cat2 = "type deep.txt"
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
	if runtime.GOOS == "windows" {
		cmd = "exit /b 3"
	}
	out, err := callShell(t, tl, context.Background(), map[string]any{"description": "Exit with status 3", "command": cmd})
	if err != nil {
		t.Fatalf("non-zero exit returned error: %v", err)
	}
	if !strings.Contains(out, "exit_code: 3") || !strings.Contains(out, "timed_out: false") {
		t.Fatalf("non-zero output = %q", out)
	}
}

func TestOutsideCommandRequiresApprovalAndRunsWhenAllowed(t *testing.T) {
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
		cmd = `type "` + outside + `"`
	} else {
		cmd = "cat " + outside
	}

	// No approver: fails closed without executing.
	if _, err := callShell(t, tl, context.Background(), map[string]any{"description": "Read the external file", "command": cmd}); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("no-approver error = %v, want ErrUnavailable", err)
	}

	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read the external file", "command": cmd})
	if err != nil {
		t.Fatalf("approved command: %v", err)
	}
	if !strings.Contains(out, "outside-secret") || !strings.Contains(out, "exit_code: 0") {
		t.Fatalf("approved output = %q", out)
	}
	reqs := rec.requests()
	if len(reqs) != 1 {
		t.Fatalf("approval requests = %d, want 1: %+v", len(reqs), reqs)
	}
	req := reqs[0]
	if req.Tool != "shell" || req.Description != "Read the external file" || req.Action != "shell" || req.Target != cmd || req.Workspace != root || !strings.Contains(req.Reason, "outside the workspace") {
		t.Fatalf("approval request = %+v", req)
	}

	// Denied: nothing runs and the error names description and target.
	deny := &askRecord{decision: 1}
	_, err = callShell(t, tl, ctxWith(deny), map[string]any{"description": "Read the external file", "command": cmd})
	if !errors.Is(err, approval.ErrDenied) || !strings.Contains(err.Error(), "Read the external file") || !strings.Contains(err.Error(), cmd) {
		t.Fatalf("denied error = %v", err)
	}
	if len(deny.requests()) != 1 {
		t.Fatalf("deny recorded %d requests", len(deny.requests()))
	}
}

func TestRelativeTraversalAndCwdOutsideRequireApproval(t *testing.T) {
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
		traversal = `type ..\..\outside.txt`
		catX = "type x.txt"
	} else {
		traversal = "cat ../../outside.txt"
		catX = "cat x.txt"
	}
	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read via parent traversal", "command": traversal, "cwd": "sub"})
	if err != nil || !strings.Contains(out, "escape-data") {
		t.Fatalf("approved traversal = %q, %v", out, err)
	}
	if len(rec.requests()) != 1 || !strings.Contains(rec.requests()[0].Reason, "outside the workspace") {
		t.Fatalf("traversal approval = %+v", rec.requests())
	}

	// A cwd outside the workspace is approved on its own (no path token in the command).
	rec = recordsApproving()
	out, err = callShell(t, tl, ctxWith(rec), map[string]any{"description": "List the external directory", "command": catX, "cwd": filepath.Join(parent, "outside-dir")})
	if err != nil || !strings.Contains(out, "x-data") {
		t.Fatalf("approved outside cwd = %q, %v", out, err)
	}
	reqs := rec.requests()
	if len(reqs) != 1 || reqs[0].Action != "shell" || !strings.Contains(reqs[0].Reason, "cwd is outside the workspace") {
		t.Fatalf("outside cwd approval = %+v", reqs)
	}

	// Outside cwd without approval fails closed before starting anything.
	if _, err := callShell(t, tl, context.Background(), map[string]any{"description": "Run in external cwd", "command": catX, "cwd": filepath.Join(parent, "outside-dir")}); !errors.Is(err, approval.ErrUnavailable) {
		t.Fatalf("outside cwd no-approver error = %v", err)
	}
}

func TestEnvAndTildeReferencesRequireApproval(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "echo %USERPROFILE%"
	} else {
		cmd = "echo $HOME"
	}
	rec := recordsApproving()
	if _, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print the home variable", "command": cmd}); err != nil {
		t.Fatalf("approved env command: %v", err)
	}
	reqs := rec.requests()
	if len(reqs) != 1 || !strings.Contains(reqs[0].Reason, "environment variable") {
		t.Fatalf("env approval = %+v", reqs)
	}

	rec = recordsApproving()
	if _, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print the tilde", "command": "echo ~"}); err != nil {
		t.Fatalf("approved tilde command: %v", err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || !strings.Contains(reqs[0].Reason, "home directory") {
		t.Fatalf("tilde approval = %+v", reqs)
	}
}

func TestTimeoutKillsCommandAndReturnsPartialResult(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	cmd := "sleep 5"
	if runtime.GOOS == "windows" {
		cmd = "ping -n 10 127.0.0.1"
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
		cmd = "for /L %i in (1,1,5000) do @echo 012345678901234567890123456789012345678901234567890123456789"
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
		cmd = "set"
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

func TestApprovalCancelIsContextError(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	tl := New(root)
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
		cmd = "echo C:\\outside"
	}
	_, err := callShell(t, tl, ctx, map[string]any{"description": "Echo outside path", "command": cmd})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled approval = %v, want context.Canceled", err)
	}
}
