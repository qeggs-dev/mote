package clientcli

import (
	"strings"
	"testing"
)

func TestHelpPanelLayoutAndScrollKeys(t *testing.T) {
	for _, width := range []int{79, 56, 40} {
		lines := buildHelpLines(width)
		for i, l := range lines {
			if displayWidth(l.plain) > width {
				t.Errorf("width %d line %d exceeds width %d: %q", width, i, displayWidth(l.plain), l.plain)
			}
		}
	}
	wide := buildHelpLines(79)
	if len(wide) <= 20 {
		t.Fatalf("expected help to need scrolling at 80x24, got %d lines", len(wide))
	}
	seenCommand := false
	for _, l := range wide {
		if strings.HasPrefix(l.plain, "  Enter ") {
			seenCommand = true
		}
	}
	if !seenCommand {
		t.Fatal("aligned key column missing Enter row")
	}

	u := testUI(80, 24)
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if !u.showHelp || u.helpScroll != 0 {
		t.Fatalf("open help: show=%v scroll=%d", u.showHelp, u.helpScroll)
	}
	frame := stripANSI(u.renderFrame())
	if !strings.Contains(frame, "帮助 1–20/") {
		t.Fatalf("initial help hint missing range:\n%s", frame)
	}
	u.handleKey(keyEvent{kind: keyPageDown})
	if u.helpScroll <= 0 {
		t.Fatal("PageDown did not scroll help")
	}
	before := u.helpScroll
	u.handleKey(keyEvent{kind: keyRune, r: 'k'})
	if u.helpScroll != before-1 {
		t.Fatalf("k did not scroll up one: before=%d after=%d", before, u.helpScroll)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'G'})
	u.handleKey(keyEvent{kind: keyDown})
	if u.helpScroll != len(buildHelpLinesLang(u.lang, innerWidth(u.width)))-u.layout().logRows {
		t.Fatalf("scroll not clamped to bottom: %d", u.helpScroll)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'g'})
	if u.helpScroll != 0 {
		t.Fatal("g did not jump to top of help")
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'x'})
	if u.showHelp {
		t.Fatal("non-scroll key should close help")
	}
	if u.buf.String() != "" {
		t.Fatalf("closing help leaked key into buffer: %q", u.buf.String())
	}
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if u.helpScroll != 0 {
		t.Fatalf("reopened help should start at top, scroll=%d", u.helpScroll)
	}
}
