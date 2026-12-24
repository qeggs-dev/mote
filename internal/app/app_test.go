package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
)

func runApp(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), args, Streams{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut})
	return out.String(), errOut.String(), err
}

func TestVersionAndHelp(t *testing.T) {
	out, _, err := runApp(t, "--version")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, version.App) || !strings.Contains(out, "protocol "+version.Current.String()) {
		t.Fatalf("version output = %q", out)
	}
	out, _, err = runApp(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--role", "--db", "--workspace", "--client", "starter", "--cli-vim", "Shift+Enter", "Ctrl+J", "NORMAL modal", ":expand N|all", "docs/cli.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q: %s", want, out)
		}
	}
}

func TestCLIVimFlagAndEnv(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"", true}, {"1", true}, {"true", true}, {"on", true},
		{"0", false}, {"false", false}, {"OFF", false}, {"classic", false},
	}
	for _, tc := range cases {
		if got := cliVimFromEnv(tc.raw); got != tc.want {
			t.Errorf("cliVimFromEnv(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
	// --cli-vim=false must be accepted; the client role then fails only on
	// missing host environment, not as an unknown flag.
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	_, _, err := runApp(t, "--role", "client-cli", "--cli-vim=false")
	if failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("--role client-cli --cli-vim=false: code=%s err=%v", failure.CodeOf(err), err)
	}
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		{"--bogus"},
		{"positional"},
		{"--role", "nope"},
		{"--client", "nope"},
	}
	for _, args := range cases {
		_, _, err := runApp(t, args...)
		if failure.CodeOf(err) != failure.Usage && failure.CodeOf(err) != failure.ClientUnknown {
			t.Errorf("args %v: code=%s err=%v", args, failure.CodeOf(err), err)
		}
	}
}

func TestHostRoleRequiresTokenBeforeTouchingDatabase(t *testing.T) {
	t.Setenv("MOTE_HOST_TOKEN", "")
	_, _, err := runApp(t, "--role", "host", "--db", "does-not-matter.db")
	if failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("host without token: %s (%v)", failure.CodeOf(err), err)
	}
}

func TestClientRoleRequiresEnvironment(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	_, _, err := runApp(t, "--role", "client-cli")
	if failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("client without environment: %s (%v)", failure.CodeOf(err), err)
	}
}
func TestHostRoleRejectsMissingWorkspace(t *testing.T) {
	t.Setenv("MOTE_HOST_TOKEN", "test-token-for-flag-check")
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	_, _, err := runApp(t, "--role", "host", "--db", filepath.Join(t.TempDir(), "never.db"), "--workspace", missing)
	if failure.CodeOf(err) != failure.Usage {
		t.Fatalf("missing workspace: code=%s err=%v, want USAGE", failure.CodeOf(err), err)
	}
	if !strings.Contains(err.Error(), "invalid workspace") {
		t.Fatalf("missing workspace error = %v", err)
	}
}
