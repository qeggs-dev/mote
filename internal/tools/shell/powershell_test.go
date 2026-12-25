//go:build windows

package shell

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func decodePowerShellEncodedCommand(t *testing.T, s string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("base64 decode -EncodedCommand: %v", err)
	}
	if len(b)%2 != 0 {
		t.Fatalf("-EncodedCommand payload length %d is odd, want UTF-16LE", len(b))
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return string(utf16.Decode(u))
}

func TestWindowsPowerShellArgvAndWrapper(t *testing.T) {
	command := "Write-Output '中文 \"quoted\"'\nexit 7"
	enc := mustLookupEncoding(t, "gbk")
	cmd := newShellCommand(command, enc)
	if len(cmd.Args) != 8 {
		t.Fatalf("argv = %#v, want executable + six flags + encoded command", cmd.Args)
	}
	if !strings.HasSuffix(strings.ToLower(cmd.Args[0]), "powershell.exe") {
		t.Fatalf("executable = %q, want powershell.exe", cmd.Args[0])
	}
	wantPrefix := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand"}
	for i, want := range wantPrefix {
		if cmd.Args[i+1] != want {
			t.Fatalf("arg %d = %q, want %q (argv %#v)", i+1, cmd.Args[i+1], want, cmd.Args)
		}
	}
	script := decodePowerShellEncodedCommand(t, cmd.Args[7])
	if !strings.Contains(script, enc.PSEncoding) {
		t.Errorf("wrapper does not select the requested encoding expression %q:\n%s", enc.PSEncoding, script)
	}
	for _, want := range []string{
		"[Console]::OutputEncoding = $__moteEnc",
		"$OutputEncoding = $__moteEnc",
		"[Console]::SetOut",
		"[Console]::SetError",
		"$global:LASTEXITCODE = $null",
		"UTF8.GetString",
		"exit $__moteCode",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("wrapper lacks %q:\n%s", want, script)
		}
	}
	if !strings.Contains(script, base64.StdEncoding.EncodeToString([]byte(command+"\n$__moteOk = $?"))) {
		t.Error("wrapper does not embed the base64 UTF-8 command plus sentinel")
	}
	if strings.Contains(script, "中文") {
		t.Error("wrapper embeds the raw Unicode command instead of a base64 payload")
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&createNewProcessGroup == 0 {
		t.Fatalf("SysProcAttr = %+v, want hidden new process group", cmd.SysProcAttr)
	}

	// The -EncodedCommand transport has a finite command-line budget. An
	// overlong command is rejected with a clear error before starting.
	long := "Write-Output '" + strings.Repeat("x", 30000) + "'"
	if err := validateShellCommand(long, defaultOutputEncoding()); err == nil || !strings.Contains(err.Error(), "too long") || !strings.Contains(err.Error(), "-EncodedCommand") {
		t.Fatalf("validateShellCommand(long) = %v, want clear transport-length error", err)
	}
	if err := validateShellCommand(command, enc); err != nil {
		t.Fatalf("validateShellCommand(short) = %v", err)
	}
}

func TestPowerShellMultilineQuotesAndUnicode(t *testing.T) {
	root := t.TempDir()
	tl := New(root)
	cmd := "$value = '中文 \"double\" and ''single'''\n" +
		"Write-Output $value\n" +
		"Write-Output \"line two with \x60\"escaped quote\x60\"\"\n" +
		"Write-Output 'tail;with|pipes&ops'"
	out, err := callShell(t, tl, context.Background(), map[string]any{
		"description": "Run a multiline PowerShell command with quotes and Unicode",
		"command":     cmd,
	})
	if err != nil {
		t.Fatalf("multiline PowerShell command: %v", err)
	}
	for _, want := range []string{
		"exit_code: 0",
		"encoding: utf-8",
		"中文 \"double\" and 'single'",
		"line two with \"escaped quote\"",
		"tail;with|pipes&ops",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("multiline result missing %q:\n%s", want, out)
		}
	}
}

func TestPowerShellExitCodeSemantics(t *testing.T) {
	cases := []struct {
		name, cmd, want string
	}{
		{"exit N flushes prior output", "Write-Output 'before'; exit 7; Write-Output 'after'", "exit_code: 7"},
		{"last native command exit code", "cmd.exe /c \"exit 5\"", "exit_code: 5"},
		{"last native exit code survives later cmdlet", "cmd.exe /c \"exit 5\"; Write-Output 'after-native'", "exit_code: 5"},
		{"explicit LASTEXITCODE", "$global:LASTEXITCODE = 9", "exit_code: 9"},
		{"success", "Write-Output 'ok'", "exit_code: 0"},
		{"terminating error", "Write-Output 'before'; throw 'boom'", "exit_code: 1"},
		{"syntax error", "if (", "exit_code: 1"},
	}
	for _, tc := range cases {
		root := t.TempDir()
		out, err := callShell(t, New(root), context.Background(), map[string]any{
			"description": "Check PowerShell exit code: " + tc.name,
			"command":     tc.cmd,
		})
		if err != nil {
			t.Fatalf("%s returned Go error: %v", tc.name, err)
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s result missing %q:\n%s", tc.name, tc.want, out)
		}
		switch tc.name {
		case "exit N flushes prior output":
			if !strings.Contains(out, "before") || strings.Contains(out, "after") {
				t.Errorf("exit N result = %q, want only pre-exit output", out)
			}
		case "terminating error":
			if !strings.Contains(out, "before") || !strings.Contains(out, "PowerShell error: boom") {
				t.Errorf("terminating error result = %q, want partial stdout and plain error text", out)
			}
		case "syntax error":
			if !strings.Contains(out, "PowerShell error:") {
				t.Errorf("syntax error result = %q, want plain PowerShell error text", out)
			}
		}
	}
}

func TestPowerShellCmdletFailureReturnsNonZero(t *testing.T) {
	root := t.TempDir()
	out, err := callShell(t, New(root), context.Background(), map[string]any{
		"description": "Check a non-terminating PowerShell cmdlet failure exit code",
		"command":     "Get-Item -LiteralPath 'definitely-missing-file-xyz-12345'",
	})
	if err != nil {
		t.Fatalf("cmdlet failure returned Go error: %v", err)
	}
	if !strings.Contains(out, "exit_code: 1") {
		t.Fatalf("cmdlet failure result lacks exit_code: 1:\n%s", out)
	}
}

func childTreeCommand() string {
	return "& powershell.exe -NoLogo -NoProfile -NonInteractive -Command \"Set-Content -LiteralPath 'child-ready.flag' -Value ready; Start-Sleep -Seconds 4; Set-Content -LiteralPath 'child-marker.txt' -Value late\"; Start-Sleep -Seconds 30"
}

// waitForFile polls for path up to timeout.
func waitForFile(path string, timeout time.Duration) (os.FileInfo, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(path); err == nil {
			return info, true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil, false
}

// TestPowerShellTimeoutKillsProcessTree verifies that timeout kills not only
// the outer powershell.exe but also a nested child PowerShell that would write
// child-marker.txt four seconds after creating child-ready.flag.
func TestPowerShellTimeoutKillsProcessTree(t *testing.T) {
	root := t.TempDir()
	out, err := callShell(t, New(root), context.Background(), map[string]any{
		"description":     "Timeout a PowerShell process tree with a child process",
		"command":         childTreeCommand(),
		"timeout_seconds": 4,
	})
	if err != nil {
		t.Fatalf("timeout returned Go error: %v", err)
	}
	if !strings.Contains(out, "timed_out: true") || !strings.Contains(out, "exit_code: -1") {
		t.Fatalf("timeout result = %q", out)
	}
	readyInfo, ok := waitForFile(filepath.Join(root, "child-ready.flag"), 500*time.Millisecond)
	if !ok {
		t.Fatalf("nested child PowerShell never wrote child-ready.flag before the timeout; output:\n%s", out)
	}
	deadline := readyInfo.ModTime().Add(4*time.Second + 1500*time.Millisecond)
	if d := time.Until(deadline); d > 0 {
		time.Sleep(d)
	}
	if _, err := os.Stat(filepath.Join(root, "child-marker.txt")); err == nil {
		t.Fatal("the nested PowerShell child survived the timeout and wrote child-marker.txt")
	}
}

// TestPowerShellCancelKillsProcessTree verifies parent-context cancellation
// terminates the whole PowerShell job tree as well.
func TestPowerShellCancelKillsProcessTree(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	readyPath := filepath.Join(root, "child-ready.flag")
	go func() {
		if _, ok := waitForFile(readyPath, 20*time.Second); ok {
			cancel()
		}
	}()
	started := time.Now()
	out, err := callShell(t, New(root), ctx, map[string]any{
		"description": "Cancel a PowerShell process tree with a child process",
		"command":     childTreeCommand(),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled shell = %q, %v; want context.Canceled", out, err)
	}
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("cancel took %s, want far less than the 30s sleep", elapsed)
	}
	readyInfo, ok := waitForFile(readyPath, 2*time.Second)
	if !ok {
		t.Fatal("nested child PowerShell never wrote child-ready.flag before cancellation")
	}
	deadline := readyInfo.ModTime().Add(4*time.Second + 1500*time.Millisecond)
	if d := time.Until(deadline); d > 0 {
		time.Sleep(d)
	}
	if _, err := os.Stat(filepath.Join(root, "child-marker.txt")); err == nil {
		t.Fatal("the nested PowerShell child survived cancellation and wrote child-marker.txt")
	}
}
