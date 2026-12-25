package clientcli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestScreenSequencesEnableAndDisableMouseTracking(t *testing.T) {
	// The alternate screen is entered first, then bracketed paste, then the
	// mouse reporting trio (1000 normal tracking + 1002 button-event drags +
	// 1006 SGR coordinates).
	enterOrder := []string{
		"\x1b[?1049h", "\x1b[?2004h", "\x1b[?1000h", "\x1b[?1002h", "\x1b[?1006h",
		"\x1b[2J", "\x1b[H", "\x1b[?25l",
	}
	last := -1
	for _, seq := range enterOrder {
		idx := strings.Index(screenEnter, seq)
		if idx < 0 {
			t.Errorf("screenEnter missing %q", seq)
			continue
		}
		if idx <= last {
			t.Errorf("screenEnter order wrong: %q appears before previous sequence", seq)
		}
		last = idx
		if strings.Count(screenEnter, seq) != 1 {
			t.Errorf("screenEnter should contain %q exactly once", seq)
		}
	}
	if !strings.Contains(screenEnter, mouseTrackingEnter) {
		t.Fatalf("screenEnter does not embed mouseTrackingEnter: %q", screenEnter)
	}
	// Mouse reporting is turned off in the reverse order and before the alt
	// screen is left; nothing may stay enabled in the user's shell.
	leaveOrder := []string{
		"\x1b[?1006l", "\x1b[?1002l", "\x1b[?1000l", "\x1b[?2004l",
		"\x1b[0m", "\x1b[?25h", "\x1b[?1049l",
	}
	last = -1
	for _, seq := range leaveOrder {
		idx := strings.Index(screenLeave, seq)
		if idx < 0 {
			t.Errorf("screenLeave missing %q", seq)
			continue
		}
		if idx <= last {
			t.Errorf("screenLeave order wrong: %q appears before previous sequence", seq)
		}
		last = idx
		if strings.Count(screenLeave, seq) != 1 {
			t.Errorf("screenLeave should contain %q exactly once", seq)
		}
	}
	if !strings.HasPrefix(screenLeave, mouseTrackingLeave) {
		t.Fatalf("screenLeave does not begin by disabling mouse tracking: %q", screenLeave)
	}
	for _, on := range []string{"\x1b[?1000h", "\x1b[?1002h", "\x1b[?1006h"} {
		if strings.Contains(screenLeave, on) {
			t.Errorf("screenLeave enabled mouse mode %q", on)
		}
	}
	for _, off := range []string{"\x1b[?1000l", "\x1b[?1002l", "\x1b[?1006l"} {
		if strings.Contains(screenEnter, off) {
			t.Errorf("screenEnter disabled mouse mode %q", off)
		}
	}
	// Button-event tracking (drag reports) is enabled while dragging can be
	// selected and turned off in the reverse of the enabling order.
	if got, want := strings.Index(screenEnter, "\x1b[?1002h") < strings.Index(screenEnter, "\x1b[?1006h"), true; got != want {
		t.Errorf("1002 must be enabled before 1006 SGR coordinates")
	}
	if strings.Index(screenLeave, "\x1b[?1006l") > strings.Index(screenLeave, "\x1b[?1002l") ||
		strings.Index(screenLeave, "\x1b[?1002l") > strings.Index(screenLeave, "\x1b[?1000l") {
		t.Errorf("mouse tracking leave order must be 1006, 1002, 1000: %q", screenLeave)
	}
}

func TestClassicAndANSIModesNeverEnableMouseTracking(t *testing.T) {
	oldInteractive := isInteractiveTTY
	oldTerminal := isTerminal
	t.Cleanup(func() {
		isInteractiveTTY = oldInteractive
		isTerminal = oldTerminal
	})
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 2)
	hint := messageFor("en", "cmd.chos.classic")
	for _, tc := range []struct {
		name     string
		mode     string
		fakeTTY  bool
		wantHint bool
	}{
		{"ansi on tty", CLIModeANSI, true, true},
		{"pipe default mode", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isInteractiveTTY = func(io.Reader, io.Writer) bool { return tc.fakeTTY }
			isTerminal = func(io.Reader) bool { return tc.fakeTTY }
			var out, errOut bytes.Buffer
			in := "/chos\n/sessions\n/use ses_01\n/quit\n"
			if err := Run(context.Background(), Options{
				HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut, Mode: tc.mode,
			}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := out.String()
			if strings.ContainsRune(got, '\x1b') || strings.ContainsRune(errOut.String(), '\x1b') {
				t.Fatalf("classic mode emitted ESC (mouse sequence leak?): out=%q err=%q", got, errOut.String())
			}
			for _, seq := range []string{"?1000", "?1002", "?1006", "?1049", "?2004", "<64;", "<65;", "<0;"} {
				if strings.Contains(got, seq) {
					t.Errorf("classic mode output contains mouse/TUI marker %q:\n%s", seq, got)
				}
			}
			if !strings.Contains(got, hint) {
				t.Errorf("classic /chos did not print the friendly hint %q:\n%s", hint, got)
			}
			if !strings.Contains(got, "current session: ses_01") {
				t.Errorf("classic /sessions + /use fallback did not switch sessions:\n%s", got)
			}
			if tc.fakeTTY && !strings.Contains(got, "mote> ") {
				t.Errorf("classic TTY run did not use the line prompt:\n%s", got)
			}
		})
	}
}
