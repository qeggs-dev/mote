package clientcli

import (
	"strings"
	"testing"
)

func TestDisplayWidthAndWrap(t *testing.T) {
	if got := displayWidth("A中B"); got != 4 {
		t.Fatalf("displayWidth = %d, want 4", got)
	}
	if runeCellWidth('─') != 1 || runeCellWidth('…') != 1 || runeCellWidth('❯') != 1 || runeCellWidth('●') != 1 {
		t.Fatalf("unexpected widths for box/prompt glyphs")
	}
	if runeCellWidth('中') != 2 || runeCellWidth('🙂') != 2 {
		t.Fatalf("wide runes should be 2 cells")
	}
	if runeCellWidth('\t') != 4 {
		t.Fatalf("tab should expand to 4 cells for wrapping")
	}
	cases := []struct {
		in    string
		width int
		want  []string
	}{
		{"", 4, []string{""}},
		{"abcdef", 4, []string{"abcd", "ef"}},
		{"中文中文", 4, []string{"中文", "中文"}},
		{"a中b", 4, []string{"a中b"}},
		{"a中b中", 4, []string{"a中b", "中"}},
		{"abcd", 4, []string{"abcd"}},
	}
	for _, tc := range cases {
		got := wrapDisplay(tc.in, tc.width)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("wrapDisplay(%q,%d) = %q, want %q", tc.in, tc.width, got, tc.want)
		}
	}
	if got := truncateDisplay("abcdef", 4); got != "abc…" {
		t.Errorf("truncateDisplay = %q", got)
	}
	if got := truncateDisplay("中文字", 5); displayWidth(got) > 5 {
		t.Errorf("truncateDisplay exceeded width: %q (%d)", got, displayWidth(got))
	}
}

func TestSanitizeDisplayLine(t *testing.T) {
	got := sanitizeDisplayLine("a\x1b[31mb\tc\r")
	if strings.ContainsRune(got, '\x1b') || strings.ContainsAny(got, "\r\n") {
		t.Fatalf("control bytes survived: %q", got)
	}
	if !strings.Contains(got, "    ") {
		t.Fatalf("tab was not expanded: %q", got)
	}
}

func TestEditBufferMultilineEditing(t *testing.T) {
	b := editBufferFromString("abc\r\ndef")
	if b.String() != "abc\ndef" || b.pos != 7 {
		t.Fatalf("fromString = %q pos=%d", b.String(), b.pos)
	}
	b.pos = 3
	b.insertRune('\n')
	if b.String() != "abc\n\ndef" || b.pos != 4 {
		t.Fatalf("after newline = %q pos=%d", b.String(), b.pos)
	}
	if !b.backspace() || b.String() != "abc\ndef" || b.pos != 3 {
		t.Fatalf("backspace = %q pos=%d", b.String(), b.pos)
	}
	if !b.deleteForward() || b.String() != "abcdef" || b.pos != 3 {
		t.Fatalf("deleteForward = %q pos=%d", b.String(), b.pos)
	}
	b.insertText("X\nY")
	if b.String() != "abcX\nYdef" || b.pos != 6 {
		t.Fatalf("insertText = %q pos=%d", b.String(), b.pos)
	}
	b.pos = 0
	b.backspace()
	if b.String() != "abcX\nYdef" || b.pos != 0 {
		t.Fatal("backspace at start changed text")
	}
	b.pos = len(b.text)
	b.deleteForward()
	if b.pos != len(b.text) {
		t.Fatal("deleteForward at EOF moved cursor")
	}
}

func TestEditBufferLineNavigationAndDeletion(t *testing.T) {
	b := editBufferFromString("  hello world\nsecond line")
	b.pos = 2
	b.end()
	if b.pos != 13 {
		t.Fatalf("end = %d, want 13", b.pos)
	}
	b.home()
	if b.pos != 0 {
		t.Fatalf("home = %d", b.pos)
	}
	b.firstNonBlank()
	if b.pos != 2 {
		t.Fatalf("firstNonBlank = %d", b.pos)
	}
	b.pos = 16
	if line, total := b.lineNumber(); line != 2 || total != 2 {
		t.Fatalf("lineNumber = %d/%d", line, total)
	}
	if col := b.col(); col != 3 {
		t.Fatalf("col = %d, want 3", col)
	}

	k := editBufferFromString("hello world")
	k.pos = 5
	if got := k.deleteToLineEnd(); got != " world" || k.String() != "hello" || k.pos != 5 {
		t.Fatalf("Ctrl+K = %q text=%q pos=%d", got, k.String(), k.pos)
	}
	k.pos = len(k.text)
	if got := k.deleteToLineStart(); got != "hello" || k.String() != "" || k.pos != 0 {
		t.Fatalf("Ctrl+U = %q text=%q pos=%d", got, k.String(), k.pos)
	}

	m := editBufferFromString("line one\nline two")
	m.pos = len(m.text)
	if got := m.deleteToLineStart(); got != "line two" || m.String() != "line one\n" || m.pos != 9 {
		t.Fatalf("Ctrl+U first = %q text=%q pos=%d", got, m.String(), m.pos)
	}
	if got := m.deleteToLineStart(); got != "line one\n" || m.String() != "" || m.pos != 0 {
		t.Fatalf("Ctrl+U repeat = %q text=%q pos=%d", got, m.String(), m.pos)
	}

	w := editBufferFromString("one two src/utils/foo.ts")
	w.pos = len(w.text)
	if got := w.deleteWordBack(); got != "src/utils/foo.ts" || w.String() != "one two " {
		t.Fatalf("Ctrl+W punctuation = %q text=%q", got, w.String())
	}
	w.deleteWordBack()
	w.deleteWordBack()
	if w.String() != "" {
		t.Fatalf("Ctrl+W remaining = %q", w.String())
	}

	f := editBufferFromString("hello world")
	f.pos = 5
	if got := f.deleteWordForward(); got != " world" || f.String() != "hello" {
		t.Fatalf("deleteWordForward = %q text=%q", got, f.String())
	}
}

func TestWordMotions(t *testing.T) {
	text := []rune("foo bar baz")
	if got := nextWord(text, 0); got != 4 {
		t.Errorf("nextWord(0) = %d", got)
	}
	if got := nextWord(text, 4); got != 8 {
		t.Errorf("nextWord(4) = %d", got)
	}
	if got := nextWord(text, 8); got != 11 {
		t.Errorf("nextWord(8) = %d", got)
	}
	if got := prevWord(text, 11); got != 8 {
		t.Errorf("prevWord(end) = %d", got)
	}
	if got := prevWord(text, 8); got != 4 {
		t.Errorf("prevWord(8) = %d", got)
	}
	if got := prevWord(text, 4); got != 0 {
		t.Errorf("prevWord(4) = %d", got)
	}
	if got := wordEnd(text, 0); got != 2 {
		t.Errorf("wordEnd(0) = %d", got)
	}
	if got := wordEnd(text, 2); got != 6 {
		t.Errorf("wordEnd(2) = %d", got)
	}
	if got := prevWord(text, 0); got != 0 {
		t.Errorf("prevWord(0) = %d", got)
	}
}

func TestPromptRowsWrapAndCursor(t *testing.T) {
	b := editBufferFromString("abcdefghij")
	rows := promptRows(&b, 10) // wrap width 9
	if len(rows) != 2 || rows[0] != (promptRow{0, 9}) || rows[1] != (promptRow{9, 10}) {
		t.Fatalf("rows = %+v", rows)
	}
	if idx := rowIndexForPos(rows, 9); idx != 1 {
		t.Fatalf("rowIndexForPos(9) = %d, want 1", idx)
	}
	if idx := rowIndexForPos(rows, 10); idx != 1 {
		t.Fatalf("rowIndexForPos(10) = %d, want 1", idx)
	}
	b.pos = 9
	if x := cursorX(&b, rows, rowIndexForPos(rows, 9)); x != 0 {
		t.Fatalf("cursorX at wrap boundary = %d, want 0", x)
	}
	b.pos = 8
	if x := cursorX(&b, rows, rowIndexForPos(rows, 8)); x != 8 {
		t.Fatalf("cursorX(8) = %d, want 8", x)
	}

	m := editBufferFromString("abc\ndef")
	rows = promptRows(&m, 20)
	if len(rows) != 2 || rows[0] != (promptRow{0, 3}) || rows[1] != (promptRow{4, 7}) {
		t.Fatalf("multiline rows = %+v", rows)
	}
	if idx := rowIndexForPos(rows, 3); idx != 0 {
		t.Fatalf("newline cursor row = %d, want 0", idx)
	}
	if idx := rowIndexForPos(rows, 4); idx != 1 {
		t.Fatalf("second line cursor row = %d, want 1", idx)
	}

	cjk := editBufferFromString("中中中")
	rows = promptRows(&cjk, 5) // wrap width 4
	if len(rows) != 2 || rows[0] != (promptRow{0, 2}) || rows[1] != (promptRow{2, 3}) {
		t.Fatalf("cjk rows = %+v", rows)
	}
	cjk.pos = 1
	if x := cursorX(&cjk, rows, rowIndexForPos(rows, 1)); x != 2 {
		t.Fatalf("cjk cursorX = %d, want 2", x)
	}

	e := editBufferFromString("")
	rows = promptRows(&e, 10)
	if len(rows) != 1 || rows[0] != (promptRow{0, 0}) {
		t.Fatalf("empty rows = %+v", rows)
	}
}

func TestMoveVisualPreservesGoalColumn(t *testing.T) {
	b := editBufferFromString("abcd\nxy\nlonger")
	rows := promptRows(&b, 20)
	b.pos = 4
	idx := rowIndexForPos(rows, b.pos)
	idx, goal, moved := moveVisual(&b, rows, idx, 1, -1)
	if !moved || idx != 1 || goal != 4 || b.pos != 7 {
		t.Fatalf("move down 1: idx=%d goal=%d pos=%d moved=%v", idx, goal, b.pos, moved)
	}
	idx, goal, moved = moveVisual(&b, rows, idx, 1, goal)
	if !moved || idx != 2 || goal != 4 || b.pos != 12 {
		t.Fatalf("move down 2: idx=%d goal=%d pos=%d moved=%v", idx, goal, b.pos, moved)
	}
	idx, goal, moved = moveVisual(&b, rows, idx, -1, goal)
	if !moved || idx != 1 || goal != 4 || b.pos != 7 {
		t.Fatalf("move up: idx=%d goal=%d pos=%d moved=%v", idx, goal, b.pos, moved)
	}
	if _, _, moved := moveVisual(&b, rows, 0, -1, -1); moved {
		t.Fatal("moveVisual moved above the first row")
	}
}
