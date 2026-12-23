package clientweb

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	hostSecret  = "host-secret-token"
	browserKey  = "browser-key-0123456789"
	fakeHostVer = "0.1.0-test"
	fakeHostPID = 4242
)

func fakeHost(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: fakeHostVer, Protocol: version.Current})
		case "/api/v1/status":
			if r.Header.Get("Authorization") != "Bearer "+hostSecret || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.StatusResponse{Status: "ok", PID: fakeHostPID, Version: fakeHostVer, Protocol: version.Current, SchemaVersion: 1, StartedAt: "2026-01-02T03:04:05Z"})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestHandlerRequiresBrowserKeyAndHidesHostToken(t *testing.T) {
	srv := fakeHost(t)
	defer srv.Close()
	h := newHandler(browserKey, apiclient.New(srv.URL, hostSecret))

	get := func(target string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := get("/", nil); w.Code != http.StatusForbidden {
		t.Fatalf("no cookie = %d", w.Code)
	}
	if w := get("/?key=wrong", nil); w.Code != http.StatusForbidden {
		t.Fatalf("wrong key = %d", w.Code)
	}
	w := get("/?key="+browserKey, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("key exchange = %d location=%q", w.Code, w.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie = %+v", cookie)
	}

	w = get("/", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("authed GET = %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{fakeHostVer, "Host 已连接", "4242", "Schema 版本", "2026-01-02T03:04:05Z"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	for _, secret := range []string{hostSecret, "MOTE_HOST_TOKEN"} {
		if strings.Contains(body, secret) {
			t.Fatalf("WebUI page leaked Host token material %q", secret)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("CSP = %q", csp)
	}

	r := httptest.NewRequest(http.MethodGet, "/other", nil)
	r.AddCookie(cookie)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("other path = %d", rw.Code)
	}
	r = httptest.NewRequest(http.MethodPost, "/", nil)
	r.AddCookie(cookie)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d", rw.Code)
	}
}

func TestRunPrintsLoopbackURLAndServesPage(t *testing.T) {
	srv := fakeHost(t)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pr, pw := io.Pipe()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{HostURL: srv.URL, Token: hostSecret, Out: pw})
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
		t.Fatal("WebUI did not print its URL")
	}
	if !strings.HasPrefix(line, "mote web: ") {
		t.Fatalf("banner = %q", line)
	}
	webURL := strings.TrimPrefix(line, "mote web: ")
	u, err := url.Parse(webURL)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Query().Get("key") == "" {
		t.Fatalf("web URL = %q: %v", webURL, err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := client.Get(webURL)
	if err != nil {
		t.Fatalf("browser GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), fakeHostVer) {
		t.Fatalf("page = %d: %s", resp.StatusCode, string(body))
	}
	if strings.Contains(string(body), hostSecret) {
		t.Fatal("WebUI page leaked Host token")
	}
	if len(jar.Cookies(u)) == 0 {
		t.Fatal("browser session cookie was not stored")
	}
	if resp.Request.URL.String() != "http://"+u.Host+"/" {
		t.Fatalf("browser was not redirected to clean URL: %s", resp.Request.URL)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WebUI did not stop after cancel")
	}
}

func TestRunMissingEnvironment(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	err := Run(context.Background(), Options{Out: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "MOTE_HOST_URL") {
		t.Fatalf("missing env error = %v", err)
	}
}
