package shell

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/workspace"
)

func shellModeCall(t *testing.T, tl *Tool, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return tl.Execute(context.Background(), raw)
}

func TestShellNoSandboxRunsOutsideWithoutApproval(t *testing.T) {
	base := t.TempDir()
	other := t.TempDir()
	outside := filepath.Join(other, "outside.txt")
	if err := os.WriteFile(outside, []byte("SHELL-NO-SANDBOX-DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := "cat \"" + outside + "\""
	if runtime.GOOS == "windows" {
		cmd = "Get-Content -LiteralPath \"" + outside + "\""
	}
	tl := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModeNone, Root: base}), nil)
	out, err := shellModeCall(t, tl, map[string]any{"description": "Read outside in no-sandbox mode", "command": cmd})
	if err != nil || !strings.Contains(out, "SHELL-NO-SANDBOX-DATA") || !strings.Contains(out, "exit_code: 0") {
		t.Fatalf("no-sandbox shell = %q, %v", out, err)
	}
	// An explicit cwd outside the base directory is also allowed.
	out, err = shellModeCall(t, tl, map[string]any{"description": "Run with an outside cwd", "command": "echo cwd-ok", "cwd": other})
	if err != nil || !strings.Contains(out, "cwd-ok") {
		t.Fatalf("no-sandbox shell outside cwd = %q, %v", out, err)
	}
	pending := NewWithAccess(workspace.Static(workspace.Access{Mode: workspace.ModePending, Root: base}), nil)
	if _, err := shellModeCall(t, pending, map[string]any{"description": "Run while consent is pending", "command": "echo nope"}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("pending shell err = %v, want consent-pending refusal", err)
	}
}
