package clientcli

import "testing"

func TestKeySourceBracketedPaste(t *testing.T) {
	in := "a\x1b[200~line1\nline2\x1b[201~b"
	got := collectKeys(t, in)
	if len(got) != 3 {
		t.Fatalf("got %d events: %+v", len(got), got)
	}
	if got[0].kind != keyRune || got[0].r != 'a' {
		t.Errorf("event 0 = %+v", got[0])
	}
	if got[1].kind != keyPaste || got[1].text != "line1\nline2" {
		t.Errorf("paste event = %+v", got[1])
	}
	if got[2].kind != keyRune || got[2].r != 'b' {
		t.Errorf("event 2 = %+v", got[2])
	}
}

func TestBracketedPasteKeepsNewlinesAndDoesNotSubmit(t *testing.T) {
	u := testUI(80, 24)
	eff := u.handleKey(keyEvent{kind: keyPaste, text: "one\r\ntwo\n"})
	if eff.kind != effectNone {
		t.Fatalf("paste produced effect %+v", eff)
	}
	if got := u.buf.String(); got != "one\ntwo\n" {
		t.Fatalf("pasted buffer = %q", got)
	}
	feedText(u, "x")
	if got := u.buf.String(); got != "one\ntwo\nx" {
		t.Fatalf("after paste typing = %q", got)
	}
	eff = pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "one\ntwo\nx" {
		t.Fatalf("submit after paste = %+v", eff)
	}

	// Control bytes in a paste are dropped rather than interpreted.
	u = testUI(80, 24)
	u.handleKey(keyEvent{kind: keyPaste, text: "a\x1b[31mb\x07c"})
	if got := u.buf.String(); got != "a[31mbc" {
		t.Fatalf("paste sanitisation = %q", got)
	}
}
