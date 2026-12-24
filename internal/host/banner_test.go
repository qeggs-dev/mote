package host

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/wire"
)

type lockedOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *lockedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *lockedOutput) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func TestHostStartPrintsMOTEBannerToStderrWithoutBreakingReadyLine(t *testing.T) {
	out := &lockedOutput{}
	errOut := &lockedOutput{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{DBPath: filepath.Join(t.TempDir(), "banner.db"), Token: testToken, Stdout: out, Stderr: errOut})
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), "\n") && strings.Contains(errOut.String(), "mote - a small local coding agent") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := errOut.String(); !strings.Contains(got, "mote - a small local coding agent") || strings.Count(got, "\n") < 6 {
		t.Fatalf("Host banner missing or malformed on stderr:\n%s", got)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout must remain only the machine-readable ready line, got %d lines: %q", len(lines), out.String())
	}
	var ready wire.ReadyMessage
	if err := json.Unmarshal([]byte(lines[0]), &ready); err != nil || ready.Type != "ready" || ready.URL == "" {
		t.Fatalf("stdout ready line invalid: %q (%v)", lines[0], err)
	}
	if strings.Contains(out.String(), "mote - a small local coding agent") {
		t.Fatal("banner must not be written to stdout")
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Host did not stop after cancel")
	}
}
