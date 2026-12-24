package starter

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseClients(t *testing.T) {
	cases := []struct {
		in   string
		want []Client
	}{
		{"", nil},
		{"none", nil},
		{"cli", []Client{ClientCLI}},
		{"web", []Client{ClientWeb}},
		{"web,cli", []Client{ClientWeb, ClientCLI}},
		{" CLI , web , cli ", []Client{ClientCLI, ClientWeb}},
	}
	for _, tc := range cases {
		got, err := ParseClients(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseClients(%q) = %v, %v; want %v", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseClients("cli,spaceship"); err == nil {
		t.Fatal("unknown client was accepted")
	}
}

func TestClientEnvironmentCarriesCLIVimChoice(t *testing.T) {
	base := []string{"KEEP=1", "MOTE_CLI_VIM=stale", "MOTE_HOST_TOKEN=stale", "MOTE_HOST_URL=http://old"}
	on := clientEnvironment(base, "http://127.0.0.1:43210", "tok", false)
	joined := strings.Join(on, "\n")
	if !strings.Contains(joined, "MOTE_CLI_VIM=1") {
		t.Fatalf("default environment missing MOTE_CLI_VIM=1: %v", on)
	}
	if !strings.Contains(joined, "MOTE_HOST_URL=http://127.0.0.1:43210") || !strings.Contains(joined, "MOTE_HOST_TOKEN=tok") {
		t.Fatalf("host environment missing: %v", on)
	}
	if strings.Contains(joined, "stale") || strings.Contains(joined, "MOTE_CLI_VIM=stale") {
		t.Fatalf("stale MOTE_* values leaked: %v", on)
	}

	off := clientEnvironment(base, "http://127.0.0.1:43210", "tok", true)
	if !strings.Contains(strings.Join(off, "\n"), "MOTE_CLI_VIM=0") {
		t.Fatalf("--cli-vim=false was not passed to the CLI child: %v", off)
	}
	if base[1] != "MOTE_CLI_VIM=stale" {
		t.Fatal("clientEnvironment mutated its input")
	}
}

func TestHostEnvironmentForwardsOnlyExplicitBudgetOverrides(t *testing.T) {
	base := []string{
		"KEEP=1",
		"MOTE_HOST_TOKEN=stale",
		"MOTE_HOST_URL=http://stale",
		"MOTE_CLI_VIM=0",
		"MOTE_CONTEXT_LIMIT_TOKENS=4096",
		"MOTE_COMPACT_AFTER_TOKENS=3000",
		"mote_other=must-not-leak",
	}
	host := hostEnvironment(base, "fresh-token")
	joined := strings.Join(host, "\n")
	for _, want := range []string{"KEEP=1", "MOTE_HOST_TOKEN=fresh-token", "MOTE_CONTEXT_LIMIT_TOKENS=4096", "MOTE_COMPACT_AFTER_TOKENS=3000"} {
		if !strings.Contains(joined, want) {
			t.Errorf("host environment missing %q: %v", want, host)
		}
	}
	for _, stale := range []string{"stale", "MOTE_HOST_URL", "MOTE_CLI_VIM", "mote_other"} {
		if strings.Contains(joined, stale) {
			t.Errorf("host environment leaked %q: %v", stale, host)
		}
	}
	// Clients must not receive host-only budget overrides either.
	client := strings.Join(clientEnvironment(base, "http://127.0.0.1:43210", "fresh-token", false), "\n")
	if strings.Contains(client, "MOTE_CONTEXT_LIMIT_TOKENS") || strings.Contains(client, "MOTE_COMPACT_AFTER_TOKENS") {
		t.Errorf("client environment received host budget overrides: %s", client)
	}
	// Absent overrides are not invented.
	plain := strings.Join(hostEnvironment([]string{"KEEP=1"}, "tok"), "\n")
	if strings.Contains(plain, "MOTE_CONTEXT_LIMIT_TOKENS") || strings.Contains(plain, "MOTE_COMPACT_AFTER_TOKENS") {
		t.Errorf("host environment invented budget override: %s", plain)
	}
	if base[4] != "MOTE_CONTEXT_LIMIT_TOKENS=4096" {
		t.Fatal("hostEnvironment mutated its input")
	}
	// The last definition wins, matching os.Environ semantics.
	dup := hostEnvironment([]string{"MOTE_COMPACT_AFTER_TOKENS=10", "MOTE_COMPACT_AFTER_TOKENS=20"}, "tok")
	if !strings.Contains(strings.Join(dup, "\n"), "MOTE_COMPACT_AFTER_TOKENS=20") || strings.Contains(strings.Join(dup, "\n"), "MOTE_COMPACT_AFTER_TOKENS=10") {
		t.Errorf("duplicate budget env did not resolve to the last value: %v", dup)
	}
}

func TestSwitchWriterCapturesThenPasses(t *testing.T) {
	w := newSwitchWriter(3)
	if n, err := w.Write([]byte("abcd")); n != 4 || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if got := string(w.Captured()); got != "abc" {
		t.Fatalf("captured = %q", got)
	}
	var dst bytes.Buffer
	w.PassTo(&dst)
	_, _ = w.Write([]byte("live"))
	if dst.String() != "abclive" || string(w.Captured()) != "abc" {
		t.Fatalf("pass-through = %q captured = %q", dst.String(), w.Captured())
	}
}

func TestValidateLoopbackURL(t *testing.T) {
	if err := validateLoopbackURL("http://127.0.0.1:43210"); err != nil {
		t.Fatalf("loopback URL rejected: %v", err)
	}
	for _, in := range []string{"http://example.com:80", "https://127.0.0.1:80", "http://127.0.0.1", "::not-a-url"} {
		if err := validateLoopbackURL(in); err == nil {
			t.Errorf("validateLoopbackURL(%q) accepted", in)
		}
	}
}
func TestWorkspaceDefaultsAndHostCommandArgs(t *testing.T) {
	opts := Options{}
	if err := opts.withDefaults(); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(opts.Workspace) {
		t.Fatalf("default workspace = %q, want absolute cwd", opts.Workspace)
	}
	args := hostCommandArgs(opts, "/tmp/mote.db")
	found := false
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--workspace" && args[i+1] == opts.Workspace {
			found = true
		}
	}
	if !found {
		t.Fatalf("host args missing --workspace %q: %v", opts.Workspace, args)
	}

	rel := t.TempDir()
	opts2 := Options{Workspace: rel}
	if err := opts2.withDefaults(); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(opts2.Workspace) {
		t.Fatalf("relative workspace not resolved: %q", opts2.Workspace)
	}
	if got := hostCommandArgs(opts2, "db"); got[len(got)-2] != "--workspace" || got[len(got)-1] != opts2.Workspace {
		t.Fatalf("explicit workspace args = %v", got)
	}
	// An unset Workspace does not inject the flag when absent from Options.
	if got := hostCommandArgs(Options{}, "db"); len(got) != 4 {
		t.Fatalf("empty workspace args = %v, want just role/db", got)
	}
}
