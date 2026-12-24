package clientcli

import (
	"strings"
	"unicode"
)

// runeCellWidth reports how many terminal cells r occupies. It covers the
// common wide East Asian and emoji ranges without pulling in a width table
// dependency.
func runeCellWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r == '\t':
		return 4
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r):
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f ||
		r == 0x2329 || r == 0x232a ||
		(r >= 0x231a && r <= 0x231b) ||
		(r >= 0x23e9 && r <= 0x23ec) || r == 0x23f0 || r == 0x23f3 ||
		(r >= 0x25fd && r <= 0x25fe) ||
		(r >= 0x2614 && r <= 0x2615) || (r >= 0x2648 && r <= 0x2653) ||
		r == 0x267f || r == 0x2693 || r == 0x26a1 || (r >= 0x26aa && r <= 0x26ab) ||
		(r >= 0x26bd && r <= 0x26be) || (r >= 0x26c4 && r <= 0x26c5) ||
		r == 0x26ce || r == 0x26d4 || r == 0x26ea || (r >= 0x26f2 && r <= 0x26f3) ||
		r == 0x26f5 || r == 0x26fa || r == 0x26fd || r == 0x2705 ||
		(r >= 0x270a && r <= 0x270b) || r == 0x2728 || r == 0x274c || r == 0x274e ||
		(r >= 0x2753 && r <= 0x2755) || r == 0x2757 || (r >= 0x2795 && r <= 0x2797) ||
		r == 0x27b0 || r == 0x27bf || (r >= 0x2b1b && r <= 0x2b1c) || r == 0x2b50 || r == 0x2b55 ||
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1f64f) ||
		(r >= 0x1f680 && r <= 0x1f6ff) ||
		(r >= 0x1f900 && r <= 0x1f9ff) ||
		(r >= 0x1fa70 && r <= 0x1faff) ||
		(r >= 0x20000 && r <= 0x3fffd))
}

// displayWidth returns the number of terminal cells occupied by s.
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeCellWidth(r)
	}
	return w
}

// truncateDisplay cuts s to at most max cells, appending an ellipsis when
// something was removed.
func truncateDisplay(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if displayWidth(s) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	limit := max - 1
	var b strings.Builder
	w := 0
	for _, r := range s {
		cw := runeCellWidth(r)
		if w+cw > limit {
			break
		}
		b.WriteRune(r)
		w += cw
	}
	b.WriteRune('…')
	return b.String()
}

// sanitizeDisplayLine turns untrusted output (tool results, model text,
// command output) into a single safe display line: tabs expand, newlines become
// spaces and control bytes such as ESC are neutralised.
func sanitizeDisplayLine(s string) string {
	s = strings.TrimSuffix(s, "\r")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r == '\n' || r == '\r':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// C0, DEL and C1 controls (including the single-byte CSI 0x9b) are
			// never passed through to the terminal.
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// wrapDisplay breaks s into lines of at most width cells. Wide characters are
// never split, and a single wide character may exceed a width of one.
func wrapDisplay(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	var lines []string
	var cur []rune
	w := 0
	flush := func() {
		lines = append(lines, string(cur))
		cur = cur[:0]
		w = 0
	}
	for _, r := range s {
		cw := runeCellWidth(r)
		if w > 0 && w+cw > width {
			flush()
		}
		cur = append(cur, r)
		w += cw
		if w >= width {
			flush()
		}
	}
	if len(cur) > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}
