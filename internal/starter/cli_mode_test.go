package starter

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
)

func TestStarterCLIModeDefaultsAndValidation(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		disable bool
		want    string
		wantErr bool
	}{
		{name: "default tui", mode: "", disable: false, want: "tui"},
		{name: "legacy disable", mode: "", disable: true, want: "ansi"},
		{name: "explicit ansi", mode: "ansi", disable: false, want: "ansi"},
		{name: "explicit tui", mode: "tui", disable: false, want: "tui"},
		{name: "explicit case spaced", mode: " ANSI ", disable: false, want: "ansi"},
		{name: "explicit tui wins legacy bool", mode: "tui", disable: true, want: "tui"},
		{name: "invalid mode", mode: "bogus", disable: false, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Executable: "mote-test", CLIMode: tc.mode, DisableCLIVim: tc.disable}
			err := opts.withDefaults()
			if tc.wantErr {
				if err == nil || failure.CodeOf(err) != failure.Usage {
					t.Fatalf("withDefaults() error = %v, want Usage error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("withDefaults(): %v", err)
			}
			if opts.CLIMode != tc.want {
				t.Fatalf("Options.CLIMode = %q, want %q", opts.CLIMode, tc.want)
			}
		})
	}
}

func TestClientEnvironmentCarriesCLIMode(t *testing.T) {
	base := []string{"KEEP=1", "MOTE_CLI_MODE=stale", "MOTE_CLI_VIM=stale", "MOTE_HOST_TOKEN=stale", "MOTE_HOST_URL=http://old"}
	for _, tc := range []struct {
		mode string
		vim  string
	}{
		{mode: "tui", vim: "1"},
		{mode: "ansi", vim: "0"},
	} {
		env := clientEnvironmentMode(base, "http://127.0.0.1:43210", "tok", tc.mode)
		joined := strings.Join(env, "\n")
		if !strings.Contains(joined, "MOTE_CLI_MODE="+tc.mode) {
			t.Errorf("mode %q did not reach CLI child env: %v", tc.mode, env)
		}
		if !strings.Contains(joined, "MOTE_CLI_VIM="+tc.vim) {
			t.Errorf("legacy env for mode %q missing MOTE_CLI_VIM=%s: %v", tc.mode, tc.vim, env)
		}
		if strings.Contains(joined, "stale") || !strings.Contains(joined, "KEEP=1") {
			t.Errorf("sanitization failed for mode %q: %v", tc.mode, env)
		}
	}
	legacyOn := strings.Join(clientEnvironment(base, "http://127.0.0.1:43210", "tok", true), "\n")
	if !strings.Contains(legacyOn, "MOTE_CLI_MODE=ansi") || !strings.Contains(legacyOn, "MOTE_CLI_VIM=0") {
		t.Errorf("legacy disable did not map to ansi envs: %s", legacyOn)
	}
	legacyOff := strings.Join(clientEnvironment(base, "http://127.0.0.1:43210", "tok", false), "\n")
	if !strings.Contains(legacyOff, "MOTE_CLI_MODE=tui") || !strings.Contains(legacyOff, "MOTE_CLI_VIM=1") {
		t.Errorf("legacy enabled did not map to tui envs: %s", legacyOff)
	}
}
