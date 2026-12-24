//go:build !windows && !linux

package clientcli

import (
	"errors"
	"os"
)

// This fallback keeps odd platforms buildable; the interactive editor is only
// implemented for Windows and Linux and they fall back to line mode elsewhere.
type terminalSession struct {
	in, out *os.File
	closed  bool
}

func isConsoleFile(f *os.File) bool { return false }

func openTerminal(in, out *os.File) (*terminalSession, error) {
	return nil, errors.New("interactive terminal mode is not supported on this platform")
}

func (t *terminalSession) Close() {}

func terminalSize(out *os.File) (int, int, error) {
	return 80, 24, nil
}
