// Package clientweb implements mote's built-in loopback WebUI Client.
package clientweb

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
)

//go:embed page.html
var pageHTML string

var pageTemplate = template.Must(template.New("mote-web").Parse(pageHTML))

const cookieName = "mote_web_session"

// Options holds the WebUI Client's injected environment and output stream.
type Options struct {
	HostURL string
	Token   string
	Out     io.Writer
}

type pageData struct {
	Error         string
	HostVersion   string
	Protocol      string
	SchemaVersion int
	HostPID       int
	StartedAt     string
	WebVersion    string
}

// Run verifies the Host, then serves a browser dashboard on an ephemeral
// loopback port. The printed URL carries a random browser session key which
// is exchanged for an HttpOnly cookie on first visit. The Host bearer token
// never leaves this process.
func Run(ctx context.Context, opts Options) error {
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	hostURL := opts.HostURL
	if hostURL == "" {
		hostURL = os.Getenv("MOTE_HOST_URL")
	}
	token := opts.Token
	if token == "" {
		token = os.Getenv("MOTE_HOST_TOKEN")
	}
	if hostURL == "" || token == "" {
		return failure.New(failure.EnvMissing, "MOTE_HOST_URL and MOTE_HOST_TOKEN must be set by Starter")
	}

	api := apiclient.New(hostURL, token)
	if _, err := api.Handshake(ctx); err != nil {
		return err
	}
	if _, err := api.Status(ctx); err != nil {
		return err
	}
	key, err := auth.GenerateToken()
	if err != nil {
		return failure.Wrap(failure.Internal, err, "create browser session key")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return failure.Wrap(failure.Internal, err, "listen for WebUI")
	}
	srv := &http.Server{Handler: newHandler(key, api), ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	fmt.Fprintf(opts.Out, "mote web: http://%s/?key=%s\n", ln.Addr().String(), key)

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = failure.Wrap(failure.Internal, err, "WebUI server stopped")
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		if runErr == nil {
			runErr = failure.Wrap(failure.Internal, err, "shut down WebUI server")
		}
	}
	return runErr
}

type webHandler struct {
	key string
	api *apiclient.Client
}

func newHandler(key string, api *apiclient.Client) http.Handler {
	return &webHandler{key: key, api: api}
}

func (h *webHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")

	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		if got := r.URL.Query().Get("key"); got != "" && auth.Equal(got, h.key) {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: h.key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	data := pageData{WebVersion: version.App}
	status, err := h.api.Status(ctx)
	if err != nil {
		data.Error = "无法连接 Host：" + err.Error()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_ = pageTemplate.Execute(w, data)
		return
	}
	data.HostVersion = status.Version
	data.Protocol = status.Protocol.String()
	data.SchemaVersion = status.SchemaVersion
	data.HostPID = status.PID
	data.StartedAt = status.StartedAt
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = pageTemplate.Execute(w, data)
}

func (h *webHandler) authorized(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && auth.Equal(c.Value, h.key)
}
