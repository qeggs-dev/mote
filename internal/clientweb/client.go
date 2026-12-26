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
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
)

//go:embed page.html
var pageHTML string

//go:embed assets/app.css
var appCSS string

// Foldwing brand mark (original mote artwork) and browser tab icon. The SVG
// is also the source for the PNG/ICO assets embedded in the Windows binary.
//
//go:embed assets/logo.svg
var logoAsset string

//go:embed assets/favicon.ico
var faviconAsset []byte

//go:embed assets/app.js
var appJS string

//go:embed assets/i18n.js
var i18nJS string

// KaTeX is vendored locally (MIT, see assets/vendor/katex.LICENSE.txt) so math
// typesetting works offline. The WebUI uses its MathML output; no webfonts or
// stylesheets are required, which keeps the strict style-src CSP intact.
//
//go:embed assets/vendor/katex.min.js
var katexJS string

//go:embed assets/vendor/katex.LICENSE.txt
var katexLicense string

var pageTemplate = template.Must(template.New("mote-web").Parse(pageHTML))

const cookieName = "mote_web_session"

// Bounds for the best-effort Host registration calls. The browser link is
// registered after the listener is accepting connections and unregistered on
// shutdown; an old Host without /api/v1/webui or a slow Host must never stop
// the WebUI from starting or from exiting.
const (
	webUIRegisterTimeout   = 2 * time.Second
	webUIUnregisterTimeout = time.Second
)

// contentSecurityPolicy keeps every script, style and fetch on this origin and
// forbids inline code and plugins. The page only uses embedded same-origin assets.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// maxJSONBody caps browser request bodies buffered by the WebUI proxy.
const maxJSONBody = 1 << 20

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
	Workspace     string
	SandboxMode   string
}

// Run verifies the Host, then serves a browser chat client on an ephemeral
// loopback port. The printed URL carries a random browser session key which is
// exchanged for an HttpOnly cookie on first visit. The Host bearer token never
// leaves this process; the browser only talks to this server's same-origin API.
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
	webURL := fmt.Sprintf("http://%s/?key=%s", ln.Addr().String(), key)
	// Best-effort: publish the browser login link for this Host instance so
	// CLI /web can print it later. Registration failures (for example an old
	// Host without /api/v1/webui) are ignored: the local WebUI still starts,
	// keeps the printed banner and the browser key never leaves this process
	// except through the authenticated Host registration.
	registerCtx, cancelRegister := context.WithTimeout(ctx, webUIRegisterTimeout)
	_, _ = api.RegisterWebUI(registerCtx, webURL)
	cancelRegister()
	// The Host clears the link only on an exact URL match, so shutting down
	// cannot remove a newer WebUI registration. Use a fresh short context:
	// ctx is normally already cancelled when Run exits.
	defer func() {
		unregisterCtx, cancelUnregister := context.WithTimeout(context.Background(), webUIUnregisterTimeout)
		defer cancelUnregister()
		_ = api.UnregisterWebUI(unregisterCtx, webURL)
	}()
	fmt.Fprintf(opts.Out, "mote web: %s\n", webURL)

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

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
}

// ServeHTTP authenticates every page, asset and browser API with the loopback
// session cookie. Only GET /?key=<key> may exchange the printed key for that
// cookie; everything else fails closed before touching the Host.
func (h *webHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	path := r.URL.Path

	if !h.authorized(r) {
		if r.Method == http.MethodGet && path == "/" {
			q := r.URL.Query()
			if got := q.Get("key"); got != "" && auth.Equal(got, h.key) {
				http.SetCookie(w, &http.Cookie{Name: cookieName, Value: h.key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				// Drop only the one-time key; keep locale and any other query
				// parameters across the exchange (e.g. /?key=...&lang=ja).
				q.Del("key")
				target := "/"
				if encoded := q.Encode(); encoded != "" {
					target += "?" + encoded
				}
				http.Redirect(w, r, target, http.StatusSeeOther)
				return
			}
		}
		if strings.HasPrefix(path, "/api/") {
			writeAPIError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "browser session cookie is missing or invalid"))
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	switch {
	case strings.HasPrefix(path, apiPrefix):
		h.serveAPI(w, r)
	case path == "/":
		h.servePage(w, r)
	case path == "/assets/app.js":
		serveAsset(w, r, "text/javascript; charset=utf-8", appJS)
	case path == "/assets/i18n.js":
		serveAsset(w, r, "text/javascript; charset=utf-8", i18nJS)
	case path == "/assets/app.css":
		serveAsset(w, r, "text/css; charset=utf-8", appCSS)
	case path == "/assets/logo.svg":
		serveAsset(w, r, "image/svg+xml; charset=utf-8", logoAsset)
	case path == "/assets/favicon.ico":
		serveAsset(w, r, "image/x-icon", string(faviconAsset))
	case path == "/assets/vendor/katex.min.js":
		serveAsset(w, r, "text/javascript; charset=utf-8", katexJS)
	case path == "/assets/vendor/katex.LICENSE.txt":
		serveAsset(w, r, "text/plain; charset=utf-8", katexLicense)
	default:
		http.NotFound(w, r)
	}
}

func (h *webHandler) authorized(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && auth.Equal(c.Value, h.key)
}

func serveAsset(w http.ResponseWriter, r *http.Request, contentType, body string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, body)
}

func (h *webHandler) servePage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	data := pageData{WebVersion: version.App}
	status, err := h.api.Status(ctx)
	if err != nil {
		data.Error = "无法连接 Host：" + h.redact(err.Error())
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
	data.Workspace = status.Workspace
	data.SandboxMode = status.SandboxMode
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = pageTemplate.Execute(w, data)
}

// redact removes Host bearer material from text that may reach the browser.
func (h *webHandler) redact(text string) string {
	if token := h.api.Token; token != "" {
		text = strings.ReplaceAll(text, token, "[redacted]")
	}
	return text
}
