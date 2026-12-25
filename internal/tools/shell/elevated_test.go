package shell

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/workspace"
)

func TestShellElevatedDefinitionSchemaAndNames(t *testing.T) {
	ordinary := New(t.TempDir()).Definition()
	elevated := New(t.TempDir()).Elevated().Definition()
	if ordinary.Name != "shell" || elevated.Name != "shell_elevated" {
		t.Fatalf("names = %q / %q, want shell / shell_elevated", ordinary.Name, elevated.Name)
	}
	for _, spec := range []struct {
		name string
		raw  json.RawMessage
	}{{ordinary.Name, ordinary.Parameters}, {elevated.Name, elevated.Parameters}} {
		var schema struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
			Additional *bool                     `json:"additionalProperties"`
		}
		if err := json.Unmarshal(spec.raw, &schema); err != nil {
			t.Fatalf("%s schema: %v", spec.name, err)
		}
		req := map[string]bool{}
		for _, r := range schema.Required {
			req[r] = true
		}
		if !req["description"] || !req["command"] {
			t.Fatalf("%s required = %v, want description and command", spec.name, schema.Required)
		}
		if schema.Additional == nil || *schema.Additional {
			t.Fatalf("%s additionalProperties must be false", spec.name)
		}
		for _, key := range []string{"description", "command", "cwd", "timeout_seconds", "encoding"} {
			prop, ok := schema.Properties[key]
			if !ok {
				t.Fatalf("%s schema missing property %q", spec.name, key)
			}
			desc, _ := prop["description"].(string)
			if strings.TrimSpace(desc) == "" || strings.ContainsAny(desc, "中文测试") {
				t.Errorf("%s property %q description must be non-empty English: %q", spec.name, key, desc)
			}
		}
	}
	if strings.ContainsAny(elevated.Description, "中文测试") || !strings.Contains(elevated.Description, "approval") || !strings.Contains(elevated.Description, "unsandboxed") {
		t.Fatalf("elevated description must be English and explain approval/unsandboxed execution: %q", elevated.Description)
	}
	// Same argument surface for the ordinary and elevated tools.
	var a, b struct {
		Properties map[string]map[string]any `json:"properties"`
		Required   []string                  `json:"required"`
		Additional *bool                     `json:"additionalProperties"`
	}
	_ = json.Unmarshal(ordinary.Parameters, &a)
	_ = json.Unmarshal(elevated.Parameters, &b)
	if len(a.Properties) != len(b.Properties) {
		t.Fatalf("property count ordinary=%d elevated=%d, want same params", len(a.Properties), len(b.Properties))
	}
	for key := range a.Properties {
		if _, ok := b.Properties[key]; !ok {
			t.Errorf("elevated schema lacks ordinary property %q", key)
		}
	}
	if strings.Join(a.Required, ",") != strings.Join(b.Required, ",") {
		t.Fatalf("required mismatch ordinary=%v elevated=%v", a.Required, b.Required)
	}
}

func TestShellElevatedOutsideCommandRequiresApprovalAndRuns(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.txt")
	writeFile(t, outside, "elevated-outside-secret")
	tl := New(root).Elevated()

	var cmd string
	if runtime.GOOS == "windows" {
		cmd = `Get-Content -LiteralPath "` + outside + `"`
	} else {
		cmd = "cat " + outside
	}
	args := map[string]any{"description": "Read the external file with elevated shell", "command": cmd}

	// No approver: fail closed, never execute.
	if out, err := callShell(t, tl, context.Background(), args); !errors.Is(err, approval.ErrUnavailable) || out != "" {
		t.Fatalf("elevated shell without approver = %q, %v; want ErrUnavailable", out, err)
	}

	// Approved: the same capture/log code runs outside the workspace.
	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), args)
	if err != nil {
		t.Fatalf("approved elevated shell: %v", err)
	}
	if !strings.Contains(out, "elevated-outside-secret") || !strings.Contains(out, "exit_code: 0") || !strings.Contains(out, "elevated: true") {
		t.Fatalf("approved elevated shell output = %q", out)
	}
	reqs := rec.requests()
	if len(reqs) != 1 {
		t.Fatalf("elevated approval requests = %d, want 1: %+v", len(reqs), reqs)
	}
	req := reqs[0]
	for _, want := range []string{"Elevation requested", "unsandboxed", "outside the workspace"} {
		if !strings.Contains(req.Reason, want) {
			t.Errorf("elevated reason %q lacks %q", req.Reason, want)
		}
	}
	if req.Tool != "shell_elevated" || req.Action != "elevated_shell" || req.Description != "Read the external file with elevated shell" || req.Target != cmd || !workspace.Same(req.Workspace, root) {
		t.Fatalf("elevated approval request = %+v", req)
	}

	// Denied: nothing runs and the error names description and target.
	marker := filepath.Join(parent, "elevated-denied.txt")
	denyCmd := "echo bad > \"" + marker + "\""
	deny := &askRecord{decision: 1}
	_, err = callShell(t, tl, ctxWith(deny), map[string]any{"description": "Create an external marker after elevation denial", "command": denyCmd})
	if !errors.Is(err, approval.ErrDenied) || !strings.Contains(err.Error(), "Create an external marker after elevation denial") || !strings.Contains(err.Error(), denyCmd) {
		t.Fatalf("denied elevated shell error = %v", err)
	}
	if len(deny.requests()) != 1 || deny.requests()[0].Tool != "shell_elevated" || deny.requests()[0].Action != "elevated_shell" {
		t.Fatalf("denied elevated shell requests = %+v", deny.requests())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("denied elevated shell created %q (stat err %v)", marker, err)
	}

	// Approved marker write actually runs.
	rec = recordsApproving()
	if _, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Create an external marker with elevated shell", "command": denyCmd}); err != nil {
		t.Fatalf("approved elevated marker write: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("approved elevated shell did not create %q: %v", marker, err)
	}
}

func TestShellElevatedOutsideCwdEnvAndTildeAllowedAfterApproval(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	outsideDir := filepath.Join(parent, "outside-dir")
	for _, d := range []string{root, outsideDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(outsideDir, "x.txt"), "x-data")
	tl := New(root).Elevated()
	catX := "cat x.txt"
	if runtime.GOOS == "windows" {
		catX = "Get-Content -LiteralPath 'x.txt'"
	}

	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "List the external directory with elevated shell", "command": catX, "cwd": outsideDir})
	if err != nil || !strings.Contains(out, "x-data") || !strings.Contains(out, "elevated: true") {
		t.Fatalf("approved elevated outside cwd = %q, %v", out, err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Action != "elevated_shell" || !strings.Contains(reqs[0].Reason, "cwd is outside the workspace") {
		t.Fatalf("elevated outside cwd approval = %+v", reqs)
	}

	envCmd := "echo $HOME"
	if runtime.GOOS == "windows" {
		envCmd = "Write-Output $env:USERPROFILE"
	}
	rec = recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print home variable with elevated shell", "command": envCmd}); err != nil || !strings.Contains(out, "exit_code: 0") {
		t.Fatalf("approved elevated env reference = %q, %v", out, err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "shell_elevated" {
		t.Fatalf("elevated env approval = %+v", reqs)
	}

	rec = recordsApproving()
	if out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print tilde with elevated shell", "command": "echo ~"}); err != nil || !strings.Contains(out, "exit_code: 0") {
		t.Fatalf("approved elevated tilde reference = %q, %v", out, err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "shell_elevated" {
		t.Fatalf("elevated tilde approval = %+v", reqs)
	}
}

func TestShellElevatedInsideStillAsksInWorkspaceMode(t *testing.T) {
	root := t.TempDir()
	tl := New(root).Elevated()
	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Echo inside with elevated shell", "command": "echo inside-elevated"})
	if err != nil || !strings.Contains(out, "inside-elevated") {
		t.Fatalf("approved elevated inside command = %q, %v", out, err)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "shell_elevated" || reqs[0].Action != "elevated_shell" {
		t.Fatalf("elevated inside approval = %+v", reqs)
	}

	marker := filepath.Join(root, "denied-marker.txt")
	deny := &askRecord{decision: 1}
	if out, err := callShell(t, tl, ctxWith(deny), map[string]any{"description": "Denied elevated inside marker", "command": "echo bad > \"" + marker + "\""}); !errors.Is(err, approval.ErrDenied) || out != "" {
		t.Fatalf("denied elevated inside command = %q, %v; want ErrDenied", out, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("denied elevated inside command created %q (stat err %v)", marker, err)
	}
}

func TestShellElevatedNoSandboxRunsWithoutApproval(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	outside := filepath.Join(other, "outside.txt")
	writeFile(t, outside, "ELEVATED-NO-SANDBOX-DATA")
	tl := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}), nil).Elevated()
	cmd := "cat " + outside
	if runtime.GOOS == "windows" {
		cmd = `Get-Content -LiteralPath "` + outside + `"`
	}
	rec := &askRecord{decision: 1} // any approval call would deny and fail this test
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Read outside with elevated shell in no-sandbox mode", "command": cmd, "cwd": other})
	if err != nil || !strings.Contains(out, "ELEVATED-NO-SANDBOX-DATA") || !strings.Contains(out, "elevated: true") {
		t.Fatalf("none-mode elevated shell = %q, %v", out, err)
	}
	if len(rec.requests()) != 0 {
		t.Fatalf("none-mode elevated shell asked for approval: %+v", rec.requests())
	}
}

func TestElevatedShellPersistsLogsAndEnvironmentIsSanitized(t *testing.T) {
	t.Setenv("MOTE_HOST_TOKEN", "super-secret-elevated-token")
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithAccess(workspace.Fixed(root), st).Elevated()
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'out-line'; [Console]::Error.WriteLine('err-line'); Get-ChildItem Env: | ForEach-Object { $_.Name + '=' + $_.Value }"
	} else {
		cmd = "printf 'out-line\n'; printf 'err-line\n' >&2; env"
	}
	rec := recordsApproving()
	out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Print streams and environment with elevated shell", "command": cmd})
	if err != nil {
		t.Fatalf("elevated logged shell: %v", err)
	}
	if !strings.Contains(out, "elevated: true") || !strings.Contains(out, "shell_log_id: ") || !strings.Contains(out, "shell_log_view: use read_shell_log(") {
		t.Fatalf("elevated shell result lacks elevated/log markers: %q", out)
	}
	if strings.Contains(out, "super-secret-elevated-token") || strings.Contains(strings.ToUpper(out), "MOTE_HOST_TOKEN") {
		t.Fatalf("elevated shell child environment leaked MOTE_*: %q", out)
	}
	if !strings.Contains(strings.ToUpper(out), "PATH=") {
		t.Fatalf("elevated shell child environment lacks PATH: %q", out)
	}
	id := logIDFromOutput(t, out)
	entry, err := st.GetShellLog(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Command != cmd || entry.ExitCode != 0 || entry.TimedOut || entry.Truncated {
		t.Fatalf("elevated stored shell log = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "out-line") || strings.Contains(string(entry.Stdout), "err-line") {
		t.Fatalf("elevated stored stdout = %q, want only out-line", entry.Stdout)
	}
	if !strings.Contains(string(entry.Stderr), "err-line") {
		t.Fatalf("elevated stored stderr = %q, want err-line", entry.Stderr)
	}
	// The same read_shell_log tool pages the captured streams.
	lt := NewLogTool(st)
	rawArgs, _ := json.Marshal(map[string]any{"description": "Read the elevated shell log", "id": id, "stream": "stdout"})
	got, err := lt.Execute(context.Background(), rawArgs)
	if err != nil || !strings.Contains(got, "out-line") || !strings.Contains(got, "has_more: false") {
		t.Fatalf("read_shell_log for elevated log = %q, %v", got, err)
	}
	// The saved log went through the same approval gate once.
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "shell_elevated" || reqs[0].Action != "elevated_shell" {
		t.Fatalf("elevated logged shell approval = %+v", reqs)
	}
}

func TestElevatedShellTimeoutAndCaptureTruncation(t *testing.T) {
	t.Run("timeout kills and returns partial result", func(t *testing.T) {
		root := t.TempDir()
		tl := NewWithAccess(workspace.Fixed(root), nil).Elevated()
		cmd := "sleep 5"
		if runtime.GOOS == "windows" {
			cmd = "Start-Sleep -Seconds 10"
		}
		rec := recordsApproving()
		started := time.Now()
		out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Sleep longer than the elevated timeout", "command": cmd, "timeout_seconds": 1})
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("elevated timeout returned error: %v", err)
		}
		if !strings.Contains(out, "timed_out: true") || !strings.Contains(out, "exit_code: -1") || !strings.Contains(out, "elevated: true") {
			t.Fatalf("elevated timeout output = %q", out)
		}
		if elapsed > 4*time.Second {
			t.Fatalf("elevated timeout took %s, want under 4s", elapsed)
		}
		if len(rec.requests()) != 1 {
			t.Fatalf("elevated timeout approval requests = %+v", rec.requests())
		}
	})

	t.Run("large output is truncated", func(t *testing.T) {
		root := t.TempDir()
		tl := NewWithAccess(workspace.Fixed(root), nil).Elevated()
		tl.maxOutputBytes = 1024
		rec := recordsApproving()
		out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Produce more output than the elevated capture limit", "command": bigOutputCommand(), "timeout_seconds": 20})
		if err != nil {
			t.Fatalf("elevated truncated command error: %v", err)
		}
		if !strings.Contains(out, "truncated") || !strings.Contains(out, "exit_code: -1") || !strings.Contains(out, "elevated: true") {
			t.Fatalf("elevated truncated output = %q", out)
		}
		if len(out) > 8*1024 {
			t.Fatalf("elevated captured output %d bytes is not bounded", len(out))
		}
	})

	t.Run("preview truncation keeps full capture", func(t *testing.T) {
		st := newLogStore(t)
		root := t.TempDir()
		tl := NewWithAccess(workspace.Fixed(root), st).Elevated()
		tl.previewBytes = 100
		rec := recordsApproving()
		out, err := callShell(t, tl, ctxWith(rec), map[string]any{"description": "Produce a long elevated output", "command": bigOutputCommand(), "timeout_seconds": 30})
		if err != nil {
			t.Fatalf("elevated preview command: %v", err)
		}
		if !strings.Contains(out, "preview truncated") || !strings.Contains(out, "read_shell_log(") || !strings.Contains(out, "elevated: true") {
			t.Fatalf("elevated preview truncation result = %q", out)
		}
		entry, err := st.GetShellLog(context.Background(), logIDFromOutput(t, out))
		if err != nil || len(entry.Stdout) <= 1000 {
			t.Fatalf("elevated preview truncation lost full capture: %+v, %v", entry, err)
		}
	})
}

func TestElevatedShellContextCancellationStillPersistsPartialLog(t *testing.T) {
	st := newLogStore(t)
	root := t.TempDir()
	tl := NewWithAccess(workspace.Fixed(root), st).Elevated()
	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'before-cancel'; Set-Content -LiteralPath 'ready.flag' -Value 'ready'; Start-Sleep -Seconds 10"
	} else {
		cmd = "printf 'before-cancel\n'; touch ready.flag; sleep 5"
	}
	rec := recordsApproving()
	ctx, cancel := context.WithCancel(ctxWith(rec))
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
	out, err := callShell(t, tl, ctx, map[string]any{"description": "Cancel elevated shell after partial output", "command": cmd})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled elevated shell = %q, %v; want context.Canceled", out, err)
	}
	entry := latestShellLog(t, st)
	if entry.Command != cmd || entry.Cwd == "" {
		t.Fatalf("cancelled elevated log metadata = %+v", entry)
	}
	if !strings.Contains(string(entry.Stdout), "before-cancel") {
		t.Fatalf("cancelled elevated log lost partial stdout: %q", entry.Stdout)
	}
	if reqs := rec.requests(); len(reqs) != 1 || reqs[0].Tool != "shell_elevated" {
		t.Fatalf("cancelled elevated approval requests = %+v", reqs)
	}
}
