package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
)

func wantCode(t *testing.T, err error, want failure.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %s, got nil", want)
	}
	if got := failure.CodeOf(err); got != want {
		t.Fatalf("error code = %s, want %s (err=%v)", got, want, err)
	}
}

func newDatabase(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "main.db")
	s, err := Open(p)
	if err != nil {
		t.Fatalf("Open(new): %v", err)
	}
	if s.SchemaVersion() != SchemaVersion {
		t.Fatalf("schema = %d", s.SchemaVersion())
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return p
}

func rawExec(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", fileDSN(path, url.Values{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			_ = db.Close()
			t.Fatalf("raw exec %q: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenInitializesNewDatabase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "main.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.SchemaVersion() != SchemaVersion {
		t.Fatalf("schema = %d", s.SchemaVersion())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.New || info.SchemaVersion != SchemaVersion {
		t.Fatalf("Inspect after init = %+v", info)
	}
}

func TestInspectNewAndInvalidPaths(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "new.db")
	info, err := Inspect(p)
	if err != nil || !info.New || info.Path != p {
		t.Fatalf("Inspect(missing) = %+v, %v", info, err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("Inspect must not create the database file")
	}
	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err = Inspect(empty)
	if err != nil || !info.New {
		t.Fatalf("Inspect(empty) = %+v, %v", info, err)
	}
	_, err = Inspect(filepath.Join(dir, "no-such-dir", "x.db"))
	wantCode(t, err, failure.DBParentMissing)
	_, err = Inspect(dir)
	wantCode(t, err, failure.DBPathInvalid)
	garbage := filepath.Join(dir, "garbage.db")
	if err := os.WriteFile(garbage, []byte("this is not a database at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = Inspect(garbage)
	wantCode(t, err, failure.DBNotSQLite)
}

func TestInspectRejectsForeignSQLite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "foreign.db")
	rawExec(t, p, `CREATE TABLE x (v TEXT)`, `INSERT INTO x VALUES ('hi')`)
	_, err := Inspect(p)
	wantCode(t, err, failure.DBNotMote)
}

func TestMetadataAndSchemaMismatchErrors(t *testing.T) {
	cases := []struct {
		name  string
		stmts []string
		want  failure.Code
	}{
		{"meta only changed", []string{`UPDATE meta SET value = '999' WHERE key = 'schema_version'`}, failure.DBMetadataMismatch},
		{"schema too new", []string{`PRAGMA user_version = 999`, `UPDATE meta SET value = '999' WHERE key = 'schema_version'`}, failure.DBSchemaTooNew},
		{"schema too old", []string{`PRAGMA user_version = 0`, `UPDATE meta SET value = '0' WHERE key = 'schema_version'`}, failure.DBSchemaTooOld},
		{"meta app changed", []string{`UPDATE meta SET value = 'other' WHERE key = 'app_id'`}, failure.DBMetadataMismatch},
		{"schema meta not a number", []string{`UPDATE meta SET value = 'abc' WHERE key = 'schema_version'`}, failure.DBMetadataMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newDatabase(t)
			rawExec(t, p, tc.stmts...)
			_, err := Inspect(p)
			wantCode(t, err, tc.want)
			_, err = Open(p)
			wantCode(t, err, tc.want)
		})
	}
}

func TestPathWithSpaces(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dir with space", "my db.db")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatalf("Open path with spaces: %v", err)
	}
	_ = s.Close()
	if info, err := Inspect(p); err != nil || info.New {
		t.Fatalf("Inspect path with spaces = %+v, %v", info, err)
	}
}

func TestStoreLockHelper(t *testing.T) {
	if os.Getenv("MOTE_TEST_LOCK_HELPER") != "1" {
		t.Skip("helper process only")
	}
	s, err := Open(os.Getenv("MOTE_TEST_LOCK_PATH"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "helper open:", err)
		os.Exit(3)
	}
	_, _ = fmt.Fprintln(os.Stdout, "READY")
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = s.Close()
	os.Exit(0)
}

func TestOpenIsExclusiveAcrossProcesses(t *testing.T) {
	p := newDatabase(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestStoreLockHelper$")
	cmd.Env = append(os.Environ(), "MOTE_TEST_LOCK_HELPER=1", "MOTE_TEST_LOCK_PATH="+p)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	select {
	case line := <-ready:
		if line != "READY" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("helper said %q; stderr=%s", line, stderr.String())
		}
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("helper did not become ready; stderr=%s", stderr.String())
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
	}()

	if _, err := Inspect(p); err == nil {
		t.Fatal("Inspect succeeded while another process owns the database")
	} else {
		wantCode(t, err, failure.DBLocked)
	}
	if s, err := Open(p); err == nil {
		_ = s.Close()
		t.Fatal("second Open succeeded while another process owns the database")
	} else {
		wantCode(t, err, failure.DBLocked)
	}

	_ = stdin.Close()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("helper exit: %v; stderr=%s", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("helper did not exit after stdin closed")
	}
	if s, err := Open(p); err != nil {
		t.Fatalf("Open after helper exit: %v", err)
	} else {
		_ = s.Close()
	}
}
