//go:build linux

package clientcli

import (
	"os"

	"golang.org/x/sys/unix"
)

type terminalSession struct {
	in, out *os.File
	old     unix.Termios
	fd      int
	closed  bool
}

func isConsoleFile(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

// openTerminal puts the terminal into raw mode (cfmakeraw-like settings) so
// that key bytes arrive immediately and Ctrl+C is delivered to our state
// machine instead of raising SIGINT.
func openTerminal(in, out *os.File) (*terminalSession, error) {
	fd := int(in.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return nil, err
	}
	t := &terminalSession{in: in, out: out, old: *old, fd: fd}
	if _, err := out.WriteString(screenEnter); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

func (t *terminalSession) Close() {
	if t == nil || t.closed {
		return
	}
	t.closed = true
	_, _ = t.out.WriteString(screenLeave)
	_ = unix.IoctlSetTermios(t.fd, unix.TCSETS, &t.old)
}

func terminalSize(out *os.File) (int, int, error) {
	ws, err := unix.IoctlGetWinsize(int(out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	w, h := int(ws.Col), int(ws.Row)
	if w <= 0 || h <= 0 {
		return 80, 24, nil
	}
	return w, h, nil
}
