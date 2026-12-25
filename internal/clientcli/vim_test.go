package clientcli

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// testUI builds the legacy test UI with the Simplified Chinese catalog pinned,
// because the historical expectations were written against the old Chinese
// default. Production defaults to English; see i18n_test.go for English/default
// coverage.
func testUI(w, h int) *vimUI {
	log := &logView{}
	log.append("welcome", logPlain)
	u := newVimUI(w, h, log)
	u.setLanguage("zh-CN")
	return u
}

func feedText(u *vimUI, s string) {
	for _, r := range s {
		u.handleKey(keyEvent{kind: keyRune, r: r})
	}
}

func pressKey(u *vimUI, kind keyKind) cliEffect {
	return u.handleKey(keyEvent{kind: kind})
}

func pressCtrl(u *vimUI, r rune) cliEffect {
	return u.handleKey(keyEvent{kind: keyCtrl, r: r})
}

func submitText(u *vimUI, s string) cliEffect {
	feedText(u, s)
	return pressKey(u, keyEnter)
}

func logContains(u *vimUI, sub string) bool {
	for _, b := range u.log.blocks {
		if strings.Contains(b.text, sub) {
			return true
		}
	}
	return false
}

func TestInsertDefaultAndRouting(t *testing.T) {
	u := testUI(80, 24)
	if u.mode != modeInsert {
		t.Fatalf("default mode = %v, want INSERT", u.mode)
	}

	eff := submitText(u, "hello world")
	if eff.kind != effectChat || eff.text != "hello world" {
		t.Fatalf("chat effect = %+v", eff)
	}
	if u.buf.String() != "" {
		t.Fatalf("buffer not cleared after submit: %q", u.buf.String())
	}
	if len(u.hist) != 1 || u.hist[0] != "hello world" {
		t.Fatalf("history = %q", u.hist)
	}
	if !logContains(u, "❯ hello world") {
		t.Fatal("submitted prompt was not echoed into the transcript")
	}

	eff = submitText(u, "/status")
	if eff.kind != effectCommand || eff.text != "/status" {
		t.Fatalf("/status effect = %+v", eff)
	}
	eff = submitText(u, "  /help  ")
	if eff.kind != effectCommand || eff.text != "/help" {
		t.Fatalf("padded /help effect = %+v", eff)
	}

	eff = submitText(u, "see /status here")
	if eff.kind != effectChat || eff.text != "see /status here" {
		t.Fatalf("mid-text slash must stay chat: %+v", eff)
	}
	eff = submitText(u, "hello\n/status")
	if eff.kind != effectChat || eff.text != "hello\n/status" {
		t.Fatalf("multiline text starting plain must be chat: %+v", eff)
	}

	// A bare slash is not submitted; it is a prompt to finish the command.
	eff = submitText(u, "/")
	if eff.kind != effectNone {
		t.Fatalf("bare slash produced %+v", eff)
	}
	if u.buf.String() != "/" {
		t.Fatalf("bare slash should stay in the prompt: %q", u.buf.String())
	}

	// Blank input never submits or pollutes history.
	u.buf = newEditBuffer()
	n := len(u.hist)
	eff = submitText(u, "   ")
	if eff.kind != effectNone || len(u.hist) != n {
		t.Fatalf("blank prompt: eff=%+v hist=%q", eff, u.hist)
	}
}

func TestMultilineInputShortcuts(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "first")
	pressKey(u, keyNewline)
	feedText(u, "second")
	if got := u.buf.String(); got != "first\nsecond" {
		t.Fatalf("Ctrl+J/newline buffer = %q", got)
	}
	eff := pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "first\nsecond" {
		t.Fatalf("multiline submit = %+v", eff)
	}

	u = testUI(80, 24)
	feedText(u, "a\\")
	eff = pressKey(u, keyEnter)
	if eff.kind != effectNone {
		t.Fatalf("backslash+Enter submitted instead of newline: %+v", eff)
	}
	if got := u.buf.String(); got != "a\n" {
		t.Fatalf("backslash+Enter buffer = %q", got)
	}
	feedText(u, "b")
	eff = pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "a\nb" {
		t.Fatalf("after backslash newline submit = %+v", eff)
	}
}

func TestInsertEditingShortcuts(t *testing.T) {
	u := testUI(80, 24)
	u.buf = editBufferFromString("hello world")
	u.buf.pos = 5
	pressCtrl(u, 'k')
	if u.buf.String() != "hello" || u.killRing != " world" {
		t.Fatalf("Ctrl+K: buf=%q kill=%q", u.buf.String(), u.killRing)
	}
	pressCtrl(u, 'y')
	if u.buf.String() != "hello world" || u.buf.pos != 11 {
		t.Fatalf("Ctrl+Y: buf=%q pos=%d", u.buf.String(), u.buf.pos)
	}
	pressCtrl(u, 'w')
	if u.buf.String() != "hello " || u.killRing != "world" {
		t.Fatalf("Ctrl+W after yank = %q kill=%q", u.buf.String(), u.killRing)
	}
	pressCtrl(u, 'u')
	if u.buf.String() != "" || u.killRing != "hello " {
		t.Fatalf("Ctrl+U = %q kill=%q", u.buf.String(), u.killRing)
	}
	pressCtrl(u, 'y')
	if u.buf.String() != "hello " {
		t.Fatalf("Ctrl+Y after Ctrl+U = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("abc\ndef")
	u.buf.pos = 0
	pressKey(u, keyEnd)
	if u.buf.pos != 3 {
		t.Fatalf("End = %d, want 3", u.buf.pos)
	}
	pressCtrl(u, 'e')
	if u.buf.pos != 3 {
		t.Fatalf("Ctrl+E = %d, want 3", u.buf.pos)
	}
	pressKey(u, keyHome)
	if u.buf.pos != 0 {
		t.Fatalf("Home = %d", u.buf.pos)
	}
	pressCtrl(u, 'a')
	if u.buf.pos != 0 {
		t.Fatalf("Ctrl+A = %d", u.buf.pos)
	}
	pressKey(u, keyDown)
	if u.buf.pos != 4 {
		t.Fatalf("Down across lines = %d, want 4", u.buf.pos)
	}
	pressKey(u, keyEnd)
	if u.buf.pos != 7 {
		t.Fatalf("End on line 2 = %d", u.buf.pos)
	}
	pressKey(u, keyLeft)
	if u.buf.pos != 6 {
		t.Fatalf("Left = %d", u.buf.pos)
	}
	pressKey(u, keyRight)
	if u.buf.pos != 7 {
		t.Fatalf("Right = %d", u.buf.pos)
	}
	pressKey(u, keyRight)
	if u.buf.pos != 7 {
		t.Fatalf("Right at EOF moved to %d", u.buf.pos)
	}

	// Backspace at the start of a line joins it with the previous line.
	u.buf = editBufferFromString("ab\ncd")
	u.buf.pos = 3
	pressKey(u, keyBackspace)
	if u.buf.String() != "abcd" || u.buf.pos != 2 {
		t.Fatalf("Backspace join: %q pos=%d", u.buf.String(), u.buf.pos)
	}
	// Delete at EOL joins the next line.
	u.buf = editBufferFromString("ab\ncd")
	u.buf.pos = 2
	pressKey(u, keyDelete)
	if u.buf.String() != "abcd" || u.buf.pos != 2 {
		t.Fatalf("Delete join: %q pos=%d", u.buf.String(), u.buf.pos)
	}

	u.buf = editBufferFromString("src/utils/foo.ts")
	u.buf.pos = len(u.buf.text)
	pressCtrl(u, 'w')
	if u.buf.String() != "" {
		t.Fatalf("Ctrl+W did not remove the whole punctuated token: %q", u.buf.String())
	}

	u.buf = editBufferFromString("line one\nline two")
	u.buf.pos = len(u.buf.text)
	pressCtrl(u, 'u')
	if u.buf.String() != "line one\n" || u.buf.pos != 9 {
		t.Fatalf("Ctrl+U first = %q pos=%d", u.buf.String(), u.buf.pos)
	}
	pressCtrl(u, 'u')
	if u.buf.String() != "" {
		t.Fatalf("Ctrl+U repeat = %q", u.buf.String())
	}

	u.buf = editBufferFromString("abcdef")
	u.buf.pos = 2
	pressCtrl(u, 'k')
	if u.buf.String() != "ab" || u.killRing != "cdef" {
		t.Fatalf("Ctrl+K middle: %q kill=%q", u.buf.String(), u.killRing)
	}
}

func TestVimModeSwitchAndInsertCommands(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "hello")
	pressKey(u, keyEsc)
	if u.mode != modeNormal {
		t.Fatalf("Esc did not enter NORMAL")
	}
	if u.buf.pos != 4 {
		t.Fatalf("Esc cursor = %d, want 4", u.buf.pos)
	}
	feedText(u, "x")
	if u.buf.String() != "hell" || u.buf.pos != 4 {
		t.Fatalf("x = %q pos=%d", u.buf.String(), u.buf.pos)
	}
	feedText(u, "0")
	if u.buf.pos != 0 {
		t.Fatalf("0 = %d", u.buf.pos)
	}
	feedText(u, "i")
	if u.mode != modeInsert || u.buf.pos != 0 {
		t.Fatalf("i: mode=%v pos=%d", u.mode, u.buf.pos)
	}
	feedText(u, "X")
	if u.buf.String() != "Xhell" {
		t.Fatalf("i insert = %q", u.buf.String())
	}
	pressKey(u, keyEsc)
	feedText(u, "A")
	feedText(u, "!")
	if u.buf.String() != "Xhell!" || u.mode != modeInsert {
		t.Fatalf("A append = %q mode=%v", u.buf.String(), u.mode)
	}
	pressKey(u, keyEsc)
	feedText(u, "0")
	feedText(u, "a")
	feedText(u, "Y")
	if u.buf.String() != "XYhell!" {
		t.Fatalf("a insert after = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("  abc")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "I")
	feedText(u, "X")
	if u.buf.String() != "  Xabc" {
		t.Fatalf("I = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("ab\ncd")
	u.buf.pos = 1
	u.mode = modeNormal
	feedText(u, "o")
	if u.mode != modeInsert || u.buf.String() != "ab\n\ncd" {
		t.Fatalf("o: %v %q", u.mode, u.buf.String())
	}
	feedText(u, "X")
	if u.buf.String() != "ab\nX\ncd" {
		t.Fatalf("o insert = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("ab\ncd")
	u.buf.pos = 3
	u.mode = modeNormal
	feedText(u, "O")
	feedText(u, "X")
	if u.buf.String() != "ab\nX\ncd" {
		t.Fatalf("O insert = %q", u.buf.String())
	}

	// Enter in NORMAL still submits; Shift+Enter/Ctrl+J opens a new line in INSERT.
	u = testUI(80, 24)
	feedText(u, "hi")
	pressKey(u, keyEsc)
	eff := pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "hi" {
		t.Fatalf("normal Enter submit = %+v", eff)
	}
	u = testUI(80, 24)
	feedText(u, "hi")
	pressKey(u, keyEsc)
	pressKey(u, keyNewline)
	if u.mode != modeInsert || u.buf.String() != "h\ni" {
		t.Fatalf("normal Ctrl+J = mode %v buf %q", u.mode, u.buf.String())
	}
}

func TestNormalEditingOperators(t *testing.T) {
	u := testUI(80, 24)
	u.buf = editBufferFromString("one\ntwo\nthree")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "yy")
	if u.yankLine != "one" || !u.hasYank {
		t.Fatalf("yy = yankLine %q hasYank=%v", u.yankLine, u.hasYank)
	}
	feedText(u, "G")
	if u.buf.pos != 8 {
		t.Fatalf("G = %d, want 8", u.buf.pos)
	}
	feedText(u, "p")
	if u.buf.String() != "one\ntwo\nthree\none" || u.buf.pos != 14 {
		t.Fatalf("p = %q pos=%d", u.buf.String(), u.buf.pos)
	}
	feedText(u, "dd")
	if u.buf.String() != "one\ntwo\nthree" {
		t.Fatalf("dd = %q", u.buf.String())
	}
	feedText(u, "u")
	if u.buf.String() != "one\ntwo\nthree\none" {
		t.Fatalf("undo dd = %q", u.buf.String())
	}
	feedText(u, "u")
	if u.buf.String() != "one\ntwo\nthree" || u.buf.pos != 8 {
		t.Fatalf("undo p = %q pos=%d", u.buf.String(), u.buf.pos)
	}

	// dw and undo.
	u = testUI(80, 24)
	u.buf = editBufferFromString("alpha beta gamma")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "dw")
	if u.buf.String() != " beta gamma" {
		t.Fatalf("dw = %q", u.buf.String())
	}
	feedText(u, "u")
	if u.buf.String() != "alpha beta gamma" {
		t.Fatalf("undo dw = %q", u.buf.String())
	}

	// D, C, s, r, J, x, X.
	u = testUI(80, 24)
	u.buf = editBufferFromString("hello world")
	u.buf.pos = 5
	u.mode = modeNormal
	feedText(u, "D")
	if u.buf.String() != "hello" || u.killRing != " world" {
		t.Fatalf("D = %q kill=%q", u.buf.String(), u.killRing)
	}
	feedText(u, "u")
	if u.buf.String() != "hello world" || u.buf.pos != 5 {
		t.Fatalf("undo D = %q pos=%d", u.buf.String(), u.buf.pos)
	}
	feedText(u, "C")
	if u.mode != modeInsert || u.buf.String() != "hello" {
		t.Fatalf("C = mode %v buf %q", u.mode, u.buf.String())
	}
	feedText(u, "there")
	if u.buf.String() != "hellothere" {
		t.Fatalf("C insert = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("abc")
	u.buf.pos = 1
	u.mode = modeNormal
	feedText(u, "sX")
	if u.buf.String() != "aXc" {
		t.Fatalf("s = %q", u.buf.String())
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("abc")
	u.buf.pos = 1
	u.mode = modeNormal
	feedText(u, "rZ")
	if u.buf.String() != "aZc" || u.mode != modeNormal {
		t.Fatalf("r = %q mode=%v", u.buf.String(), u.mode)
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("ab\ncd")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "J")
	if u.buf.String() != "ab cd" || u.buf.pos != 2 {
		t.Fatalf("J = %q pos=%d", u.buf.String(), u.buf.pos)
	}

	u = testUI(80, 24)
	u.buf = editBufferFromString("abc")
	u.buf.pos = 1
	u.mode = modeNormal
	feedText(u, "x")
	if u.buf.String() != "ac" {
		t.Fatalf("x = %q", u.buf.String())
	}
	feedText(u, "X")
	if u.buf.String() != "c" {
		t.Fatalf("X = %q", u.buf.String())
	}

	// One insert session is one undo group.
	u = testUI(80, 24)
	u.buf = editBufferFromString("abc")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "iXY")
	pressKey(u, keyEsc)
	if u.buf.String() != "XYabc" {
		t.Fatalf("insert session = %q", u.buf.String())
	}
	feedText(u, "u")
	if u.buf.String() != "abc" {
		t.Fatalf("undo insert session = %q", u.buf.String())
	}

	// Word motions in NORMAL.
	u = testUI(80, 24)
	u.buf = editBufferFromString("foo bar baz")
	u.buf.pos = 0
	u.mode = modeNormal
	feedText(u, "w")
	if u.buf.pos != 4 {
		t.Fatalf("w = %d", u.buf.pos)
	}
	feedText(u, "e")
	if u.buf.pos != 6 {
		t.Fatalf("e = %d", u.buf.pos)
	}
	feedText(u, "b")
	if u.buf.pos != 4 {
		t.Fatalf("b = %d", u.buf.pos)
	}
	feedText(u, "gg")
	if u.buf.pos != 0 {
		t.Fatalf("gg = %d", u.buf.pos)
	}
	feedText(u, "$")
	if u.buf.pos != 11 {
		t.Fatalf("$ = %d", u.buf.pos)
	}
	feedText(u, "^")
	if u.buf.pos != 0 {
		t.Fatalf("^ = %d", u.buf.pos)
	}
}

func TestHistoryNavigationAndDraftRestore(t *testing.T) {
	u := testUI(80, 24)
	base := time.Unix(1000, 0)
	now := base
	u.now = func() time.Time { return now }

	submitText(u, "first")
	submitText(u, "second")
	submitText(u, "second")
	if len(u.hist) != 2 || u.hist[0] != "first" || u.hist[1] != "second" {
		t.Fatalf("history = %q", u.hist)
	}
	pressKey(u, keyUp)
	if u.buf.String() != "second" || u.histIdx != 1 {
		t.Fatalf("Up 1 = %q idx=%d", u.buf.String(), u.histIdx)
	}
	pressKey(u, keyUp)
	if u.buf.String() != "first" || u.histIdx != 0 {
		t.Fatalf("Up 2 = %q idx=%d", u.buf.String(), u.histIdx)
	}
	pressKey(u, keyUp)
	if u.buf.String() != "first" {
		t.Fatalf("Up at oldest changed buffer: %q", u.buf.String())
	}
	pressKey(u, keyDown)
	if u.buf.String() != "second" {
		t.Fatalf("Down 1 = %q", u.buf.String())
	}
	pressKey(u, keyDown)
	if u.buf.String() != "" || u.histIdx != -1 {
		t.Fatalf("Down to draft = %q idx=%d", u.buf.String(), u.histIdx)
	}

	feedText(u, "draft")
	pressKey(u, keyUp)
	if u.buf.String() != "second" {
		t.Fatalf("Up with draft = %q", u.buf.String())
	}
	pressKey(u, keyDown)
	if u.buf.String() != "draft" || u.histIdx != -1 {
		t.Fatalf("Down restored draft = %q idx=%d", u.buf.String(), u.histIdx)
	}

	// Ctrl+C clears the input and remembers it for Up.
	eff := pressCtrl(u, 'c')
	if eff.kind != effectNone || u.buf.String() != "" || u.clearedDraft != "draft" {
		t.Fatalf("Ctrl+C clear: eff=%+v buf=%q draft=%q", eff, u.buf.String(), u.clearedDraft)
	}
	pressKey(u, keyUp)
	if u.buf.String() != "draft" {
		t.Fatalf("Up did not recall cleared draft: %q", u.buf.String())
	}
	pressKey(u, keyUp)
	if u.buf.String() != "second" {
		t.Fatalf("Up after recalled draft = %q", u.buf.String())
	}

	// A second Ctrl+C within the window exits; another key resets the window.
	now = now.Add(400 * time.Millisecond)
	pressCtrl(u, 'c')
	eff = pressCtrl(u, 'c')
	if eff.kind != effectExit {
		t.Fatalf("double Ctrl+C did not exit: %+v", eff)
	}

	u = testUI(80, 24)
	now = base
	u.now = func() time.Time { return now }
	pressCtrl(u, 'c') // first press: hint only
	now = now.Add(500 * time.Millisecond)
	feedText(u, "a")  // resets double-press window
	pressCtrl(u, 'c') // clears the text, not exits
	if u.buf.String() != "" {
		t.Fatalf("Ctrl+C after typing did not clear: %q", u.buf.String())
	}
	now = now.Add(500 * time.Millisecond)
	eff = pressCtrl(u, 'c')
	if eff.kind != effectExit {
		t.Fatalf("consecutive Ctrl+C after clear did not exit: %+v", eff)
	}
}

func TestHistoryWithinMultilineInput(t *testing.T) {
	u := testUI(80, 24)
	submitText(u, "older")
	submitText(u, "line1\nline2")
	pressKey(u, keyUp)
	if u.buf.String() != "line1\nline2" {
		t.Fatalf("Up loaded %q", u.buf.String())
	}
	if u.buf.pos != len(u.buf.text) {
		t.Fatalf("history cursor = %d, want end", u.buf.pos)
	}
	// First Up after loading moves within the multiline prompt, not history.
	pressKey(u, keyUp)
	if u.buf.String() != "line1\nline2" {
		t.Fatalf("Up inside multiline replaced buffer: %q", u.buf.String())
	}
	pressKey(u, keyUp)
	if u.buf.String() != "older" {
		t.Fatalf("Up at top of multiline did not reach history: %q", u.buf.String())
	}
	pressKey(u, keyDown)
	pressKey(u, keyDown)
	if u.buf.String() != "" {
		t.Fatalf("Down at bottom of multiline did not return to the saved draft: %q", u.buf.String())
	}
}

func TestCtrlDDeletesThenDoublePressExits(t *testing.T) {
	u := testUI(80, 24)
	base := time.Unix(2000, 0)
	now := base
	u.now = func() time.Time { return now }
	feedText(u, "abc")
	u.buf.pos = 0
	pressCtrl(u, 'd')
	pressCtrl(u, 'd')
	pressCtrl(u, 'd')
	if u.buf.String() != "" {
		t.Fatalf("Ctrl+D deletes chars after cursor: %q", u.buf.String())
	}
	// lastCtrlD must have been cleared by the deletes: first Ctrl+D on empty
	// only shows the hint, the second within 800ms exits.
	eff := pressCtrl(u, 'd')
	if eff.kind != effectNone {
		t.Fatalf("first Ctrl+D on empty exited: %+v", eff)
	}
	now = now.Add(300 * time.Millisecond)
	eff = pressCtrl(u, 'd')
	if eff.kind != effectExit {
		t.Fatalf("second Ctrl+D did not exit: %+v", eff)
	}

	u = testUI(80, 24)
	now = base
	u.now = func() time.Time { return now }
	pressCtrl(u, 'd')
	now = now.Add(900 * time.Millisecond)
	eff = pressCtrl(u, 'd')
	if eff.kind != effectNone {
		t.Fatalf("Ctrl+D after 800ms exited early: %+v", eff)
	}
}

func TestSlashSuggestionsAndCompletion(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "/")
	if got := slashMatches("/"); len(got) != len(slashCommands) || len(got) < 8 {
		t.Fatalf("slashMatches(/) = %d entries", len(got))
	}
	if u.layout().sugVisible == 0 {
		t.Fatal("typing slash did not open suggestion rows")
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{"/status", "/help", "COMMAND"} {
		if !strings.Contains(plain, want) {
			t.Errorf("slash frame missing %q", want)
		}
	}
	feedText(u, "s")
	names := slashMatches("/s")
	if len(names) != 2 || names[0].name != "/status" || names[1].name != "/sessions" {
		t.Fatalf("slashMatches(/s) = %+v", names)
	}
	pressKey(u, keyTab)
	if u.buf.String() != "/status" {
		t.Fatalf("Tab 1 = %q", u.buf.String())
	}
	pressKey(u, keyTab)
	if u.buf.String() != "/sessions" {
		t.Fatalf("Tab 2 = %q", u.buf.String())
	}
	pressKey(u, keyTab)
	if u.buf.String() != "/status" {
		t.Fatalf("Tab 3 = %q", u.buf.String())
	}
	feedText(u, " ")
	if len(slashMatches(u.buf.String())) != 0 || u.layout().sugVisible != 0 {
		t.Fatal("suggestions should close once arguments begin")
	}
	eff := pressKey(u, keyEnter)
	if eff.kind != effectCommand || eff.text != "/status" {
		t.Fatalf("submitted completion = %+v", eff)
	}
	eff = submitText(u, "/s")
	if eff.kind != effectCommand || eff.text != "/s" {
		t.Fatalf("incomplete slash command should route to repl errors, got %+v", eff)
	}
	if len(slashMatches("/config set x")) != 0 {
		t.Fatal("arguments still produced slash suggestions")
	}
	for _, c := range slashCommands {
		if !strings.Contains(helpText, c.name) {
			t.Errorf("slashCommands entry %s missing from /help", c.name)
		}
	}
}

func TestQuestionMarkHelpPanelAndStash(t *testing.T) {
	u := testUI(80, 30)
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if !u.showHelp {
		t.Fatal("? on empty input did not open help")
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{"快捷键 Shortcuts", "Shift+Enter", "Ctrl+J", "NORMAL 模态"} {
		if !strings.Contains(plain, want) {
			t.Errorf("help panel missing %q", want)
		}
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'a'})
	if u.showHelp || u.buf.String() != "" {
		t.Fatalf("help key should only close the panel: show=%v buf=%q", u.showHelp, u.buf.String())
	}
	feedText(u, "hi")
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if u.showHelp || u.buf.String() != "hi?" {
		t.Fatalf("? with text should insert a rune: show=%v buf=%q", u.showHelp, u.buf.String())
	}

	u = testUI(80, 24)
	feedText(u, "abc")
	pressCtrl(u, 's')
	if u.buf.String() != "" || !u.hasStash {
		t.Fatalf("Ctrl+S stash: %q hasStash=%v", u.buf.String(), u.hasStash)
	}
	pressCtrl(u, 's')
	if u.buf.String() != "abc" || u.hasStash {
		t.Fatalf("Ctrl+S restore: %q hasStash=%v", u.buf.String(), u.hasStash)
	}
}

func TestBusyInterruptAndFinishChat(t *testing.T) {
	u := testUI(80, 24)
	cancelled := false
	u.busy = true
	u.activeSeq = 1
	u.cancelActive = func() { cancelled = true }
	u.pendingText = "hello"
	feedText(u, "ignored")
	if u.buf.String() != "" {
		t.Fatal("busy state accepted text input")
	}
	pressKey(u, keyEsc)
	if !cancelled || u.busy || u.activeSeq != 0 {
		t.Fatalf("Esc interrupt: cancelled=%v busy=%v seq=%d", cancelled, u.busy, u.activeSeq)
	}
	if !logContains(u, "已中断") {
		t.Fatal("interrupt notice missing from transcript")
	}
	if u.finishChat(chatResult{seq: 1, output: "stale"}) {
		t.Fatal("stale result applied after interrupt")
	}

	u = testUI(80, 24)
	u.busy = true
	u.activeSeq = 7
	u.pendingText = "hello"
	if u.finishChat(chatResult{seq: 6, output: "stale"}) {
		t.Fatal("stale seq accepted")
	}
	ok := u.finishChat(chatResult{seq: 7, current: "ses_1", output: "→ tool x\nanswer\n"})
	if !ok || u.busy || u.activeSeq != 0 {
		t.Fatalf("finishChat success: ok=%v busy=%v seq=%d", ok, u.busy, u.activeSeq)
	}
	if !logContains(u, "answer") || !logContains(u, "→ tool x") {
		t.Fatal("chat output missing from transcript")
	}

	u = testUI(80, 24)
	u.busy = true
	u.activeSeq = 3
	u.pendingText = "retry me"
	ok = u.finishChat(chatResult{seq: 3, output: "(new session s)\n", err: errors.New("boom")})
	if !ok || u.busy {
		t.Fatal("error result was not applied")
	}
	if !logContains(u, "error: boom") {
		t.Fatal("chat error missing from error area")
	}
	if u.buf.String() != "retry me" {
		t.Fatalf("failed prompt was not restored: %q", u.buf.String())
	}

	// Ctrl+C also interrupts a busy turn.
	u = testUI(80, 24)
	cancelled = false
	u.busy = true
	u.activeSeq = 1
	u.cancelActive = func() { cancelled = true }
	pressCtrl(u, 'c')
	if !cancelled || u.busy {
		t.Fatal("Ctrl+C did not interrupt the active chat")
	}
}

func TestLogViewSanitisesUntrustedOutput(t *testing.T) {
	l := &logView{}
	l.appendOutput("line\x1b[31mred\nsecond\n")
	for _, b := range l.blocks {
		if strings.ContainsRune(b.text, '\x1b') {
			t.Fatalf("raw ESC reached transcript: %q", b.text)
		}
	}
	lines := l.renderLines(10)
	if len(lines) < 3 {
		t.Fatalf("rendered lines = %d", len(lines))
	}
	for _, rl := range lines {
		if displayWidth(rl.text) > 10 {
			t.Errorf("rendered line wider than width: %q", rl.text)
		}
	}
}
