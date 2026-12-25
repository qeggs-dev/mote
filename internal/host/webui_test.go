package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	testWebUIURL1 = "http://127.0.0.1:43210/?key=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testWebUIURL2 = "http://127.0.0.1:43211/?key=fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func webUIBody(t *testing.T, webURL string) wire.WebUIURLRequest {
	t.Helper()
	return wire.WebUIURLRequest{URL: webURL}
}

func decodeWebUIResponse(t *testing.T, w *httptest.ResponseRecorder) wire.WebUIResponse {
	t.Helper()
	var out wire.WebUIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode webui response %q: %v", w.Body.String(), err)
	}
	return out
}

func TestWebUIStartsUnregistered(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	w := jsonCall(t, h, http.MethodGet, "/api/v1/webui", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET unregistered webui = %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", w.Header().Get("Cache-Control"))
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	got := decodeWebUIResponse(t, w)
	if got.Available || got.URL != "" {
		t.Fatalf("unregistered response = %+v, want unavailable and empty url", got)
	}
	if strings.Contains(w.Body.String(), "null") {
		t.Errorf("unregistered response must encode url as an empty string: %s", w.Body.String())
	}
}

func TestWebUIRegisterReplaceAndCompareAndDelete(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	if got := a.currentWebUIURL(); got != "" {
		t.Fatalf("new Host has webui URL %q, want empty", got)
	}

	w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1))
	if w.Code != http.StatusOK {
		t.Fatalf("register webui = %d %s", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL1 {
		t.Fatalf("register response = %+v, want %q", got, testWebUIURL1)
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/webui", nil)
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL1 {
		t.Fatalf("GET after register = %+v, want %q", got, testWebUIURL1)
	}

	// A second WebUI replaces the first registration.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL2))
	if w.Code != http.StatusOK {
		t.Fatalf("replace webui = %d %s", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL2 {
		t.Fatalf("replace response = %+v, want %q", got, testWebUIURL2)
	}

	// The old WebUI shutting down must not clear the newer registration.
	w = jsonCall(t, h, http.MethodDelete, "/api/v1/webui", webUIBody(t, testWebUIURL1))
	if w.Code != http.StatusOK {
		t.Fatalf("stale delete webui = %d %s", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL2 {
		t.Fatalf("stale delete changed registration: %+v, want %q", got, testWebUIURL2)
	}
	if got := a.currentWebUIURL(); got != testWebUIURL2 {
		t.Fatalf("current URL after stale delete = %q, want %q", got, testWebUIURL2)
	}

	// The matching URL clears the registration and reports unavailable.
	w = jsonCall(t, h, http.MethodDelete, "/api/v1/webui", webUIBody(t, testWebUIURL2))
	if w.Code != http.StatusOK {
		t.Fatalf("matching delete webui = %d %s", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); got.Available || got.URL != "" {
		t.Fatalf("matching delete response = %+v, want unavailable", got)
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/webui", nil)
	if got := decodeWebUIResponse(t, w); got.Available || got.URL != "" {
		t.Fatalf("GET after delete = %+v, want unavailable", got)
	}

	// Repeating a matching delete is an idempotent success.
	w = jsonCall(t, h, http.MethodDelete, "/api/v1/webui", webUIBody(t, testWebUIURL2))
	if w.Code != http.StatusOK {
		t.Fatalf("repeated delete webui = %d %s", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); got.Available || got.URL != "" {
		t.Fatalf("repeated delete response = %+v, want unavailable", got)
	}

	// The registration is in memory only: the SQLite file never contains the
	// browser key or link after PUT.
	probe := "http://127.0.0.1:44444/?key=webui-secret-marker-9f3a"
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, probe)); w.Code != http.StatusOK {
		t.Fatalf("probe registration = %d %s", w.Code, w.Body.String())
	}
	if data, err := os.ReadFile(a.dbPath); err == nil {
		if bytes.Contains(data, []byte("webui-secret-marker-9f3a")) {
			t.Fatal("WebUI browser key was persisted in the database file")
		}
		if bytes.Contains(data, []byte("127.0.0.1:44444")) {
			t.Fatal("WebUI URL was persisted in the database file")
		}
	}
}

func TestWebUIURLValidation(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1)); w.Code != http.StatusOK {
		t.Fatalf("seed registration = %d %s", w.Code, w.Body.String())
	}
	longKey := strings.Repeat("a", maxWebUIBrowserKeyLength+1)
	tooLong := "http://127.0.0.1:43210/?key=" + strings.Repeat("a", maxWebUIURLLength)
	invalid := []struct{ name, raw string }{
		{"empty", ""},
		{"blank", "   "},
		{"https scheme", "https://127.0.0.1:43210/?key=abc"},
		{"ftp scheme", "ftp://127.0.0.1:43210/?key=abc"},
		{"scheme missing", "127.0.0.1:43210/?key=abc"},
		{"uppercase scheme", "HTTP://127.0.0.1:43210/?key=abc"},
		{"localhost", "http://localhost:43210/?key=abc"},
		{"other loopback v4", "http://127.0.0.2:43210/?key=abc"},
		{"ipv6 loopback", "http://[::1]:43210/?key=abc"},
		{"all interfaces", "http://0.0.0.0:43210/?key=abc"},
		{"remote host", "http://example.test:43210/?key=abc"},
		{"no port", "http://127.0.0.1/?key=abc"},
		{"port zero", "http://127.0.0.1:0/?key=abc"},
		{"port too large", "http://127.0.0.1:65536/?key=abc"},
		{"port nonnumeric", "http://127.0.0.1:abc/?key=abc"},
		{"port leading zero", "http://127.0.0.1:043210/?key=abc"},
		{"port plus sign", "http://127.0.0.1:+43210/?key=abc"},
		{"path missing slash", "http://127.0.0.1:43210?key=abc"},
		{"other path", "http://127.0.0.1:43210/admin?key=abc"},
		{"encoded path", "http://127.0.0.1:43210/%2f?key=abc"},
		{"empty key", "http://127.0.0.1:43210/?key="},
		{"missing key", "http://127.0.0.1:43210/"},
		{"missing key with other query", "http://127.0.0.1:43210/?lang=ja"},
		{"extra query", "http://127.0.0.1:43210/?key=abc&lang=ja"},
		{"duplicate key", "http://127.0.0.1:43210/?key=abc&key=def"},
		{"userinfo", "http://user@127.0.0.1:43210/?key=abc"},
		{"fragment", "http://127.0.0.1:43210/?key=abc#frag"},
		{"empty fragment marker", "http://127.0.0.1:43210/?key=abc#"},
		{"leading space", " http://127.0.0.1:43210/?key=abc"},
		{"trailing space", "http://127.0.0.1:43210/?key=abc "},
		{"newline", "http://127.0.0.1:43210/?key=abc\n"},
		{"tab in key", "http://127.0.0.1:43210/?key=a%09b"},
		{"space in key", "http://127.0.0.1:43210/?key=a%20b"},
		{"backslash", "http://127.0.0.1:43210\\@evil.test/?key=abc"},
		{"overlong key", "http://127.0.0.1:43210/?key=" + longKey},
		{"overlong url", tooLong},
		{"bad escape", "http://127.0.0.1:43210/?key=%zz"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, tc.raw))
			if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
				t.Fatalf("PUT %q = %d %s, want 400 BAD_REQUEST", tc.raw, w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "key=abc") {
				t.Errorf("PUT error echoed the submitted URL: %s", w.Body.String())
			}
			if got := a.currentWebUIURL(); got != testWebUIURL1 {
				t.Fatalf("invalid PUT changed registration to %q", got)
			}
			w = jsonCall(t, h, http.MethodDelete, "/api/v1/webui", webUIBody(t, tc.raw))
			if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
				t.Fatalf("DELETE %q = %d %s, want 400 BAD_REQUEST", tc.raw, w.Code, w.Body.String())
			}
			if got := a.currentWebUIURL(); got != testWebUIURL1 {
				t.Fatalf("invalid DELETE changed registration to %q", got)
			}
		})
	}

	// Malformed JSON, wrong JSON types and missing DELETE bodies are rejected
	// without touching the current registration.
	for _, tc := range []struct{ name, method, body string }{
		{"put malformed json", http.MethodPut, "{"},
		{"put wrong type", http.MethodPut, "{\"url\":123}"},
		{"put missing url", http.MethodPut, "{}"},
		{"put null url", http.MethodPut, "{\"url\":null}"},
		{"delete no body", http.MethodDelete, ""},
		{"delete malformed json", http.MethodDelete, "{"},
		{"delete missing url", http.MethodDelete, "{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := jsonRequest(t, h, tc.method, "/api/v1/webui", tc.body)
			if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
				t.Fatalf("%s %s = %d %s, want 400 BAD_REQUEST", tc.method, tc.body, w.Code, w.Body.String())
			}
			if got := a.currentWebUIURL(); got != testWebUIURL1 {
				t.Fatalf("rejected request changed registration to %q", got)
			}
		})
	}

	// A valid URL with a different port and shorter key is still accepted.
	valid := "http://127.0.0.1:1/?key=abc"
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, valid)); w.Code != http.StatusOK {
		t.Fatalf("valid minimal URL = %d %s", w.Code, w.Body.String())
	}
	if got := a.currentWebUIURL(); got != valid {
		t.Fatalf("current URL = %q, want %q", got, valid)
	}
}

func TestWebUIMethodsAuthAndProtocol(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1)); w.Code != http.StatusOK {
		t.Fatalf("seed registration = %d %s", w.Code, w.Body.String())
	}

	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodHead} {
		w := jsonCall(t, h, method, "/api/v1/webui", nil)
		if w.Code != http.StatusMethodNotAllowed || errorCode(t, w.Body.Bytes()) != failure.MethodNotAllowed {
			t.Errorf("%s webui = %d %s, want 405 METHOD_NOT_ALLOWED", method, w.Code, w.Body.String())
		}
		if w.Header().Get("Allow") != "GET, PUT, DELETE" {
			t.Errorf("%s Allow = %q, want GET, PUT, DELETE", method, w.Header().Get("Allow"))
		}
	}

	bodies := map[string]any{
		http.MethodGet:    nil,
		http.MethodPut:    webUIBody(t, testWebUIURL2),
		http.MethodDelete: webUIBody(t, testWebUIURL1),
	}
	for method, body := range bodies {
		var rawBody io.Reader
		if body != nil {
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rawBody = bytes.NewReader(data)
		}
		send := func(token, protocol string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "/api/v1/webui", rawBody)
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

		w := send("", version.Current.String())
		if w.Code != http.StatusUnauthorized || errorCode(t, w.Body.Bytes()) != failure.Unauthorized {
			t.Errorf("%s without token = %d %s, want 401 UNAUTHORIZED", method, w.Code, w.Body.String())
		}
		if w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s missing WWW-Authenticate = %q", method, w.Header().Get("WWW-Authenticate"))
		}
		if strings.Contains(w.Body.String(), "43210") || strings.Contains(w.Body.String(), "0123456789abcdef") {
			t.Errorf("%s unauthorized response leaked WebUI URL/key: %s", method, w.Body.String())
		}
		w = send("wrong-token", version.Current.String())
		if w.Code != http.StatusUnauthorized || errorCode(t, w.Body.Bytes()) != failure.Unauthorized {
			t.Errorf("%s wrong token = %d %s", method, w.Code, w.Body.String())
		}
		w = send(testToken, "")
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Errorf("%s without protocol = %d %s, want 400 PROTOCOL_INCOMPATIBLE", method, w.Code, w.Body.String())
		}
		w = send(testToken, "nonsense")
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Errorf("%s malformed protocol = %d %s, want 400 PROTOCOL_INCOMPATIBLE", method, w.Code, w.Body.String())
		}
		w = send(testToken, "99.0.0")
		if w.Code != http.StatusUpgradeRequired || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Errorf("%s incompatible protocol = %d %s, want 426 PROTOCOL_INCOMPATIBLE", method, w.Code, w.Body.String())
		}
		if got := w.Header().Get(wire.ProtocolHeader); got != version.Current.String() {
			t.Errorf("%s 426 X-Mote-Protocol = %q", method, got)
		}
	}
	if got := a.currentWebUIURL(); got != testWebUIURL1 {
		t.Fatalf("rejected auth/protocol requests changed registration to %q", got)
	}
}

func TestWebUIRegistryWorksWhileLockedAndDoesNotChangeLockFlow(t *testing.T) {
	a, _ := newTestAPI(t)
	t.Cleanup(func() { _ = a.shutdownStorage() })
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1)); w.Code != http.StatusOK {
		t.Fatalf("register before lock = %d %s", w.Code, w.Body.String())
	}
	if w := jsonRequest(t, h, http.MethodPut, "/api/v1/security/password", "{\"new_password\":\"s3cret\"}"); w.Code != http.StatusOK {
		t.Fatalf("set password = %d %s", w.Code, w.Body.String())
	}
	if w := jsonRequest(t, h, http.MethodPost, "/api/v1/lock", ""); w.Code != http.StatusOK {
		t.Fatalf("lock = %d %s", w.Code, w.Body.String())
	}

	// Normal protected routes are still locked.
	if w := jsonRequest(t, h, http.MethodGet, "/api/v1/config", ""); w.Code != http.StatusLocked || errorCode(t, w.Body.Bytes()) != failure.Locked {
		t.Fatalf("config while locked = %d %s, want 423 HOST_LOCKED", w.Code, w.Body.String())
	}
	// The WebUI registry remains readable and writable while locked.
	w := jsonCall(t, h, http.MethodGet, "/api/v1/webui", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET webui while locked = %d %s, want 200", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL1 {
		t.Fatalf("GET webui while locked = %+v, want %q", got, testWebUIURL1)
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL2))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT webui while locked = %d %s, want 200", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != testWebUIURL2 {
		t.Fatalf("PUT webui while locked = %+v, want %q", got, testWebUIURL2)
	}
	w = jsonCall(t, h, http.MethodDelete, "/api/v1/webui", webUIBody(t, testWebUIURL2))
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE webui while locked = %d %s, want 200", w.Code, w.Body.String())
	}
	if got := decodeWebUIResponse(t, w); got.Available || got.URL != "" {
		t.Fatalf("DELETE webui while locked = %+v, want unavailable", got)
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1))
	if w.Code != http.StatusOK {
		t.Fatalf("re-register webui while locked = %d %s", w.Code, w.Body.String())
	}

	// Unlock still works and the in-memory registration survives it.
	if w := jsonRequest(t, h, http.MethodPost, "/api/v1/unlock", "{\"password\":\"s3cret\"}"); w.Code != http.StatusOK {
		t.Fatalf("unlock = %d %s", w.Code, w.Body.String())
	}
	if w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil); w.Code != http.StatusOK {
		t.Fatalf("config after unlock = %d %s", w.Code, w.Body.String())
	}
	if got := a.currentWebUIURL(); got != testWebUIURL1 {
		t.Fatalf("registration after unlock = %q, want %q", got, testWebUIURL1)
	}
}

func TestWebUIRegistryConcurrentAccess(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, testWebUIURL1)); w.Code != http.StatusOK {
		t.Fatalf("seed registration = %d %s", w.Code, w.Body.String())
	}

	const workers = 8
	const rounds = 25
	allowed := map[string]bool{"": true, testWebUIURL1: true}
	var allowedMu sync.Mutex
	errs := make(chan error, workers*rounds*3)
	var wg sync.WaitGroup
	do := func(method, webURL string) (*httptest.ResponseRecorder, error) {
		var body io.Reader
		if method == http.MethodPut || method == http.MethodDelete {
			data, err := json.Marshal(wire.WebUIURLRequest{URL: webURL})
			if err != nil {
				return nil, err
			}
			body = bytes.NewReader(data)
		}
		r := httptest.NewRequest(method, "/api/v1/webui", body)
		r.Header.Set("Authorization", "Bearer "+testToken)
		r.Header.Set(wire.ProtocolHeader, version.Current.String())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w, nil
	}
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				u := fmt.Sprintf("http://127.0.0.1:%d/?key=worker%dround%d", 50000+(g*100+i)%1000, g, i)
				allowedMu.Lock()
				allowed[u] = true
				allowedMu.Unlock()

				w, err := do(http.MethodGet, "")
				if err != nil {
					errs <- err
					return
				}
				var got wire.WebUIResponse
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
					errs <- fmt.Errorf("concurrent GET status=%d body=%s err=%v", w.Code, w.Body.String(), err)
					return
				}
				if got.Available != (got.URL != "") {
					errs <- fmt.Errorf("inconsistent GET response: %+v", got)
					return
				}
				allowedMu.Lock()
				ok := allowed[got.URL]
				allowedMu.Unlock()
				if !ok {
					errs <- fmt.Errorf("GET returned a URL that was never registered: %q", got.URL)
					return
				}

				w, err = do(http.MethodPut, u)
				if err != nil {
					errs <- err
					return
				}
				if w.Code != http.StatusOK {
					errs <- fmt.Errorf("concurrent PUT %q status=%d body=%s", u, w.Code, w.Body.String())
					return
				}
				var put wire.WebUIResponse
				if err := json.Unmarshal(w.Body.Bytes(), &put); err != nil || !put.Available || put.URL != u {
					errs <- fmt.Errorf("concurrent PUT response = %+v err=%v, want %q", put, err, u)
					return
				}

				w, err = do(http.MethodDelete, u)
				if err != nil {
					errs <- err
					return
				}
				if w.Code != http.StatusOK {
					errs <- fmt.Errorf("concurrent DELETE %q status=%d body=%s", u, w.Code, w.Body.String())
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	// A single writer restores a deterministic final state.
	const finalURL = "http://127.0.0.1:55555/?key=final"
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/webui", webUIBody(t, finalURL)); w.Code != http.StatusOK {
		t.Fatalf("final registration = %d %s", w.Code, w.Body.String())
	}
	w := jsonCall(t, h, http.MethodGet, "/api/v1/webui", nil)
	if got := decodeWebUIResponse(t, w); !got.Available || got.URL != finalURL {
		t.Fatalf("final GET = %+v, want %q", got, finalURL)
	}
}
