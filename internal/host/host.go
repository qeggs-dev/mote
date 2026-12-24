// Package host runs the authoritative mote process: it exclusively owns the
// SQLite database, serves the local HTTP API and performs agent work.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// Options configures a Host process.
type Options struct {
	DBPath          string
	Token           string
	Stdout          io.Writer
	Stderr          io.Writer
	ShutdownTimeout time.Duration

	// Workspace is the Host working directory: operations inside it are
	// pre-authorized, anything outside needs user approval. Empty uses the
	// process cwd. The path is made absolute, symlink-resolved and must be a
	// directory.
	Workspace string
}

// Run owns the database and HTTP listener until ctx is cancelled or an
// authenticated client asks the Host to shut down. It prints exactly one
// ready JSON line to Stdout after the listener is accepting requests; all
// other diagnostics go through the process error output.
func Run(ctx context.Context, opts Options) error {
	if opts.Token == "" {
		return failure.New(failure.EnvMissing, "MOTE_HOST_TOKEN is not set")
	}
	if opts.DBPath == "" {
		return failure.New(failure.Usage, "database path is empty")
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}

	ws := strings.TrimSpace(opts.Workspace)
	if ws == "" {
		wd, werr := os.Getwd()
		if werr != nil {
			return failure.Wrap(failure.Internal, werr, "resolve workspace working directory")
		}
		ws = wd
	}
	workspaceDir, err := workspace.Canonical(ws)
	if err != nil {
		return failure.New(failure.Usage, "invalid workspace: %v", err)
	}

	encrypted, err := store.IsEncryptedFile(opts.DBPath)
	if err != nil {
		return failure.Wrap(failure.DBPathInvalid, err, "inspect database encryption")
	}
	var api *api
	if encrypted {
		// A locked database is waiting for POST /api/v1/unlock before any
		// SQLite connection is opened. /status still works while locked.
		api = newLockedAPI(opts.DBPath, opts.Token, time.Now().UTC())
		api.workdir = workspaceDir
	} else {
		st, err := store.Open(opts.DBPath)
		if err != nil {
			return err
		}
		api = newAPIWithWorkdir(st, opts.Token, time.Now().UTC(), workspaceDir)
	}
	storageClosed := false
	closeStorage := func() {
		if storageClosed {
			return
		}
		storageClosed = true
		if err := api.shutdownStorage(); err != nil {
			_, _ = fmt.Fprintf(opts.Stderr, "mote host: shutdown storage: %v\n", err)
		}
	}
	defer closeStorage()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		closeStorage()
		return failure.Wrap(failure.HostStartFailed, err, "listen on loopback")
	}
	srv := &http.Server{
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	ready := wire.ReadyMessage{Type: "ready", URL: "http://" + ln.Addr().String(), PID: os.Getpid()}
	if err := json.NewEncoder(opts.Stdout).Encode(ready); err != nil {
		_ = srv.Close()
		return failure.Wrap(failure.HostStartFailed, err, "write ready message")
	}
	writeHostBanner(opts.Stderr)

	var runErr error
	select {
	case <-ctx.Done():
	case <-api.shutdownCh:
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = failure.Wrap(failure.HostExited, err, "http server stopped unexpectedly")
		}
	}

	timeout := opts.ShutdownTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		if runErr == nil {
			runErr = failure.Wrap(failure.HostShutdownFailed, err, "shut down http server")
		}
	}
	closeStorage()
	return runErr
}
