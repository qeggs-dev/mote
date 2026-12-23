package host

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const testToken = "test-token-0123456789"

func newTestAPI(t *testing.T) (*api, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return newAPI(st, testToken, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)), st
}

func request(t *testing.T, h http.Handler, method, path, token, protocol string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if protocol != "" {
		r.Header.Set(wire.ProtocolHeader, protocol)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func errorCode(t *testing.T, body []byte) failure.Code {
	t.Helper()
	e, ok := failure.ParseJSON(body)
	if !ok {
		t.Fatalf("not a failure envelope: %s", body)
	}
	return e.Code
}

func TestVersionIsPublic(t *testing.T) {
	a, _ := newTestAPI(t)
	w := request(t, a.Handler(), http.MethodGet, "/version", "", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control=%q", w.Header().Get("Cache-Control"))
	}
	var v wire.VersionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Version != version.App || v.Protocol != version.Current {
		t.Fatalf("version body = %+v", v)
	}
}

func TestProtectedEndpointsRequireTokenAndProtocol(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	for _, path := range []string{"/api/v1/status", "/api/v1/shutdown"} {
		method := http.MethodGet
		if path == "/api/v1/shutdown" {
			method = http.MethodPost
		}
		w := request(t, h, method, path, "", version.Current.String())
		if w.Code != 401 || errorCode(t, w.Body.Bytes()) != failure.Unauthorized {
			t.Fatalf("%s without token: %d %s", path, w.Code, w.Body.String())
		}
		if w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("missing WWW-Authenticate: %v", w.Header())
		}
		w = request(t, h, method, path, "wrong", version.Current.String())
		if w.Code != 401 {
			t.Fatalf("%s wrong token: %d", path, w.Code)
		}
		w = request(t, h, method, path, testToken, "")
		if w.Code != 400 || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Fatalf("%s without protocol: %d %s", path, w.Code, w.Body.String())
		}
		w = request(t, h, method, path, testToken, "nonsense")
		if w.Code != 400 {
			t.Fatalf("%s malformed protocol: %d", path, w.Code)
		}
		w = request(t, h, method, path, testToken, "99.0.0")
		if w.Code != 426 || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Fatalf("%s incompatible protocol: %d %s", path, w.Code, w.Body.String())
		}
		if got := w.Header().Get(wire.ProtocolHeader); got != version.Current.String() {
			t.Fatalf("426 protocol header = %q", got)
		}
		w = request(t, h, method, path, testToken, "0.9.0")
		if w.Code != 426 {
			t.Fatalf("%s newer minor requirement: %d", path, w.Code)
		}
	}
}

func TestStatusAndShutdown(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	w := request(t, h, http.MethodGet, "/api/v1/status", testToken, version.Current.String())
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var st wire.StatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Status != "ok" || st.PID != os.Getpid() || st.SchemaVersion != store.SchemaVersion || st.Version != version.App {
		t.Fatalf("status = %+v", st)
	}
	if st.StartedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("started_at = %q", st.StartedAt)
	}

	select {
	case <-a.shutdownCh:
		t.Fatal("shutdown requested too early")
	default:
	}
	w = request(t, h, http.MethodPost, "/api/v1/shutdown", testToken, version.Current.String())
	if w.Code != 202 {
		t.Fatalf("shutdown status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "shutting_down") {
		t.Fatalf("shutdown body = %s", w.Body.String())
	}
	select {
	case <-a.shutdownCh:
	default:
		t.Fatal("shutdown channel was not closed")
	}
	w = request(t, h, http.MethodPost, "/api/v1/shutdown", testToken, version.Current.String())
	if w.Code != 202 {
		t.Fatalf("second shutdown: %d", w.Code)
	}
}

func TestUnknownPathAndMethod(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	w := request(t, h, http.MethodGet, "/nope", "", "")
	if w.Code != 404 || errorCode(t, w.Body.Bytes()) != failure.NotFound {
		t.Fatalf("404: %d %s", w.Code, w.Body.String())
	}
	w = request(t, h, http.MethodPost, "/version", "", "")
	if w.Code != 405 || errorCode(t, w.Body.Bytes()) != failure.MethodNotAllowed {
		t.Fatalf("405: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("Allow = %q", w.Header().Get("Allow"))
	}
}

func TestRunReportsReadyAndClosesCleanly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "host.db")
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, Options{DBPath: p, Token: testToken, Stdout: pw, Stderr: io.Discard, ShutdownTimeout: 3 * time.Second})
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
		t.Fatal("Host did not report ready")
	}
	var ready wire.ReadyMessage
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatalf("ready line %q: %v", line, err)
	}
	if ready.Type != "ready" || !strings.HasPrefix(ready.URL, "http://127.0.0.1:") || ready.PID != os.Getpid() {
		t.Fatalf("ready = %+v", ready)
	}
	client := apiclient.New(ready.URL, testToken)
	if _, err := client.Handshake(context.Background()); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if st, err := client.Status(context.Background()); err != nil || st.SchemaVersion != store.SchemaVersion {
		t.Fatalf("status = %+v, %v", st, err)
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
	st, err := store.Open(p)
	if err != nil {
		t.Fatalf("database still locked after Host exit: %v", err)
	}
	_ = st.Close()
}
