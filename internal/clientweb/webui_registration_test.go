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
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// serveWebUI is the fake Host's in-memory /api/v1/webui registry. It mimics the
// real route's bearer/protocol/locked guards (handled by serveHTTP) and its
// compare-and-delete semantics.
func (f *fakeHost) serveWebUI(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.Method {
	case http.MethodGet:
		writeTestJSON(w, http.StatusOK, wire.WebUIResponse{Available: f.webURL() != "", URL: f.webURL()})
	case http.MethodPut:
		var in wire.WebUIURLRequest
		if err := json.Unmarshal(body, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		if !strings.HasPrefix(in.URL, "http://127.0.0.1:") || !strings.Contains(in.URL, "/?key=") {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid WebUI url"))
			return
		}
		f.mu.Lock()
		f.webuiURL = in.URL
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.WebUIResponse{Available: true, URL: in.URL})
	case http.MethodDelete:
		var in wire.WebUIURLRequest
		if err := json.Unmarshal(body, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		f.mu.Lock()
		if in.URL != "" && f.webuiURL == in.URL {
			f.webuiURL = ""
		}
		u := f.webuiURL
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.WebUIResponse{Available: u != "", URL: u})
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed; use GET, PUT, DELETE"))
	}
}

func (f *fakeHost) webURL() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.webuiURL
}

func (f *fakeHost) setWebUIURL(u string) {
	f.mu.Lock()
	f.webuiURL = u
	f.mu.Unlock()
}

// startTestWebUIRun starts Run on an io.Pipe and returns the printed browser
// URL after the banner line arrives. Since Run registers before printing the
// banner, a returned URL is already registered on the fake Host.
func startTestWebUIRun(t *testing.T, serverURL string) (cancel context.CancelFunc, webURL string, errCh <-chan error, pr *io.PipeReader, pw *io.PipeWriter) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw = io.Pipe()
	ch := make(chan error, 1)
	go func() {
		ch <- Run(ctx, Options{HostURL: serverURL, Token: hostSecret, Out: pw})
	}()
	lineCh := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pr).ReadString('\n')
		lineCh <- strings.TrimSpace(line)
	}()
	select {
	case line := <-lineCh:
		if !strings.HasPrefix(line, "mote web: ") {
			cancel()
			t.Fatalf("banner = %q, want \"mote web: <url>\"", line)
		}
		requireNoHostSecret(t, "Run banner", line)
		webURL = strings.TrimPrefix(line, "mote web: ")
		u, err := url.Parse(webURL)
		if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Path != "/" || u.Query().Get("key") == "" {
			cancel()
			t.Fatalf("banner URL = %q: %v", webURL, err)
		}
		return cancel, webURL, ch, pr, pw
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("WebUI did not print its URL")
		return nil, "", nil, nil, nil
	}
}

func waitTestWebUIRun(t *testing.T, errCh <-chan error) {
	t.Helper()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WebUI did not stop after cancel")
	}
}

func testWebUIEvents(host *fakeHost, method string) []hostEvent {
	host.mu.Lock()
	defer host.mu.Unlock()
	var out []hostEvent
	for _, ev := range host.events {
		if ev.Method == method && ev.Path == "/api/v1/webui" {
			out = append(out, ev)
		}
	}
	return out
}

func requireWebUIEvent(t *testing.T, host *fakeHost, method, wantURL string) hostEvent {
	t.Helper()
	events := testWebUIEvents(host, method)
	if len(events) == 0 {
		t.Fatalf("fake Host saw no %s /api/v1/webui request; events=%+v", method, host.eventsSnapshot())
	}
	ev := events[len(events)-1]
	if ev.Auth != "Bearer "+hostSecret {
		t.Errorf("%s Authorization = %q", method, ev.Auth)
	}
	if ev.Proto != version.Current.String() {
		t.Errorf("%s protocol = %q, want %q", method, ev.Proto, version.Current.String())
	}
	var in wire.WebUIURLRequest
	if err := json.Unmarshal([]byte(ev.Body), &in); err != nil {
		t.Fatalf("%s body %q is not a WebUIURLRequest: %v", method, ev.Body, err)
	}
	if in.URL != wantURL {
		t.Errorf("%s registered URL = %q, want %q", method, in.URL, wantURL)
	}
	return ev
}

func TestRunRegistersWebUILinkAndUnregistersOnShutdown(t *testing.T) {
	host := newFakeHost(t)
	cancel, webURL, errCh, pr, pw := startTestWebUIRun(t, host.srv.URL)
	defer pw.Close()
	defer pr.Close()
	defer cancel()

	if got := host.webURL(); got != webURL {
		t.Fatalf("Host registered URL = %q, want printed %q", got, webURL)
	}
	requireWebUIEvent(t, host, http.MethodPut, webURL)

	// A separate authenticated client (the CLI /web path) reads the exact same
	// URL from the Host with no Host bearer ever appearing in it.
	got, err := apiclient.New(host.srv.URL, hostSecret).GetWebUI(context.Background())
	if err != nil || !got.Available || got.URL != webURL {
		t.Fatalf("GetWebUI = %+v, %v; want %q", got, err, webURL)
	}
	requireNoHostSecret(t, "registered URL", webURL)

	// The browser page itself only receives its HttpOnly cookie; the page body
	// does not contain the Host registration URL or browser key.
	parsed, _ := url.Parse(webURL)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jarClient := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := jarClient.Get(webURL)
	if err != nil {
		t.Fatalf("browser GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("browser page = %d: %s", resp.StatusCode, string(body))
	}
	if strings.Contains(string(body), webURL) || strings.Contains(string(body), parsed.Query().Get("key")) {
		t.Fatal("browser page body exposed the registered WebUI URL or browser key")
	}

	cancel()
	waitTestWebUIRun(t, errCh)
	if got := host.webURL(); got != "" {
		t.Fatalf("Host registration survived Run exit: %q", got)
	}
	requireWebUIEvent(t, host, http.MethodDelete, webURL)
}

func TestRunToleratesOldHostWithoutWebUIRoute(t *testing.T) {
	host := newFakeHost(t)
	// Wrap the fake Host so the new registration routes do not exist, as on an
	// older Host binary. All existing routes keep working.
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/webui" {
			http.NotFound(w, r)
			return
		}
		host.serveHTTP(w, r)
	}))
	defer old.Close()

	cancel, webURL, errCh, pr, pw := startTestWebUIRun(t, old.URL)
	defer pw.Close()
	defer pr.Close()
	defer cancel()
	if got := host.webURL(); got != "" {
		t.Fatalf("old Host recorded unexpected registration %q", got)
	}
	// The WebUI still serves its page when registration was rejected with 404.
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	resp, err := client.Get(webURL)
	if err != nil {
		t.Fatalf("browser GET on old Host: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("browser page = %d: %s", resp.StatusCode, string(body))
	}

	cancel()
	waitTestWebUIRun(t, errCh)
}

func TestRunToleratesFailingWebUIRegistration(t *testing.T) {
	host := newFakeHost(t)
	host.failRoute(http.MethodPut, "/api/v1/webui", failure.New(failure.Internal, "registry unavailable"))
	cancel, webURL, errCh, pr, pw := startTestWebUIRun(t, host.srv.URL)
	defer pw.Close()
	defer pr.Close()
	defer cancel()
	if got := host.webURL(); got != "" {
		t.Fatalf("Host recorded a registration despite the injected failure: %q", got)
	}
	_ = webURL
	cancel()
	waitTestWebUIRun(t, errCh)
}

func TestRunUnregisterDoesNotRemoveNewerWebUI(t *testing.T) {
	host := newFakeHost(t)
	cancel, webURL, errCh, pr, pw := startTestWebUIRun(t, host.srv.URL)
	defer pw.Close()
	defer pr.Close()
	defer cancel()
	const newerURL = "http://127.0.0.1:54321/?key=newer-browser-key"
	host.setWebUIURL(newerURL)

	cancel()
	waitTestWebUIRun(t, errCh)
	if got := host.webURL(); got != newerURL {
		t.Fatalf("stale Run exit changed newer registration: got %q, want %q", got, newerURL)
	}
	// The DELETE still carried this Run's exact URL, so the Host could compare.
	requireWebUIEvent(t, host, http.MethodDelete, webURL)
}

func TestRunRegistersWhileHostLocked(t *testing.T) {
	host := newFakeHost(t)
	host.setLocked(true)
	cancel, webURL, errCh, pr, pw := startTestWebUIRun(t, host.srv.URL)
	defer pw.Close()
	defer pr.Close()
	defer cancel()
	if got := host.webURL(); got != webURL {
		t.Fatalf("locked Host registered URL = %q, want printed %q", got, webURL)
	}
	cancel()
	waitTestWebUIRun(t, errCh)
	if got := host.webURL(); got != "" {
		t.Fatalf("locked Host registration survived Run exit: %q", got)
	}
}
