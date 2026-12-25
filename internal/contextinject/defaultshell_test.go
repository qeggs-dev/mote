package contextinject

import (
	"strings"
	"testing"
)

func TestDefaultShell(t *testing.T) {
	win := DefaultShell("windows")
	for _, want := range []string{"powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand"} {
		if !strings.Contains(win, want) {
			t.Errorf("DefaultShell(windows) = %q, want %q", win, want)
		}
	}
	if strings.Contains(win, "cmd.exe") || strings.Contains(win, "/d /s /c") {
		t.Errorf("DefaultShell(windows) still mentions cmd.exe: %q", win)
	}
	for _, goos := range []string{"linux", "darwin", "freebsd", ""} {
		if got := DefaultShell(goos); got != "/bin/sh -c" {
			t.Errorf("DefaultShell(%q) = %q, want /bin/sh -c", goos, got)
		}
	}
}
