package clientweb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func newModelsWebClient(t *testing.T) (*fakeHost, *webClient) {
	t.Helper()
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	return host, newWebClient(t, h)
}

func TestModelsProxyForwardsRequestAndReturnsModels(t *testing.T) {
	host, c := newModelsWebClient(t)
	const key = "sk-browser-model-list-secret"
	body := `{"base_url":"https://llm.example.test/v1","protocol":"openai","api_key":"` + key + `"}`
	w := c.write(http.MethodPost, "/api/ui/config/models", body)
	if w.Code != http.StatusOK {
		t.Fatalf("model list proxy = %d %s, want 200", w.Code, w.Body.String())
	}
	var out wire.ModelListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode model list response: %v", err)
	}
	if strings.Join(out.Models, ",") != "fake-model-a,fake-model-b" {
		t.Errorf("models = %v", out.Models)
	}
	if strings.Contains(w.Body.String(), key) {
		t.Error("browser response leaked the submitted API key")
	}
	ev := host.lastEvent()
	if ev.Method != http.MethodPost || ev.Path != "/api/v1/config/models" || ev.Auth != "Bearer "+hostSecret {
		t.Fatalf("Host request = %+v", ev)
	}
	var sent wire.ModelListRequest
	if err := json.Unmarshal([]byte(ev.Body), &sent); err != nil {
		t.Fatalf("Host request body: %v (%s)", err, ev.Body)
	}
	if sent.BaseURL != "https://llm.example.test/v1" || sent.Protocol != "openai" || sent.APIKey != key {
		t.Errorf("forwarded Host body = %+v", sent)
	}
}

func TestModelsProxyReusesSavedKeyWithoutEcho(t *testing.T) {
	host, c := newModelsWebClient(t)
	w := c.write(http.MethodPost, "/api/ui/config/models", `{"base_url":"https://llm.example.test/v1","protocol":"openai"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reuse request = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), host.fakeAPIKeyForTest()) {
		t.Error("browser response leaked the saved key")
	}
}

func (f *fakeHost) fakeAPIKeyForTest() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.apiKey
}

func TestModelsProxyCSRFAndCookieBoundary(t *testing.T) {
	host, c := newModelsWebClient(t)
	const validBody = `{"base_url":"https://llm.example.test/v1","protocol":"openai","api_key":"sk-csrf-secret"}`

	// Missing X-Mote-Web: 1 is rejected before the Host is called.
	before := host.eventCount()
	w := c.do(http.MethodPost, "/api/ui/config/models", validBody, nil)
	if w.Code != http.StatusForbidden || responseErrorCode(t, w) != string(codeForbidden) {
		t.Errorf("missing write header = %d %s, want 403 FORBIDDEN", w.Code, w.Body.String())
	}
	// Cross-origin metadata is rejected.
	w = c.do(http.MethodPost, "/api/ui/config/models", validBody, map[string]string{
		"X-Mote-Web": "1", "Origin": "http://evil.example", "Sec-Fetch-Site": "same-origin",
	})
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-origin = %d %s, want 403", w.Code, w.Body.String())
	}
	w = c.do(http.MethodPost, "/api/ui/config/models", validBody, map[string]string{
		"X-Mote-Web": "1", "Sec-Fetch-Site": "cross-site",
	})
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site fetch = %d %s, want 403", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("rejected write requests reached the Host")
	}

	// No session cookie: 401 before touching the Host or parsing the body.
	anon, err := http.NewRequest(http.MethodPost, "/api/ui/config/models", strings.NewReader(validBody))
	if err != nil {
		t.Fatal(err)
	}
	anon.Header.Set("Content-Type", "application/json")
	anon.Header.Set("X-Mote-Web", "1")
	anon.Header.Set("Origin", "http://example.com")
	anon.Header.Set("Sec-Fetch-Site", "same-origin")
	rw := httptest.NewRecorder()
	c.h.ServeHTTP(rw, anon)
	if rw.Code != http.StatusUnauthorized || responseErrorCode(t, rw) != string(failure.Unauthorized) {
		t.Errorf("no cookie = %d %s, want 401 UNAUTHORIZED", rw.Code, rw.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("unauthenticated model list request reached the Host")
	}

	// GET is not a valid model-list method.
	w = c.get("/api/ui/config/models")
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET models = %d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	// Malformed JSON is a 400 that never reaches the Host.
	w = c.write(http.MethodPost, "/api/ui/config/models", "{nope")
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("malformed body = %d %s", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("malformed model list requests reached the Host")
	}
}

func TestModelsProxyErrorMappingAndRedaction(t *testing.T) {
	host, c := newModelsWebClient(t)
	const key = "sk-proxy-error-secret-xyz"
	body := `{"base_url":"https://llm.example.test/v1","protocol":"openai","api_key":"` + key + `"}`

	host.failRoute("POST", "/api/v1/config/models", failure.New(failure.Internal, "provider echoed %s and bearer %s", key, hostSecret))
	w := c.write(http.MethodPost, "/api/ui/config/models", body)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("host internal error = %d %s, want 502", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), key) {
		t.Errorf("relayed error leaked the API key: %s", w.Body.String())
	}
	requireNoHostSecret(t, "model list error", w.Body.String())
	if !strings.Contains(w.Body.String(), "[REDACTED]") {
		t.Errorf("relayed error should show redaction: %s", w.Body.String())
	}

	// Dedicated model-list codes keep their machine-readable code and status.
	for _, tc := range []struct {
		code   failure.Code
		status int
	}{
		{codeModelListFailed, http.StatusBadGateway},
		{codeModelListEmpty, http.StatusBadGateway},
		{codeModelListTimeout, http.StatusGatewayTimeout},
	} {
		host.failRoute("POST", "/api/v1/config/models", failure.New(tc.code, "catalog failure"))
		w = c.write(http.MethodPost, "/api/ui/config/models", body)
		if w.Code != tc.status || responseErrorCode(t, w) != string(tc.code) {
			t.Errorf("%s = %d %s, want %d %s", tc.code, w.Code, w.Body.String(), tc.status, tc.code)
		}
	}

	// A Host error object containing the key is redacted in the relayed message.
	host.failRoute("POST", "/api/v1/config/models", failure.New(failure.BadRequest, "api_key is required unless base_url and protocol match the saved configuration"))
	w = c.write(http.MethodPost, "/api/ui/config/models", body)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("host bad request = %d %s", w.Code, w.Body.String())
	}

	// Locked Host errors map to 423 HOST_LOCKED.
	host.failRoute("POST", "/api/v1/config/models", nil)
	host.setLocked(true)
	w = c.write(http.MethodPost, "/api/ui/config/models", body)
	if w.Code != http.StatusLocked || responseErrorCode(t, w) != string(failure.Locked) {
		t.Errorf("locked model list = %d %s, want 423 HOST_LOCKED", w.Code, w.Body.String())
	}
}

func TestModelsProxyRedactsSecretFromModelIDs(t *testing.T) {
	host, c := newModelsWebClient(t)
	const key = "sk-model-id-proxy-secret"
	host.mu.Lock()
	host.models = []string{key, "safe-model"}
	host.mu.Unlock()
	w := c.write(http.MethodPost, "/api/ui/config/models", `{"base_url":"https://llm.example.test/v1","protocol":"openai","api_key":"`+key+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("model list = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), key) {
		t.Errorf("proxy relayed a model id containing the API key: %s", w.Body.String())
	}
	var out wire.ModelListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if strings.Join(out.Models, ",") != "[REDACTED],safe-model" {
		t.Errorf("models = %v, want redacted secret plus safe-model", out.Models)
	}
}
