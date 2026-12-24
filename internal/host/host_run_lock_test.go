package host

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestRunStartsLockedForEncryptedDBAndReencryptsOnShutdown(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "host.db")
	ctx := context.Background()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.CreateSession(ctx, "survives lock and restart")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.EncryptDatabaseFile(dbPath, "pw-123"); err != nil {
		t.Fatal(err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	defer pw.Close()
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(runCtx, Options{DBPath: dbPath, Token: testToken, Stdout: pw, Stderr: io.Discard, ShutdownTimeout: 3 * time.Second})
	}()
	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pr).ReadString('\n')
		lineCh <- strings.TrimSpace(line)
	}()
	var line string
	select {
	case line = <-lineCh:
	case <-time.After(10 * time.Second):
		t.Fatal("locked Host did not report ready")
	}
	var ready wire.ReadyMessage
	if err := json.Unmarshal([]byte(line), &ready); err != nil || ready.Type != "ready" || ready.URL == "" {
		t.Fatalf("ready line = %q (%v)", line, err)
	}
	client := apiclient.New(ready.URL, testToken)
	status, err := client.Status(ctx)
	if err != nil || !status.Locked {
		t.Fatalf("locked startup status = %+v, %v", status, err)
	}
	if _, err := client.GetConfig(ctx); failure.CodeOf(err) != failure.Locked {
		t.Fatalf("config while locked error = %v, want HOST_LOCKED", err)
	}
	if _, err := client.Unlock(ctx, "wrong"); failure.CodeOf(err) != failure.Unauthorized {
		t.Fatalf("wrong unlock error = %v, want UNAUTHORIZED", err)
	}
	if _, err := client.Unlock(ctx, "pw-123"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	status, err = client.Status(ctx)
	if err != nil || status.Locked {
		t.Fatalf("unlocked status = %+v, %v", status, err)
	}
	sessions, err := client.ListSessions(ctx)
	if err != nil || len(sessions) == 0 || sessions[0].ID != sess.ID {
		t.Fatalf("sessions after unlock = %+v, %v", sessions, err)
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Host did not stop after cancel")
	}
	enc, err := store.IsEncryptedFile(dbPath)
	if err != nil || !enc {
		t.Fatalf("shutdown with password did not re-encrypt DB: enc=%v err=%v", enc, err)
	}
	if err := store.DecryptDatabaseFile(dbPath, "pw-123"); err != nil {
		t.Fatalf("decrypt after shutdown: %v", err)
	}
	check, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("database unreadable after decrypt: %v", err)
	}
	if _, err := check.GetSession(context.Background(), sess.ID); err != nil {
		t.Fatalf("session missing after shutdown/encrypt: %v", err)
	}
	_ = check.Close()
}
