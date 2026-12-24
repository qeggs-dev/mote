package app

import (
	"context"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/clientcli"
	"github.com/qeggs-dev/mote/internal/failure"
)

func TestResolveCLIModeRules(t *testing.T) {
	cases := []struct {
		name     string
		flagMode string
		modeSet  bool
		flagVim  bool
		vimSet   bool
		envMode  string
		envVim   string
		want     string
		wantErr  bool
	}{
		{name: "default is tui", flagMode: "tui", flagVim: true, want: "tui"},
		{name: "flag mode ansi", flagMode: "ansi", modeSet: true, flagVim: true, want: "ansi"},
		{name: "flag mode tui", flagMode: "tui", modeSet: true, flagVim: true, want: "tui"},
		{name: "legacy flag false", flagMode: "tui", flagVim: false, vimSet: true, want: "ansi"},
		{name: "legacy flag true", flagMode: "tui", flagVim: true, vimSet: true, want: "tui"},
		{name: "both agree ansi", flagMode: "ansi", modeSet: true, flagVim: false, vimSet: true, want: "ansi"},
		{name: "both agree tui", flagMode: "tui", modeSet: true, flagVim: true, vimSet: true, want: "tui"},
		{name: "conflict mode tui legacy false", flagMode: "tui", modeSet: true, flagVim: false, vimSet: true, wantErr: true},
		{name: "conflict mode ansi legacy true", flagMode: "ansi", modeSet: true, flagVim: true, vimSet: true, wantErr: true},
		{name: "invalid flag", flagMode: "bogus", modeSet: true, flagVim: true, wantErr: true},
		{name: "empty flag invalid", flagMode: "", modeSet: true, flagVim: true, wantErr: true},
		{name: "env mode ansi", flagMode: "tui", flagVim: true, envMode: "ansi", want: "ansi"},
		{name: "env mode tui", flagMode: "tui", flagVim: true, envMode: "tui", want: "tui"},
		{name: "env legacy vim zero", flagMode: "tui", flagVim: true, envVim: "0", want: "ansi"},
		{name: "env legacy vim false", flagMode: "tui", flagVim: true, envVim: "false", want: "ansi"},
		{name: "env legacy vim true", flagMode: "tui", flagVim: true, envVim: "1", want: "tui"},
		{name: "env mode wins legacy", flagMode: "tui", flagVim: true, envMode: "tui", envVim: "0", want: "tui"},
		{name: "flag tui beats env ansi", flagMode: "tui", modeSet: true, flagVim: true, envMode: "ansi", envVim: "0", want: "tui"},
		{name: "flag ansi beats env tui", flagMode: "ansi", modeSet: true, flagVim: true, envMode: "tui", envVim: "1", want: "ansi"},
		{name: "legacy flag false beats env tui", flagMode: "tui", flagVim: false, vimSet: true, envMode: "tui", want: "ansi"},
		{name: "legacy flag true beats env ansi", flagMode: "tui", flagVim: true, vimSet: true, envMode: "ansi", want: "tui"},
		{name: "env mode case spaced", flagMode: "tui", flagVim: true, envMode: " ANSI ", want: "ansi"},
		{name: "invalid env mode", flagMode: "tui", flagVim: true, envMode: "bogus", wantErr: true},
		{name: "invalid env mode even with legacy", flagMode: "tui", flagVim: true, envMode: "bogus", envVim: "0", wantErr: true},
		{name: "flag wins over invalid env", flagMode: "ansi", modeSet: true, flagVim: true, envMode: "bogus", want: "ansi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveCLIMode(tc.flagMode, tc.modeSet, tc.flagVim, tc.vimSet, tc.envMode, tc.envVim)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveCLIMode() = %q, nil; want Usage error", got)
				}
				if failure.CodeOf(err) != failure.Usage {
					t.Fatalf("error code = %s, want Usage: %v", failure.CodeOf(err), err)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveCLIMode(): %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolveCLIMode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCLIModeFlagValidationViaApp(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	t.Setenv("MOTE_CLI_MODE", "")
	t.Setenv("MOTE_CLI_VIM", "")
	cases := []struct {
		name     string
		args     []string
		wantCode failure.Code
		wantText string
	}{
		{"invalid flag", []string{"--cli-mode=bogus"}, failure.Usage, "invalid --cli-mode"},
		{"mode tui with legacy false", []string{"--cli-mode=tui", "--cli-vim=false"}, failure.Usage, "conflict"},
		{"mode ansi with legacy true", []string{"--cli-mode=ansi", "--cli-vim=true"}, failure.Usage, "conflict"},
		{"mode ansi accepted", []string{"--cli-mode=ansi"}, failure.EnvMissing, ""},
		{"mode tui accepted", []string{"--cli-mode=tui"}, failure.EnvMissing, ""},
		{"legacy flag accepted", []string{"--cli-vim=false"}, failure.EnvMissing, ""},
		{"matching flags accepted", []string{"--cli-mode=ansi", "--cli-vim=false"}, failure.EnvMissing, ""},
		{"case insensitive mode", []string{"--cli-mode=ANSI"}, failure.EnvMissing, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--role", "client-cli"}, tc.args...)
			_, _, err := runApp(t, args...)
			if err == nil {
				t.Fatal("expected an error")
			}
			if code := failure.CodeOf(err); code != tc.wantCode {
				t.Fatalf("error code = %s, want %s: %v", code, tc.wantCode, err)
			}
			if tc.wantText != "" && !strings.Contains(strings.ToLower(err.Error()), tc.wantText) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.wantText)
			}
		})
	}
}

func TestInvalidEnvCLIModeIsUsageError(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "http://127.0.0.1:1")
	t.Setenv("MOTE_HOST_TOKEN", "tok")
	t.Setenv("MOTE_CLI_MODE", "bogus")
	t.Setenv("MOTE_CLI_VIM", "")
	_, _, err := runApp(t, "--role", "client-cli")
	if failure.CodeOf(err) != failure.Usage || !strings.Contains(err.Error(), "MOTE_CLI_MODE") {
		t.Fatalf("invalid MOTE_CLI_MODE error = %s: %v", failure.CodeOf(err), err)
	}
}

func TestClientCLIRoleModeFromFlagsAndEnvironment(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "http://127.0.0.1:1")
	t.Setenv("MOTE_HOST_TOKEN", "tok")
	cases := []struct {
		name        string
		args        []string
		envMode     string
		envVim      string
		wantMode    string
		wantClassic bool
	}{
		{name: "default tui unchanged", wantMode: "tui"},
		{name: "env mode ansi", envMode: "ansi", wantMode: "ansi", wantClassic: true},
		{name: "env mode tui", envMode: "tui", wantMode: "tui"},
		{name: "legacy env vim zero", envVim: "0", wantMode: "ansi", wantClassic: true},
		{name: "legacy env vim false", envVim: "false", wantMode: "ansi", wantClassic: true},
		{name: "env mode wins legacy zero", envMode: "tui", envVim: "0", wantMode: "tui"},
		{name: "flag ansi beats env tui", args: []string{"--cli-mode=ansi"}, envMode: "tui", wantMode: "ansi", wantClassic: true},
		{name: "flag tui beats env ansi", args: []string{"--cli-mode=tui"}, envMode: "ansi", wantMode: "tui"},
		{name: "legacy flag false beats env tui", args: []string{"--cli-vim=false"}, envMode: "tui", wantMode: "ansi", wantClassic: true},
		{name: "legacy flag true keeps tui", args: []string{"--cli-vim=true"}, wantMode: "tui"},
		{name: "matching flags keep ansi", args: []string{"--cli-mode=ansi", "--cli-vim=false"}, wantMode: "ansi", wantClassic: true},
		{name: "flag ansi ignores invalid env", args: []string{"--cli-mode=ansi"}, envMode: "bogus", wantMode: "ansi", wantClassic: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MOTE_CLI_MODE", tc.envMode)
			t.Setenv("MOTE_CLI_VIM", tc.envVim)
			old := runClientCLI
			called := false
			var got clientcli.Options
			runClientCLI = func(ctx context.Context, opts clientcli.Options) error {
				called = true
				got = opts
				return nil
			}
			defer func() { runClientCLI = old }()
			args := append([]string{"--role", "client-cli"}, tc.args...)
			_, _, err := runApp(t, args...)
			if err != nil {
				t.Fatalf("runApp: %v", err)
			}
			if !called {
				t.Fatal("client-cli Run was not invoked")
			}
			if got.Mode != tc.wantMode {
				t.Errorf("Options.Mode = %q, want %q", got.Mode, tc.wantMode)
			}
			if got.Classic != tc.wantClassic {
				t.Errorf("Options.Classic = %v, want %v", got.Classic, tc.wantClassic)
			}
		})
	}
}
