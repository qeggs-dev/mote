package app

import (
	"bytes"
	"context"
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
	for _, want := range []string{"--role", "--db", "--client", "starter"} {
		if !strings.Contains(out, want) {
			t.Errorf("help missing %q: %s", want, out)
		}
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
