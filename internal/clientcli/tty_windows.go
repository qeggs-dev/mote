//go:build windows

package clientcli

import (
	"os"

	"golang.org/x/sys/windows"
)

type terminalSession struct {
	in, out       *os.File
	oldIn, oldOut uint32
	closed        bool
}

func isConsoleFile(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

// openTerminal switches the console to raw-style input and enables virtual
// terminal processing/input so ANSI sequences and CSI-u keys work. On any
// failure it restores whatever mode it already changed.
func openTerminal(in, out *os.File) (*terminalSession, error) {
	ih := windows.Handle(in.Fd())
	oh := windows.Handle(out.Fd())
	var oldIn, oldOut uint32
	if err := windows.GetConsoleMode(ih, &oldIn); err != nil {
		return nil, err
	}
	if err := windows.GetConsoleMode(oh, &oldOut); err != nil {
		return nil, err
	}
	newIn := oldIn &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)
	if newIn&windows.ENABLE_EXTENDED_FLAGS != 0 {
		newIn = (newIn &^ windows.ENABLE_QUICK_EDIT_MODE) | windows.ENABLE_EXTENDED_FLAGS
	}
	newIn |= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
	if err := windows.SetConsoleMode(ih, newIn); err != nil {
		return nil, err
	}
	newOut := oldOut | windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.ENABLE_PROCESSED_OUTPUT
	if err := windows.SetConsoleMode(oh, newOut); err != nil {
		_ = windows.SetConsoleMode(ih, oldIn)
		return nil, err
	}
	t := &terminalSession{in: in, out: out, oldIn: oldIn, oldOut: oldOut}
	if _, err := out.WriteString(screenEnter); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

// Close restores the console modes and the main screen. It is idempotent and
// is called from a defer by the interactive loop.
func (t *terminalSession) Close() {
	if t == nil || t.closed {
		return
	}
	t.closed = true
	_, _ = t.out.WriteString(screenLeave)
	_ = windows.SetConsoleMode(windows.Handle(t.in.Fd()), t.oldIn)
	_ = windows.SetConsoleMode(windows.Handle(t.out.Fd()), t.oldOut)
}

func terminalSize(out *os.File) (int, int, error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(out.Fd()), &info); err != nil {
		return 0, 0, err
	}
	w := int(info.Window.Right-info.Window.Left) + 1
	h := int(info.Window.Bottom-info.Window.Top) + 1
	if w <= 0 {
		w = int(info.Size.X)
	}
	if h <= 0 {
		h = int(info.Size.Y)
	}
	if w <= 0 || h <= 0 {
		return 80, 24, nil
	}
	return w, h, nil
}
