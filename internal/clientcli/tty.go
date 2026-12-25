package clientcli

import (
	"io"
	"os"
)

// Mouse reporting for the interactive TUI only: DECSET 1000 (normal tracking,
// which includes wheel presses), 1002 (button-event tracking, needed so a drag
// with the left button held is reported) plus SGR 1006 (modern
// coordinate/button encoding). The trio is enabled after entering the
// alternate screen and disabled in reverse order before leaving it; classic
// line mode and ANSI mode never write these sequences.
const (
	mouseTrackingEnter = "\x1b[?1000h\x1b[?1002h\x1b[?1006h"
	mouseTrackingLeave = "\x1b[?1006l\x1b[?1002l\x1b[?1000l"
)

// ANSI sequences used when entering and leaving the full-screen prompt.
const (
	screenEnter = "\x1b[?1049h\x1b[?2004h" + mouseTrackingEnter + "\x1b[2J\x1b[H\x1b[?25l"
	screenLeave = mouseTrackingLeave + "\x1b[?2004l\x1b[0m\x1b[?25h\x1b[?1049l"
)

// isInteractiveTTY reports whether both sides of the CLI are real console /
// terminal handles. Pipes, files and tests keep the classic line-mode path.
// It is a variable so tests can simulate an interactive terminal.
var isInteractiveTTY = func(in io.Reader, out io.Writer) bool {
	inf, ok := in.(*os.File)
	if !ok {
		return false
	}
	outf, ok := out.(*os.File)
	if !ok {
		return false
	}
	return isConsoleFile(inf) && isConsoleFile(outf)
}
