package clientcli

import (
	"io"
	"os"
)

// ANSI sequences used when entering and leaving the full-screen prompt.
const (
	screenEnter = "\x1b[?1049h\x1b[?2004h\x1b[2J\x1b[H\x1b[?25l"
	screenLeave = "\x1b[?2004l\x1b[0m\x1b[?25h\x1b[?1049l"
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
