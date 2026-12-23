// Package host runs the authoritative mote process: it exclusively owns the
// SQLite database, serves the local HTTP API and performs agent work.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

// Options configures a Host process.
type Options struct {
	DBPath          string
	Token           string
	Stdout          io.Writer
	Stderr          io.Writer
	ShutdownTimeout time.Duration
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

	st, err := store.Open(opts.DBPath)
	if err != nil {
		return err
	}
	closed := false
	closeStore := func() {
		if !closed {
			closed = true
			_ = st.Close()
		}
	}
	defer closeStore()

	api := newAPI(st, opts.Token, time.Now().UTC())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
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
	return runErr
}
