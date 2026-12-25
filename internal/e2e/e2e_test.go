package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/workspace"
)

var moteBin string

func TestMain(m *testing.M) {
	// The e2e suite launches the production mote binary under an isolated temp
	// workspace. Its real OS sandbox (Windows restricted token / Landlock) cannot be
	// initialized inside nested/restricted CI sessions, so explicitly use the
	// workspace test-only simulated boundary for these child processes.
	_ = os.Setenv(workspace.OSBoundaryMockEnv, "1")
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	root := filepath.Dir(filepath.Dir(wd))
	dir, err := os.MkdirTemp("", "mote-e2e-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	moteBin = filepath.Join(dir, "mote")
	if runtime.GOOS == "windows" {
		moteBin += ".exe"
	}
	build := exec.Command("go", "build", "-o", moteBin, "./cmd/mote")
	build.Dir = root
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build mote:", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type result struct {
	code    int
	stdout  string
	stderr  string
	elapsed time.Duration
}

func runMote(t *testing.T, dir, stdin string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, moteBin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MOTE_HOST_TOKEN=stale-token", "MOTE_HOST_URL=http://127.0.0.1:1")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		t.Fatalf("mote timed out: %v (stdout=%s stderr=%s)", err, out.String(), errOut.String())
	}
	if err == nil {
		return result{code: 0, stdout: out.String(), stderr: errOut.String(), elapsed: elapsed}
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("run mote: %v", err)
	}
	return result{code: exitErr.ExitCode(), stdout: out.String(), stderr: errOut.String(), elapsed: elapsed}
}

func wantError(t *testing.T, res result, want failure.Code) {
	t.Helper()
	if res.code == 0 {
		t.Fatalf("expected failure %s, process succeeded\nstdout=%s\nstderr=%s", want, res.stdout, res.stderr)
	}
	e, ok := failure.ParseJSON([]byte(res.stderr))
	if !ok {
		t.Fatalf("stderr is not a failure envelope: %q", res.stderr)
	}
	if e.Code != want {
		t.Fatalf("error code = %s, want %s (message=%s)", e.Code, want, e.Message)
	}
}

func TestVersionHelpAndUsageExitCodes(t *testing.T) {
	res := runMote(t, t.TempDir(), "", "--version")
	if res.code != 0 || !strings.Contains(res.stdout, "mote 0.2.0-dev") || !strings.Contains(res.stdout, "protocol 0.2.0") {
		t.Fatalf("--version = %+v", res)
	}
	res = runMote(t, t.TempDir(), "", "--help")
	if res.code != 0 || !strings.Contains(res.stdout, "--role") || !strings.Contains(res.stdout, "--client") {
		t.Fatalf("--help = %+v", res)
	}
	res = runMote(t, t.TempDir(), "", "--bogus")
	if res.code != 2 {
		t.Fatalf("unknown flag exit code = %d", res.code)
	}
	wantError(t, res, failure.Usage)
}

func TestStarterCLIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	res := runMote(t, dir, "/status\n/version\n/quit\n")
	if res.code != 0 {
		t.Fatalf("mote exit=%d\nstdout=%s\nstderr=%s", res.code, res.stdout, res.stderr)
	}
	for _, want := range []string{"connected to host", "status: ok", "schema version: 4", "host version:", "protocol: 0.2.0"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("CLI output missing %q:\n%s", want, res.stdout)
		}
	}
	if !strings.Contains(res.stderr, "__  __") || !strings.Contains(res.stderr, "mote - a small local coding agent") {
		t.Errorf("Host startup banner missing from stderr on clean run: %s", res.stderr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "mote.db" {
		t.Fatalf("working directory should contain exactly mote.db, got %v", entries)
	}
	s, err := store.Open(filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("reopen database after clean exit: %v", err)
	}
	if s.SchemaVersion() != store.SchemaVersion {
		t.Fatalf("schema = %d", s.SchemaVersion())
	}
	_ = s.Close()
}

func TestPreflightNotSQLiteFailsBeforeStarting(t *testing.T) {
	dir := t.TempDir()
	bad := []byte("this is definitely not a SQLite database")
	if err := os.WriteFile(filepath.Join(dir, "bad.db"), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	res := runMote(t, dir, "", "--db", "bad.db")
	if res.stdout != "" {
		t.Fatalf("preflight failure must not start a client: %q", res.stdout)
	}
	wantError(t, res, failure.DBNotSQLite)
	after, err := os.ReadFile(filepath.Join(dir, "bad.db"))
	if err != nil || !bytes.Equal(after, bad) {
		t.Fatalf("preflight modified the bad database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mote.db")); !os.IsNotExist(err) {
		t.Fatalf("preflight failure created another database: %v", err)
	}
}

func rawExec(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			_ = db.Close()
			t.Fatalf("raw exec %q: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPreflightMetadataAndSchemaErrors(t *testing.T) {
	cases := []struct {
		name  string
		stmts []string
		want  failure.Code
	}{
		{"metadata mismatch", []string{`UPDATE meta SET value = '999' WHERE key = 'schema_version'`}, failure.DBMetadataMismatch},
		{"schema too new", []string{`PRAGMA user_version = 999`, `UPDATE meta SET value = '999' WHERE key = 'schema_version'`}, failure.DBSchemaTooNew},
		{"schema too old", []string{`PRAGMA user_version = 0`, `UPDATE meta SET value = '0' WHERE key = 'schema_version'`}, failure.DBSchemaTooOld},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "main.db")
			s, err := store.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			_ = s.Close()
			rawExec(t, p, tc.stmts...)
			res := runMote(t, dir, "", "--db", "main.db")
			if res.stdout != "" {
				t.Fatalf("preflight failure must not start a client: %q", res.stdout)
			}
			wantError(t, res, tc.want)
		})
	}
}

func TestSecondStarterOnLockedDatabaseFailsFast(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	first := exec.CommandContext(ctx, moteBin)
	first.Dir = dir
	first.Env = append(os.Environ(), "MOTE_HOST_TOKEN=stale-token")
	stdin, err := first.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var firstErr bytes.Buffer
	first.Stderr = &firstErr
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		close(lines)
	}()
	connected := false
	deadline := time.After(20 * time.Second)
	for !connected {
		select {
		case line, ok := <-lines:
			if !ok {
				_ = first.Process.Kill()
				_ = first.Wait()
				t.Fatalf("first starter exited early; stderr=%s", firstErr.String())
			}
			if strings.Contains(line, "connected to host") {
				connected = true
			}
		case <-deadline:
			_ = first.Process.Kill()
			_ = first.Wait()
			t.Fatalf("first starter never connected; stderr=%s", firstErr.String())
		}
	}

	second := runMote(t, dir, "/quit\n")
	if second.stdout != "" {
		t.Fatalf("second starter must stop in preflight; stdout=%q", second.stdout)
	}
	wantError(t, second, failure.DBLocked)

	_, _ = stdin.Write([]byte("/quit\n"))
	_ = stdin.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- first.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("first starter exit: %v; stderr=%s", err, firstErr.String())
		}
	case <-time.After(15 * time.Second):
		_ = first.Process.Kill()
		t.Fatalf("first starter did not exit; stderr=%s", firstErr.String())
	}
	cancel()
	s, err := store.Open(filepath.Join(dir, "mote.db"))
	if err != nil {
		t.Fatalf("database still locked after all starter processes exited: %v", err)
	}
	_ = s.Close()
}

func TestSameCWDTwoDatabasesRunConcurrently(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	first := exec.CommandContext(ctx, moteBin, "--db", "a.db")
	first.Dir = dir
	first.Env = append(os.Environ(), "MOTE_HOST_TOKEN=stale-token")
	stdin, err := first.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var firstErr bytes.Buffer
	first.Stderr = &firstErr
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
		close(lines)
	}()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				_ = first.Process.Kill()
				_ = first.Wait()
				t.Fatalf("first starter exited early; stderr=%s", firstErr.String())
			}
			if strings.Contains(line, "connected to host") {
				goto connected
			}
		case <-deadline:
			_ = first.Process.Kill()
			_ = first.Wait()
			t.Fatalf("first starter never connected; stderr=%s", firstErr.String())
		}
	}
connected:
	second := runMote(t, dir, "/quit\n", "--db", "b.db")
	if second.code != 0 || !strings.Contains(second.stdout, "connected to host") {
		t.Fatalf("second database in same cwd failed: code=%d stdout=%q stderr=%q", second.code, second.stdout, second.stderr)
	}
	_, _ = stdin.Write([]byte("/quit\n"))
	_ = stdin.Close()
	waitCh := make(chan error, 1)
	go func() { waitCh <- first.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			t.Fatalf("first starter exit: %v; stderr=%s", err, firstErr.String())
		}
	case <-time.After(15 * time.Second):
		_ = first.Process.Kill()
		t.Fatalf("first starter did not exit; stderr=%s", firstErr.String())
	}
	for _, name := range []string{"a.db", "b.db"} {
		s, err := store.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reopen %s: %v", name, err)
		}
		_ = s.Close()
	}
}
