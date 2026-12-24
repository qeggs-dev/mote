package clientcli

import (
	"io"
	"testing"
	"time"
)

func collectKeys(t *testing.T, in string) []keyEvent {
	t.Helper()
	ks := newKeySource(&stringReader{s: in}, 10*time.Millisecond)
	var got []keyEvent
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case ev, ok := <-ks.events:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-timeout.C:
			t.Fatalf("timed out decoding %q; got %v", in, got)
		}
	}
}

// stringReader avoids wrapping the input in strings.Reader so the decoder's
// byte channel is fed by the reader goroutine exactly as it is for a terminal.
type stringReader struct{ s string }

func (r *stringReader) Read(p []byte) (int, error) {
	if r.s == "" {
		return 0, io.EOF
	}
	n := copy(p, r.s)
	r.s = r.s[n:]
	return n, nil
}

func TestKeySourceArrowsAndNavigationKeys(t *testing.T) {
	in := "\x1b[A\x1b[B\x1b[C\x1b[D\x1b[H\x1b[F\x1b[5~\x1b[6~\x1b[3~" +
		"\x1bOA\x1bOB\x1bOC\x1bOD\x1bOH\x1bOF\x1b[1;5C\x1b[1;5D"
	want := []keyKind{
		keyUp, keyDown, keyRight, keyLeft, keyHome, keyEnd, keyPageUp, keyPageDown, keyDelete,
		keyUp, keyDown, keyRight, keyLeft, keyHome, keyEnd, keyCtrlRight, keyCtrlLeft,
	}
	got := collectKeys(t, in)
	if len(got) != len(want) {
		t.Fatalf("got %d keys %+v, want %d", len(got), got, len(want))
	}
	for i, ev := range got {
		if ev.kind != want[i] {
			t.Errorf("key %d = %+v, want kind %v", i, ev, want[i])
		}
	}
}

func TestKeySourceControlKeysAndUTF8(t *testing.T) {
	in := "\x01\x05\x0b\x15\x17\x19\x13\x04\x03\x0a\x0d\x09\x7f\x08" + "中文🙂"
	got := collectKeys(t, in)
	ctrl := []rune{'a', 'e', 'k', 'u', 'w', 'y', 's', 'd', 'c'}
	if len(got) != len(ctrl)+5+3 {
		t.Fatalf("got %d keys: %+v", len(got), got)
	}
	for i, r := range ctrl {
		if got[i].kind != keyCtrl || got[i].r != r {
			t.Fatalf("ctrl %d = %+v, want keyCtrl %q", i, got[i], r)
		}
	}
	rest := got[len(ctrl):]
	wantKinds := []keyKind{keyNewline, keyEnter, keyTab, keyBackspace, keyBackspace, keyRune, keyRune, keyRune}
	for i, k := range wantKinds {
		if rest[i].kind != k {
			t.Errorf("rest[%d] = %+v, want %v", i, rest[i], k)
		}
	}
	if rest[5].r != '中' || rest[6].r != '文' || rest[7].r != '🙂' {
		t.Errorf("utf8 runes = %q %q %q", rest[5].r, rest[6].r, rest[7].r)
	}
}

func TestDecodeCSIURUExtendedKeys(t *testing.T) {
	cases := []struct {
		params string
		final  byte
		want   keyEvent
	}{
		{"13;2", 'u', keyEvent{kind: keyNewline}},
		{"13;2:1", 'u', keyEvent{kind: keyNewline}},
		{"27;2;13", '~', keyEvent{kind: keyNewline}},
		{"13;5", 'u', keyEvent{kind: keyEnter}},
		{"13", 'u', keyEvent{kind: keyEnter}},
		{"13;3", 'u', keyEvent{kind: keyNewline}},
		{"127;5", 'u', keyEvent{kind: keyCtrlBackspace}},
		{"97;5", 'u', keyEvent{kind: keyCtrl, r: 'a'}},
		{"106;5", 'u', keyEvent{kind: keyNewline}},
		{"109;5", 'u', keyEvent{kind: keyEnter}},
		{"1;5", 'C', keyEvent{kind: keyCtrlRight}},
		{"1;5", 'D', keyEvent{kind: keyCtrlLeft}},
		{"1;2", 'A', keyEvent{kind: keyUp}},
		{"5", '~', keyEvent{kind: keyPageUp}},
		{"27;3;98", '~', keyEvent{kind: keyAlt, r: 'b'}},
		{"27;5;13", '~', keyEvent{kind: keyEnter}},
	}
	for _, tc := range cases {
		got := decodeCSI(tc.params, tc.final)
		if got != tc.want {
			t.Errorf("decodeCSI(%q,%q) = %+v, want %+v", tc.params, tc.final, got, tc.want)
		}
	}
}

func TestKeySourceEscapeDisambiguation(t *testing.T) {
	got := collectKeys(t, "\x1bifoo")
	want := []keyEvent{
		{kind: keyEsc}, {kind: keyRune, r: 'i'}, {kind: keyRune, r: 'f'},
		{kind: keyRune, r: 'o'}, {kind: keyRune, r: 'o'},
	}
	if len(got) != len(want) {
		t.Fatalf("esc+text decoded to %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("key %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	got = collectKeys(t, "\x1b\x1b[A")
	wantKinds := []keyKind{keyEsc, keyUp}
	if len(got) != 2 || got[0].kind != wantKinds[0] || got[1].kind != wantKinds[1] {
		t.Fatalf("double-esc + arrow decoded to %+v", got)
	}
	got = collectKeys(t, "\x1b")
	if len(got) != 1 || got[0].kind != keyEsc {
		t.Fatalf("lone ESC at EOF = %+v", got)
	}
}

func TestKeySourceLoneEscapeTimeout(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	ks := newKeySource(pr, 15*time.Millisecond)
	if _, err := pw.Write([]byte{0x1b}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ks.events:
		if ev.kind != keyEsc {
			t.Fatalf("lone ESC event = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lone ESC was never emitted")
	}
	if _, err := pw.Write([]byte("i")); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ks.events:
		if ev.kind != keyRune || ev.r != 'i' {
			t.Fatalf("key after a lone ESC = %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("key after a lone ESC was not delivered")
	}
}

func TestKeySourceIgnoresUnknownSequences(t *testing.T) {
	// Insert-key CSI 2~ and shift-tab are not bound; they must not turn into
	// stray runes.
	got := collectKeys(t, "\x1b[2~\x1b[Zx")
	if len(got) != 1 || got[0].kind != keyRune || got[0].r != 'x' {
		t.Fatalf("got %+v, want only rune x", got)
	}
}
