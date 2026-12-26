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

const providerTestKey = "sk-provider-proxy-secret-4a7c"

func (f *fakeHost) providerAPIKey(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if idx := f.providerIndexLocked(id); idx >= 0 {
		return f.providers[idx].APIKey
	}
	return ""
}

func (f *fakeHost) providerCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.providers)
}

func (f *fakeHost) activeProviderIDSnapshot() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activeProviderID
}

// providerJSON builds a provider/config write body from alternating key/value
// pairs so the tests never hand-quote JSON.
func providerJSON(t *testing.T, kv ...any) string {
	t.Helper()
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return string(b)
}

func decodeProviderList(t *testing.T, w *httptest.ResponseRecorder) wire.ProviderListResponse {
	t.Helper()
	var out wire.ProviderListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode provider list: %v; body=%s", err, w.Body.String())
	}
	return out
}

func decodeProviderResponse(t *testing.T, w *httptest.ResponseRecorder) wire.ProviderResponse {
	t.Helper()
	var out wire.ProviderResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode provider response: %v; body=%s", err, w.Body.String())
	}
	return out
}

func decodeConfigResponse(t *testing.T, w *httptest.ResponseRecorder) wire.ConfigResponse {
	t.Helper()
	var out wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode config response: %v; body=%s", err, w.Body.String())
	}
	return out
}

// TestProvidersProxyListCreateUpdateActivateDelete drives every browser
// provider route against the in-memory fake Host and pins the contract:
// redacted list/active, create, activate, update (blank key keeps the saved
// key, clear_api_key clears it), delete fallback and top-level config sync.
func TestProvidersProxyListCreateUpdateActivateDelete(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// GET list: one migrated default provider with the active flag.
	w := c.get("/api/ui/providers")
	if w.Code != http.StatusOK {
		t.Fatalf("GET providers = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), fakeAPIKey) || strings.Contains(w.Body.String(), "\"api_key\"") {
		t.Fatalf("provider list leaked an API key: %s", w.Body.String())
	}
	list := decodeProviderList(t, w)
	if len(list.Providers) != 1 || list.ActiveProviderID != "default" {
		t.Fatalf("initial providers = %+v", list)
	}
	p0 := list.Providers[0]
	if p0.ID != "default" || p0.Name != "Default" || !p0.Active || !p0.APIKeySet || p0.Model != "test-model" {
		t.Fatalf("initial provider = %+v", p0)
	}

	// POST create (activate false): new provider exists but active stays default.
	createBody := providerJSON(t, "name", "Anthropic", "protocol", "anthropic",
		"base_url", "https://claude.example.test/v1", "model", "claude-test",
		"api_key", providerTestKey, "reasoning_effort", "medium")
	w = c.write(http.MethodPost, "/api/ui/providers", createBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST providers = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), providerTestKey) {
		t.Fatalf("create response leaked the submitted API key: %s", w.Body.String())
	}
	created := decodeProviderResponse(t, w)
	newID := created.Provider.ID
	if newID == "" || newID == "default" || strings.ContainsAny(newID, "/ ?#") {
		t.Fatalf("created provider id = %q, want URL-safe generated id", newID)
	}
	if created.Provider.Active || created.ActiveProviderID != "default" || len(created.Providers) != 2 {
		t.Fatalf("create response = %+v", created)
	}
	if !created.Provider.APIKeySet || created.Provider.ReasoningEffort != "medium" || created.Provider.Protocol != "anthropic" {
		t.Fatalf("created provider = %+v", created.Provider)
	}
	if got := host.providerAPIKey(newID); got != providerTestKey {
		t.Fatalf("Host stored API key = %q, want submitted key", got)
	}
	// Duplicate name (case-insensitive) is a conflict; invalid fields are 400.
	dupBody := providerJSON(t, "name", "anthropic", "protocol", "anthropic",
		"base_url", "https://claude.example.test/v1", "model", "claude-test")
	w = c.write(http.MethodPost, "/api/ui/providers", dupBody)
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("duplicate provider name = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	badBody := providerJSON(t, "name", "", "protocol", "openai", "base_url", "https://x.example/v1", "model", "m")
	w = c.write(http.MethodPost, "/api/ui/providers", badBody)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Fatalf("empty provider name = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if host.providerCount() != 2 {
		t.Fatalf("rejected creates changed the provider count: %d", host.providerCount())
	}

	// Activate: response + GET config top-level fields follow the new provider.
	w = c.write(http.MethodPost, "/api/ui/providers/"+newID+"/activate", "")
	if w.Code != http.StatusOK {
		t.Fatalf("activate = %d %s", w.Code, w.Body.String())
	}
	activated := decodeProviderResponse(t, w)
	if !activated.Provider.Active || activated.ActiveProviderID != newID {
		t.Fatalf("activate response = %+v", activated)
	}
	if host.activeProviderIDSnapshot() != newID {
		t.Fatalf("Host active id = %q, want %q", host.activeProviderIDSnapshot(), newID)
	}
	cfg := decodeConfigResponse(t, c.get("/api/ui/config"))
	if cfg.Model != "claude-test" || cfg.BaseURL != "https://claude.example.test/v1" || cfg.Protocol != "anthropic" || cfg.ReasoningEffort != "medium" {
		t.Fatalf("config after activate = %+v", cfg)
	}
	if cfg.ActiveProviderID != newID || len(cfg.Providers) != 2 || !cfg.APIKeySet {
		t.Fatalf("config providers mirror = %+v", cfg)
	}

	// PUT update without an API key keeps the stored key and never echoes it.
	updateBody := providerJSON(t, "name", "Anthropic Prod", "protocol", "anthropic",
		"base_url", "https://claude.example.test/v2", "model", "claude-test-2", "reasoning_effort", "high")
	w = c.write(http.MethodPut, "/api/ui/providers/"+newID, updateBody)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT provider = %d %s", w.Code, w.Body.String())
	}
	updated := decodeProviderResponse(t, w)
	if updated.Provider.Name != "Anthropic Prod" || updated.Provider.BaseURL != "https://claude.example.test/v2" || updated.Provider.Model != "claude-test-2" || updated.Provider.ReasoningEffort != "high" {
		t.Fatalf("updated provider = %+v", updated.Provider)
	}
	if !updated.Provider.APIKeySet || host.providerAPIKey(newID) != providerTestKey {
		t.Fatalf("blank API key update dropped the stored key: set=%v stored=%q", updated.Provider.APIKeySet, host.providerAPIKey(newID))
	}
	if updated.ActiveProviderID != newID || host.activeProviderIDSnapshot() != newID {
		t.Fatalf("update changed the active provider: %+v", updated)
	}
	// PUT with a new key replaces the stored key; clear_api_key empties it.
	const rotatedKey = "sk-provider-rotated-secret-9e2b"
	rotateBody := providerJSON(t, "name", "Anthropic Prod", "protocol", "anthropic",
		"base_url", "https://claude.example.test/v2", "model", "claude-test-2",
		"reasoning_effort", "high", "api_key", rotatedKey)
	w = c.write(http.MethodPut, "/api/ui/providers/"+newID, rotateBody)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), rotatedKey) {
		t.Fatalf("rotate key = %d %s", w.Code, w.Body.String())
	}
	if host.providerAPIKey(newID) != rotatedKey {
		t.Fatalf("Host key was not rotated: %q", host.providerAPIKey(newID))
	}
	clearBody := providerJSON(t, "name", "Anthropic Prod", "protocol", "anthropic",
		"base_url", "https://claude.example.test/v2", "model", "claude-test-2",
		"reasoning_effort", "high", "clear_api_key", true)
	w = c.write(http.MethodPut, "/api/ui/providers/"+newID, clearBody)
	if w.Code != http.StatusOK {
		t.Fatalf("clear key = %d %s", w.Code, w.Body.String())
	}
	if got := decodeProviderResponse(t, w); got.Provider.APIKeySet || host.providerAPIKey(newID) != "" {
		t.Fatalf("clear_api_key did not clear: %+v stored=%q", got.Provider, host.providerAPIKey(newID))
	}

	// Unknown ids are 404 on every id-scoped method.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/ui/providers/nope", updateBody},
		{http.MethodDelete, "/api/ui/providers/nope", ""},
		{http.MethodPost, "/api/ui/providers/nope/activate", ""},
	} {
		w = c.write(tc.method, tc.path, tc.body)
		if w.Code != http.StatusNotFound || responseErrorCode(t, w) != string(failure.NotFound) {
			t.Errorf("%s %s = %d %s, want 404 NOT_FOUND", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Delete the active provider: the first remaining provider becomes active.
	w = c.write(http.MethodDelete, "/api/ui/providers/"+newID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE active = %d %s", w.Code, w.Body.String())
	}
	afterDelete := decodeProviderList(t, w)
	if len(afterDelete.Providers) != 1 || afterDelete.ActiveProviderID != "default" || !afterDelete.Providers[0].Active {
		t.Fatalf("delete active response = %+v", afterDelete)
	}
	cfg = decodeConfigResponse(t, c.get("/api/ui/config"))
	if cfg.ActiveProviderID != "default" || cfg.Model != "test-model" {
		t.Fatalf("config after deleting active = %+v", cfg)
	}
	// Delete the last provider: active becomes empty and config clears.
	w = c.write(http.MethodDelete, "/api/ui/providers/default", "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE last = %d %s", w.Code, w.Body.String())
	}
	empty := decodeProviderList(t, w)
	if len(empty.Providers) != 0 || empty.ActiveProviderID != "" {
		t.Fatalf("delete last response = %+v", empty)
	}
	cfg = decodeConfigResponse(t, c.get("/api/ui/config"))
	if cfg.ActiveProviderID != "" || cfg.Model != "" || cfg.BaseURL != "" || cfg.APIKeySet {
		t.Fatalf("config after deleting last = %+v", cfg)
	}
	// With no active provider the next create becomes active automatically.
	freshBody := providerJSON(t, "name", "Fresh", "base_url", "https://fresh.example.test/v1", "model", "fresh-model")
	w = c.write(http.MethodPost, "/api/ui/providers", freshBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("create with no active = %d %s", w.Code, w.Body.String())
	}
	fresh := decodeProviderResponse(t, w)
	if !fresh.Provider.Active || fresh.ActiveProviderID != fresh.Provider.ID || fresh.Provider.Protocol != "openai" {
		t.Fatalf("auto-activated fresh provider = %+v", fresh)
	}
}

// TestProvidersProxyCreateWithActivate pins the two ways to switch: an
// explicit activate call and a create that passes activate:true.
func TestProvidersProxyCreateWithActivate(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	body := providerJSON(t, "name", "Backup", "protocol", "gemini", "base_url", "https://gemini.example.test/v1", "model", "gemini-test", "activate", true)
	w := c.write(http.MethodPost, "/api/ui/providers", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("create activate = %d %s", w.Code, w.Body.String())
	}
	out := decodeProviderResponse(t, w)
	if !out.Provider.Active || out.ActiveProviderID != out.Provider.ID {
		t.Fatalf("create activate response = %+v", out)
	}
	cfg := decodeConfigResponse(t, c.get("/api/ui/config"))
	if cfg.Protocol != "gemini" || cfg.Model != "gemini-test" || cfg.ActiveProviderID != out.Provider.ID {
		t.Fatalf("config after create activate = %+v", cfg)
	}
	// Switching back via activate restores the default provider's fields.
	w = c.write(http.MethodPost, "/api/ui/providers/default/activate", "")
	if w.Code != http.StatusOK {
		t.Fatalf("activate default = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, c.get("/api/ui/config"))
	if cfg.Model != "test-model" || cfg.Protocol != "openai" || cfg.ActiveProviderID != "default" {
		t.Fatalf("config after switching back = %+v", cfg)
	}
}

// TestProvidersProxyErrorRelayAndKeyRedaction pins error status/code mapping
// and that a Host error echoing a submitted API key is redacted.
func TestProvidersProxyErrorRelayAndKeyRedaction(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	const leakProbe = "sk-leak-probe-provider-key-7788"
	host.failRoute("POST", "/api/v1/providers", failure.New(failure.BadRequest, "upstream rejected key %s", leakProbe))
	body := providerJSON(t, "name", "Leak", "protocol", "openai", "base_url", "https://leak.example.test/v1", "model", "m", "api_key", leakProbe)
	w := c.write(http.MethodPost, "/api/ui/providers", body)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Fatalf("redacted provider error = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), leakProbe) {
		t.Fatalf("provider error echoed the submitted API key: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "[REDACTED]") {
		t.Fatalf("provider error was not marked redacted: %s", w.Body.String())
	}
	if host.providerCount() != 1 {
		t.Fatalf("failed create changed provider count: %d", host.providerCount())
	}

	// Host Conflict from an update maps to HTTP 409.
	host2 := newFakeHost(t)
	h2 := newHandler(browserKey, apiclient.New(host2.srv.URL, hostSecret))
	c2 := newWebClient(t, h2)
	otherBody := providerJSON(t, "name", "Other", "protocol", "openai", "base_url", "https://other.example.test/v1", "model", "m2")
	w = c2.write(http.MethodPost, "/api/ui/providers", otherBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("seed second provider = %d %s", w.Code, w.Body.String())
	}
	conflictBody := providerJSON(t, "name", "other", "protocol", "openai", "base_url", "https://llm.example.test/v1", "model", "test-model")
	w = c2.write(http.MethodPut, "/api/ui/providers/default", conflictBody)
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("conflicting rename = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	// Invalid update fields map to 400.
	badProto := providerJSON(t, "name", "Default", "protocol", "bogus", "base_url", "https://llm.example.test/v1", "model", "test-model")
	w = c2.write(http.MethodPut, "/api/ui/providers/default", badProto)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Fatalf("invalid protocol update = %d %s, want 400", w.Code, w.Body.String())
	}
	// Locked Host maps to 423 HOST_LOCKED on list and writes.
	host2.setLocked(true)
	w = c2.get("/api/ui/providers")
	if w.Code != http.StatusLocked || responseErrorCode(t, w) != "HOST_LOCKED" {
		t.Fatalf("locked provider list = %d %s, want 423 HOST_LOCKED", w.Code, w.Body.String())
	}
	w = c2.write(http.MethodPost, "/api/ui/providers/default/activate", "")
	if w.Code != http.StatusLocked {
		t.Fatalf("locked activate = %d %s, want 423", w.Code, w.Body.String())
	}
}

// TestProvidersProxyCSRFAndMethodGuards pins the browser security boundary for
// every new provider route.
func TestProvidersProxyCSRFAndMethodGuards(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// GET needs the browser cookie.
	r := httptest.NewRequest(http.MethodGet, "/api/ui/providers", nil)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET providers = %d, want 401", rw.Code)
	}

	before := host.eventCount()
	writeBody := providerJSON(t, "name", "X", "protocol", "openai", "base_url", "https://x.example/v1", "model", "m")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/ui/providers", writeBody},
		{http.MethodPut, "/api/ui/providers/default", writeBody},
		{http.MethodDelete, "/api/ui/providers/default", ""},
		{http.MethodPost, "/api/ui/providers/default/activate", ""},
	} {
		w := c.do(tc.method, tc.path, tc.body, nil)
		if w.Code != http.StatusForbidden || responseErrorCode(t, w) != string(codeForbidden) {
			t.Errorf("%s %s without X-Mote-Web = %d %s, want 403 FORBIDDEN", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	// Cross-site origin metadata is rejected even with the custom header.
	w := c.do(http.MethodPost, "/api/ui/providers/default/activate", "", map[string]string{
		"X-Mote-Web": "1", "Origin": "http://evil.example", "Sec-Fetch-Site": "cross-site",
	})
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site activate = %d, want 403", w.Code)
	}
	if host.eventCount() != before {
		t.Fatalf("CSRF-rejected provider writes reached the Host: %d -> %d", before, host.eventCount())
	}

	// Method guards on the collection, item and activate routes.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPatch, "/api/ui/providers"},
		{http.MethodGet, "/api/ui/providers/default/activate"},
		{http.MethodPatch, "/api/ui/providers/default"},
	} {
		w := c.write(tc.method, tc.path, "")
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want 405", tc.method, tc.path, w.Code)
		}
	}

	// Malformed JSON bodies are rejected before reaching the Host.
	before = host.eventCount()
	w = c.write(http.MethodPost, "/api/ui/providers", "{\"name\":")
	if w.Code != http.StatusBadRequest {
		t.Errorf("malformed provider body = %d, want 400", w.Code)
	}
	if w.Code == http.StatusBadRequest && host.eventCount() != before {
		t.Errorf("malformed body reached the Host")
	}
	// Unknown provider subpaths are not provider actions.
	for _, target := range []string{"/api/ui/providers/default/bogus", "/api/ui/providers/"} {
		if w := c.get(target); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, w.Code)
		}
	}
}

// TestConfigProxyProviderNameAndActiveProvider pins the PUT /api/ui/config
// additions: provider_name renames the active provider, the old fields update
// only the active profile, old-client behaviour is kept, and the response
// mirrors the provider list.
func TestConfigProxyProviderNameAndActiveProvider(t *testing.T) {
	host := newFakeHost(t)
	host.addFakeProvider(fakeProvider{Name: "Other", Protocol: "openai", BaseURL: "https://other.example.test/v1", Model: "other-model", APIKey: "sk-other-stored-key", ReasoningEffort: "low"}, false)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// Rename the active provider and update its connection fields + globals.
	renameBody := providerJSON(t, "base_url", "https://llm.example.test/v9", "model", "test-model-9",
		"protocol", "gemini", "reasoning_effort", "high", "provider_name", "  Primary  ",
		"system_prompt", "be kind", "cli_language", "ja")
	w := c.write(http.MethodPut, "/api/ui/config", renameBody)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config rename = %d %s", w.Code, w.Body.String())
	}
	cfg := decodeConfigResponse(t, w)
	if cfg.ActiveProviderID != "default" || len(cfg.Providers) != 2 {
		t.Fatalf("config providers after rename = %+v", cfg)
	}
	var name string
	for _, p := range cfg.Providers {
		if p.ID == "default" {
			name = p.Name
			if !p.Active || p.Model != "test-model-9" || p.Protocol != "gemini" || p.ReasoningEffort != "high" {
				t.Fatalf("active provider after PUT config = %+v", p)
			}
		} else if p.Name != "Other" || p.Model != "other-model" || p.Active {
			t.Fatalf("non-active provider was changed by PUT config: %+v", p)
		}
	}
	if name != "Primary" {
		t.Fatalf("renamed provider name = %q, want Primary", name)
	}
	ev := host.lastEvent()
	if ev.Method != http.MethodPut || ev.Path != "/api/v1/config" || !strings.Contains(ev.Body, "\"provider_name\":\"  Primary  \"") {
		t.Fatalf("Host config PUT did not forward provider_name: %+v", ev)
	}
	// Empty api_key keeps the stored key.
	if !cfg.APIKeySet || host.providerAPIKey("default") != fakeAPIKey {
		t.Fatalf("blank API key in config PUT dropped the stored key")
	}
	// Renaming to an existing provider name is a conflict (409) and does not change state.
	conflictBody := providerJSON(t, "base_url", "https://llm.example.test/v9", "model", "test-model-9", "provider_name", "other")
	w = c.write(http.MethodPut, "/api/ui/config", conflictBody)
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("conflicting config rename = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, c.get("/api/ui/config"))
	for _, p := range cfg.Providers {
		if p.ID == "default" && p.Name != "Primary" {
			t.Fatalf("rejected rename changed provider name to %q", p.Name)
		}
	}
	// Old clients omit provider_name: the stored name is preserved.
	oldBody := providerJSON(t, "base_url", "https://llm.example.test/v10", "model", "test-model-10", "protocol", "openai")
	w = c.write(http.MethodPut, "/api/ui/config", oldBody)
	if w.Code != http.StatusOK {
		t.Fatalf("old-style config PUT = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.ActiveProviderID != "default" || len(cfg.Providers) != 2 {
		t.Fatalf("old-style config PUT changed providers: %+v", cfg)
	}
	for _, p := range cfg.Providers {
		if p.ID == "default" && (p.Name != "Primary" || p.Model != "test-model-10") {
			t.Fatalf("old-style config PUT lost the provider/name: %+v", p)
		}
	}

	// With no providers left, a valid PUT config creates the reserved default
	// provider using provider_name.
	host.deleteFakeProvider("default")
	host.deleteFakeProvider("p_1")
	if host.providerCount() != 0 || host.activeProviderIDSnapshot() != "" {
		t.Fatalf("failed to clear fake providers")
	}
	freshBody := providerJSON(t, "base_url", "https://fresh.example.test/v1", "model", "fresh-model", "protocol", "openai", "provider_name", "Fresh")
	w = c.write(http.MethodPut, "/api/ui/config", freshBody)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config creating default = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.ActiveProviderID != "default" || len(cfg.Providers) != 1 {
		t.Fatalf("config after creating default = %+v", cfg)
	}
	fresh := cfg.Providers[0]
	if fresh.ID != "default" || fresh.Name != "Fresh" || !fresh.Active || fresh.Model != "fresh-model" || fresh.BaseURL != "https://fresh.example.test/v1" {
		t.Fatalf("created default provider = %+v", fresh)
	}
}
