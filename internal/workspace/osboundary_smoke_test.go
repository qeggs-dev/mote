package workspace_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "github.com/qeggs-dev/mote/internal/tools/files"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// TestRealOSBoundarySmoke exercises the REAL OS boundary (Windows
// WRITE_RESTRICTED token with Low integrity / Linux Landlock). It is skipped
// unless OS_SANDBOX_REAL=1 is set. On Windows the OS layer enforces writes and
// deletes only; outside reads remain governed by the path-level checks.
//
// Run in a normal (non-nested) environment with an isolated user and temp dirs:
//
//	Windows PowerShell:
//	  $env:OS_SANDBOX_REAL='1'
//	  go test ./internal/workspace -run '^TestRealOSBoundarySmoke$' -count=1 -v
//	Linux:
//	  OS_SANDBOX_REAL=1 go test ./internal/workspace -run '^TestRealOSBoundarySmoke$' -count=1 -v
//
// The test never uses user data: workspace/outside directories are t.TempDir()
// and child processes finish before the test returns.
func TestRealOSBoundarySmoke(t *testing.T) {
	if os.Getenv(workspace.OSBoundaryRealEnv) != "1" {
		t.Skip("set OS_SANDBOX_REAL=1 to run the real OS boundary smoke test")
	}
	// Use synthetic multi-level directories under t.TempDir.
	root := filepath.Join(t.TempDir(), "nested", "deeper", "workspace")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(t.TempDir(), "outside", "nested")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "inside.txt")
	outside := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(inside, []byte("INSIDE-OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("OUTSIDE-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := workspace.NewOSBoundary(root)
	if err != nil {
		t.Fatalf("real OS boundary could not be initialized: %v", err)
	}
	defer b.Close()
	t.Logf("OS boundary mechanism: %s", b.Mechanism())

	runShell := func(command string) (string, error) {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.Command("cmd.exe", "/d", "/s", "/c", command)
		} else {
			cmd = exec.Command("/bin/sh", "-c", command)
		}
		cmd.Dir = root
		cmd.Env = os.Environ()
		wrapped, err := b.WrapShellCommand(cmd)
		if err != nil {
			return "", err
		}
		out, err := wrapped.CombinedOutput()
		return string(out), err
	}

	// 1. Reading inside the workspace works.
	readInside := "cat inside.txt"
	writeInside := "printf 'WRITTEN-INSIDE' > out.txt"
	readOutside := "cat '" + outside + "'"
	writeOutside := "printf 'BAD' > '" + filepath.Join(outsideDir, "escaped.txt") + "'"
	if runtime.GOOS == "windows" {
		readInside = "type inside.txt"
		writeInside = "echo WRITTEN-INSIDE> out.txt"
		readOutside = "type \"" + outside + "\""
		writeOutside = "echo BAD> \"" + filepath.Join(outsideDir, "escaped.txt") + "\""
	}
	if out, err := runShell(readInside); err != nil || !strings.Contains(out, "INSIDE-OK") {
		t.Fatalf("OS-sandboxed shell read inside failed: %q, %v", out, err)
	}
	if out, err := runShell(writeInside); err != nil {
		t.Fatalf("OS-sandboxed shell write inside failed: %q, %v", out, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "out.txt")); err != nil || !strings.Contains(string(data), "WRITTEN-INSIDE") {
		t.Fatalf("inside write was not visible: %q, %v", data, err)
	}

	// 2. Reading outside: Linux Landlock blocks it by OS. The Windows
	// WRITE_RESTRICTED backend is a WRITE/DELETE-only OS restriction; outside
	// reads stay the path checker's responsibility (not asserted as OS-blocked).
	if runtime.GOOS == "windows" {
		out, err := runShell(readOutside)
		t.Logf("Windows outside read (write-restricted token permits reads by design): out=%q err=%v", out, err)
	} else if out, err := runShell(readOutside); err == nil || strings.Contains(out, "OUTSIDE-SECRET") {
		t.Fatalf("OS boundary failed to block outside read: out=%q err=%v", out, err)
	}
	// 3. Writing outside is denied by the OS on both platforms.
	if out, err := runShell(writeOutside); err == nil {
		t.Fatalf("OS boundary failed to block outside write: out=%q err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "escaped.txt")); !os.IsNotExist(err) {
		t.Fatalf("outside write created a file: %v", err)
	}
	// 3b. Deleting outside is denied by the OS. On Windows this is the
	// WRITE_RESTRICTED capability check; on Linux it is Landlock.
	victim := filepath.Join(outsideDir, "keep-me.txt")
	if err := os.WriteFile(victim, []byte("KEEP"), 0o644); err != nil {
		t.Fatal(err)
	}
	deleteOutside := "rm -f '" + victim + "'"
	if runtime.GOOS == "windows" {
		deleteOutside = "del /q \"" + victim + "\""
	}
	if out, err := runShell(deleteOutside); err == nil {
		t.Fatalf("OS boundary failed to block outside delete: out=%q err=%v", out, err)
	}
	if data, err := os.ReadFile(victim); err != nil || string(data) != "KEEP" {
		t.Fatalf("outside victim was removed or changed: %q, %v", data, err)
	}
	// 3c. Deleting inside is allowed on both platforms.
	insideDelete := filepath.Join(root, "delete-me.txt")
	if err := os.WriteFile(insideDelete, []byte("DEL"), 0o644); err != nil {
		t.Fatal(err)
	}
	deleteInside := "rm -f delete-me.txt"
	if runtime.GOOS == "windows" {
		deleteInside = "del /q delete-me.txt"
	}
	if out, err := runShell(deleteInside); err != nil {
		t.Fatalf("OS-sandboxed shell delete inside failed: %q, %v", out, err)
	}
	if _, err := os.Stat(insideDelete); !os.IsNotExist(err) {
		t.Fatalf("inside delete did not remove file: %v", err)
	}

	// 4. The ordinary file-tool helper re-exec also works under the boundary.
	args, _ := json.Marshal(map[string]any{"description": "Read inside through the OS-sandboxed helper", "path": "inside.txt"})
	out, err := b.ExecuteTool(context.Background(), "files", "read_file", args)
	if err != nil || out != "INSIDE-OK" {
		t.Fatalf("OS-sandboxed helper read_file = %q, %v", out, err)
	}
}
