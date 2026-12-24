package clientcli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
)

func TestOptionsForcedClassicResolution(t *testing.T) {
	cases := []struct {
		name    string
		opts    Options
		want    bool
		wantErr bool
	}{
		{"default", Options{}, false, false},
		{"tui", Options{Mode: "tui"}, false, false},
		{"ansi", Options{Mode: "ansi"}, true, false},
		{"ansi upper spaced", Options{Mode: " ANSI "}, true, false},
		{"legacy classic", Options{Classic: true}, true, false},
		{"force classic", Options{ForceClassic: true}, true, false},
		{"force classic with tui", Options{Mode: "tui", ForceClassic: true}, true, false},
		{"invalid", Options{Mode: "bogus"}, false, true},
	}
	for _, tc := range cases {
		got, err := tc.opts.forcedClassic()
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
		if err != nil {
			if failure.CodeOf(err) != failure.Usage {
				t.Errorf("%s: error code = %s, want Usage", tc.name, failure.CodeOf(err))
			}
			continue
		}
		if got != tc.want {
			t.Errorf("%s: forcedClassic = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestANSIModeForcesClassicOnTTY(t *testing.T) {
	oldInteractive := isInteractiveTTY
	oldTerminal := isTerminal
	t.Cleanup(func() {
		isInteractiveTTY = oldInteractive
		isTerminal = oldTerminal
	})
	for _, tty := range []bool{true, false} {
		name := "pipe"
		if tty {
			name = "tty"
		}
		t.Run(name, func(t *testing.T) {
			isInteractiveTTY = func(io.Reader, io.Writer) bool { return tty }
			isTerminal = func(io.Reader) bool { return tty }
			srv, st := newFakeHost(t)
			defer srv.Close()
			st.reply = func(id, text string) []llm.Message {
				return []llm.Message{{Role: llm.RoleAssistant, Content: "# Raw Heading\n\nSome **bold** and \x60code\x60.\n\n- item"}}
			}
			var out, errOut bytes.Buffer
			in := "hello ansi\n/no-such-command\n/status\n/quit\n"
			err := Run(context.Background(), Options{
				HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut,
				Mode: CLIModeANSI,
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := out.String()
			if strings.ContainsRune(got, '\x1b') {
				t.Fatalf("ANSI mode emitted an ESC byte: %q", got)
			}
			if strings.ContainsRune(errOut.String(), '\x1b') {
				t.Fatalf("ANSI mode error output emitted an ESC byte: %q", errOut.String())
			}
			for _, want := range []string{
				"connected to host", "status: ok",
				"# Raw Heading", "**bold**", "\x60code\x60", "- item",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("ANSI output missing %q:\n%s", want, got)
				}
			}
			if strings.Contains(got, "NORMAL") || strings.Contains(got, "INSERT") {
				t.Fatalf("ANSI mode looks like the full-screen editor:\n%s", got)
			}
			if !strings.Contains(errOut.String(), "unknown command") {
				t.Errorf("line-mode command error missing: %q", errOut.String())
			}
			if tty {
				if !strings.Contains(got, "mote> ") {
					t.Errorf("ANSI mode on a TTY did not use the classic mote> prompt:\n%s", got)
				}
			} else if strings.Contains(got, "mote> ") {
				t.Errorf("ANSI mode on a pipe should not print prompts:\n%s", got)
			}
			if len(st.sessionList()) != 1 {
				t.Fatalf("ANSI chat did not create a session: %+v", st.sessionList())
			}
		})
	}
}

func TestForceClassicOptionsAvoidTUIOnTTY(t *testing.T) {
	oldInteractive := isInteractiveTTY
	oldTerminal := isTerminal
	t.Cleanup(func() {
		isInteractiveTTY = oldInteractive
		isTerminal = oldTerminal
	})
	isInteractiveTTY = func(io.Reader, io.Writer) bool { return true }
	isTerminal = func(io.Reader) bool { return true }

	for _, tc := range []struct {
		name string
		opts Options
	}{
		{"ForceClassic", Options{ForceClassic: true}},
		{"Classic", Options{Classic: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := newFakeHost(t)
			defer srv.Close()
			var out, errOut bytes.Buffer
			opts := tc.opts
			opts.HostURL, opts.Token = srv.URL, "tok"
			opts.In, opts.Out, opts.Err = strings.NewReader("/version\n/quit\n"), &out, &errOut
			if err := Run(context.Background(), opts); err != nil {
				t.Fatalf("Run: %v", err)
			}
			got := out.String()
			if strings.ContainsRune(got, '\x1b') {
				t.Fatalf("forced classic mode emitted ESC: %q", got)
			}
			if !strings.Contains(got, "mote> ") || !strings.Contains(got, "connected to host") {
				t.Fatalf("forced classic mode did not use classic line prompt: %q", got)
			}
		})
	}
}

func TestInvalidCLIModeIsUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{
		HostURL: "http://127.0.0.1:1", Token: "tok",
		In: strings.NewReader(""), Out: &out, Err: &errOut,
		Mode: "bogus",
	})
	if err == nil {
		t.Fatal("invalid mode was accepted")
	}
	if failure.CodeOf(err) != failure.Usage {
		t.Fatalf("invalid mode error code = %s: %v", failure.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "invalid CLI mode") {
		t.Fatalf("invalid mode error not clear: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("invalid mode wrote output before failing: %q", out.String())
	}
}
