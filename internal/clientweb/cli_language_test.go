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

// testNormalizeCLILanguage mirrors the Host's canonicalization for the fake
// Host used by clientweb tests.
func testNormalizeCLILanguage(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "en", true
	}
	switch trimmed {
	case "zh-cn":
		return "zh-CN", true
	case "zh-tw":
		return "zh-TW", true
	case "pt-br":
		return "pt-BR", true
	case "en", "ja", "ko", "es", "fr", "de", "it", "ru", "vi":
		return trimmed, true
	}
	return "", false
}

func (f *fakeHost) cliLanguageSnapshot() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cliLanguage
}

func TestConfigCLILanguageProxyRoundTrip(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// GET config exposes the global cli_language field with default en.
	w := c.get("/api/ui/config")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"cli_language":"en"`) {
		t.Fatalf("GET config = %d %s, want cli_language en", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || cfg.CLILanguage != "en" {
		t.Fatalf("default config cli_language = %q (err=%v), want en", cfg.CLILanguage, err)
	}

	// PUT forwards the optional pointer field and returns the canonical value.
	body := `{"base_url":"https://llm.example.test/v1","model":"test-model","cli_language":"JA"}`
	w = c.write(http.MethodPut, "/api/ui/config", body)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT cli_language = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || cfg.CLILanguage != "ja" {
		t.Fatalf("PUT config cli_language = %q (err=%v), want ja", cfg.CLILanguage, err)
	}
	if got := host.cliLanguageSnapshot(); got != "ja" {
		t.Fatalf("Host persisted cli_language = %q, want ja", got)
	}
	if ev := host.lastEvent(); ev.Method != http.MethodPut || ev.Path != "/api/v1/config" || !strings.Contains(ev.Body, `"cli_language":"JA"`) {
		t.Errorf("Host PUT body did not forward cli_language: %+v", ev)
	}

	// An old client that omits cli_language must not overwrite it.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://llm.example.test/v2","model":"test-model-2"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("old-style PUT = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || cfg.CLILanguage != "ja" || cfg.Model != "test-model-2" {
		t.Fatalf("old-style PUT changed cli_language: %+v (err=%v)", cfg, err)
	}

	// Invalid codes are rejected by the Host and relayed as 400 BAD_REQUEST.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://llm.example.test/v2","model":"test-model-2","cli_language":"klingon"}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Fatalf("invalid cli_language proxy = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if got := host.cliLanguageSnapshot(); got != "ja" {
		t.Fatalf("invalid cli_language changed Host state: %q", got)
	}

	// A blank value resets the global setting to the default en.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://llm.example.test/v2","model":"test-model-2","cli_language":"  "}`)
	if w.Code != http.StatusOK {
		t.Fatalf("blank cli_language = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || cfg.CLILanguage != "en" {
		t.Fatalf("blank cli_language = %q (err=%v), want en", cfg.CLILanguage, err)
	}
}

func TestConfigCLILanguageProxyRequiresCookieAndCSRF(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)
	body := `{"base_url":"https://llm.example.test/v1","model":"test-model","cli_language":"ja"}`
	before := host.eventCount()
	w := c.do(http.MethodPut, "/api/ui/config", body, nil)
	if w.Code != http.StatusForbidden || responseErrorCode(t, w) != string(codeForbidden) {
		t.Errorf("PUT config without X-Mote-Web = %d %s", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("CSRF-rejected config write reached the Host")
	}
	// GET config is also cookie-protected (handled by the generic auth test, kept
	// here as a reminder that cli_language is part of the same protected route).
	r := httptest.NewRequest(http.MethodGet, "/api/ui/config", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Errorf("GET config without cookie = %d, want 401", rw.Code)
	}
}
