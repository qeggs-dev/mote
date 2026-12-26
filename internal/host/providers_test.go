package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func mustDecodeProviderList(t *testing.T, w *httptest.ResponseRecorder) wire.ProviderListResponse {
	t.Helper()
	var out wire.ProviderListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode provider list: %v (body %s)", err, w.Body.String())
	}
	return out
}

func mustDecodeProviderResponse(t *testing.T, w *httptest.ResponseRecorder) wire.ProviderResponse {
	t.Helper()
	var out wire.ProviderResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode provider response: %v (body %s)", err, w.Body.String())
	}
	return out
}

func findProviderByID(providers []wire.LLMProvider, id string) (wire.LLMProvider, bool) {
	for _, p := range providers {
		if p.ID == id {
			return p, true
		}
	}
	return wire.LLMProvider{}, false
}

// TestProviderMigrationFromLegacySettings covers the lazy upgrade of an old
// single-provider database to the reserved id "default".
func TestProviderMigrationFromLegacySettings(t *testing.T) {
	a, st := newTestAPI(t)
	ctx := context.Background()
	for key, value := range map[string]string{
		store.SettingLLMBaseURL:         "https://legacy.example.test/v1",
		store.SettingLLMModel:           "legacy-model",
		store.SettingLLMAPIKey:          "sk-legacy-secret",
		store.SettingLLMProtocol:        "",
		store.SettingLLMReasoningEffort: "high",
	} {
		if err := st.SetSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	h := a.Handler()

	w := jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET providers after legacy seed = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-legacy-secret") {
		t.Fatal("GET providers leaked the migrated API key")
	}
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 1 || list.ActiveProviderID != "default" {
		t.Fatalf("migrated provider list = %+v", list)
	}
	p := list.Providers[0]
	if p.ID != "default" || p.Name != "Default" || p.Protocol != "openai" ||
		p.BaseURL != "https://legacy.example.test/v1" || p.Model != "legacy-model" ||
		!p.APIKeySet || p.ReasoningEffort != "high" || !p.Active {
		t.Fatalf("migrated provider = %+v", p)
	}

	raw, ok, err := st.GetSetting(ctx, settingLLMProviders)
	if err != nil || !ok {
		t.Fatalf("llm.providers persisted? ok=%v err=%v", ok, err)
	}
	var persisted []providerProfile
	if err := json.Unmarshal([]byte(raw), &persisted); err != nil {
		t.Fatalf("decode persisted providers: %v", err)
	}
	if len(persisted) != 1 || persisted[0].ID != "default" || persisted[0].APIKey != "sk-legacy-secret" {
		t.Fatalf("persisted migrated provider = %+v", persisted)
	}
	if active, ok, err := st.GetSetting(ctx, settingLLMActiveProviderID); err != nil || !ok || active != "default" {
		t.Fatalf("persisted active provider = %q ok=%v err=%v", active, ok, err)
	}
	// The legacy protocol mirror is normalized to the default.
	if protocol, _, _ := st.GetSetting(ctx, store.SettingLLMProtocol); protocol != "openai" {
		t.Fatalf("legacy protocol mirror = %q, want openai", protocol)
	}

	// A second read is idempotent and does not duplicate the migrated profile.
	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if list = mustDecodeProviderList(t, w); len(list.Providers) != 1 || list.ActiveProviderID != "default" {
		t.Fatalf("second GET providers = %+v", list)
	}

	cfg := getHostConfig(t, h)
	if cfg.BaseURL != "https://legacy.example.test/v1" || cfg.Model != "legacy-model" ||
		cfg.Protocol != "openai" || cfg.ReasoningEffort != "high" || !cfg.APIKeySet ||
		cfg.ActiveProviderID != "default" || len(cfg.Providers) != 1 || cfg.Providers[0].ID != "default" {
		t.Fatalf("config after migration = %+v", cfg)
	}
	// readLLMConfig must resolve the active (migrated) provider too.
	resolved, err := a.readLLMConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.APIKey != "sk-legacy-secret" || resolved.BaseURL != cfg.BaseURL || resolved.ProviderName != "Default" {
		t.Fatalf("readLLMConfig after migration = %+v", resolved)
	}
}

func TestProviderMigrationLegacyModelOnlyAndProtocol(t *testing.T) {
	a, st := newTestAPI(t)
	ctx := context.Background()
	for key, value := range map[string]string{
		store.SettingLLMModel:           "legacy-model-only",
		store.SettingLLMProtocol:        "anthropic",
		store.SettingLLMReasoningEffort: "low",
	} {
		if err := st.SetSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	h := a.Handler()
	w := jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET providers = %d %s", w.Code, w.Body.String())
	}
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 1 || list.ActiveProviderID != "default" {
		t.Fatalf("model-only migration = %+v", list)
	}
	p := list.Providers[0]
	if p.ID != "default" || p.Name != "Default" || p.Protocol != "anthropic" || p.BaseURL != "" ||
		p.Model != "legacy-model-only" || p.APIKeySet || p.ReasoningEffort != "low" || !p.Active {
		t.Fatalf("model-only migrated provider = %+v", p)
	}
}

func TestProviderEmptyLegacyDoesNotCreate(t *testing.T) {
	a, st := newTestAPI(t)
	ctx := context.Background()
	h := a.Handler()

	w := jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"providers":[]`) {
		t.Fatalf("empty provider list = %d %s", w.Code, w.Body.String())
	}
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 0 || list.ActiveProviderID != "" {
		t.Fatalf("empty provider list = %+v", list)
	}
	if _, ok, err := st.GetSetting(ctx, settingLLMProviders); err != nil || ok {
		t.Fatalf("empty legacy config created llm.providers: ok=%v err=%v", ok, err)
	}
	if v, ok, err := st.GetSetting(ctx, settingLLMActiveProviderID); err != nil || (ok && v != "") {
		t.Fatalf("empty legacy config set active provider: %q ok=%v err=%v", v, ok, err)
	}

	cfg := getHostConfig(t, h)
	if cfg.BaseURL != "" || cfg.Model != "" || cfg.APIKeySet || cfg.ActiveProviderID != "" || len(cfg.Providers) != 0 {
		t.Fatalf("empty config = %+v", cfg)
	}

	// A language-only update is still accepted and must not create a provider.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "de"})
	if w.Code != http.StatusOK || getHostConfig(t, h).CLILanguage != "de" {
		t.Fatalf("language-only update = %d %s", w.Code, w.Body.String())
	}
	if w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil); len(mustDecodeProviderList(t, w).Providers) != 0 {
		t.Fatal("language-only update created a provider")
	}
	if _, ok, _ := st.GetSetting(ctx, settingLLMProviders); ok {
		t.Fatal("language-only update persisted llm.providers")
	}
}

func TestProviderCRUDAndActiveSelection(t *testing.T) {
	a, st := newTestAPI(t)
	ctx := context.Background()
	h := a.Handler()

	// Create with no existing active provider: the new profile becomes active.
	w := jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: " Alpha ", Protocol: "OpenAI", BaseURL: "https://alpha.example.test/v1",
		Model: "alpha-model", APIKey: "sk-alpha-secret", ReasoningEffort: "HIGH",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create alpha = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-alpha-secret") {
		t.Fatal("create provider leaked the API key")
	}
	resp := mustDecodeProviderResponse(t, w)
	alphaID := resp.Provider.ID
	if !regexp.MustCompile("^p_[0-9a-f]{32}$").MatchString(alphaID) {
		t.Fatalf("generated provider id = %q, want URL-safe p_<hex>", alphaID)
	}
	if resp.Provider.Name != "Alpha" || resp.Provider.Protocol != "openai" || resp.Provider.ReasoningEffort != "high" ||
		!resp.Provider.APIKeySet || !resp.Provider.Active || resp.ActiveProviderID != alphaID ||
		len(resp.Providers) != 1 || !resp.Providers[0].Active {
		t.Fatalf("create alpha response = %+v", resp)
	}

	// Create without activate while an active provider exists: active is kept.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Beta", Protocol: "anthropic", BaseURL: "https://beta.example.test/v1",
		Model: "beta-model", APIKey: "sk-beta-secret", ReasoningEffort: "low",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create beta = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	betaID := resp.Provider.ID
	if resp.Provider.Active || resp.ActiveProviderID != alphaID || len(resp.Providers) != 2 {
		t.Fatalf("create beta response = %+v", resp)
	}

	// Create with activate=true switches active; blank protocol defaults to openai.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Gamma", Protocol: "", BaseURL: "https://gamma.example.test/v1",
		Model: "gamma-model", Activate: true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create gamma = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	gammaID := resp.Provider.ID
	if resp.Provider.Protocol != "openai" || resp.Provider.APIKeySet || !resp.Provider.Active ||
		resp.ActiveProviderID != gammaID || len(resp.Providers) != 3 {
		t.Fatalf("create gamma response = %+v", resp)
	}

	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if strings.Contains(w.Body.String(), "sk-alpha-secret") || strings.Contains(w.Body.String(), "sk-beta-secret") {
		t.Fatal("GET providers leaked a stored API key")
	}
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 3 || list.ActiveProviderID != gammaID {
		t.Fatalf("provider list = %+v", list)
	}
	if list.Providers[0].ID != alphaID || list.Providers[1].ID != betaID || list.Providers[2].ID != gammaID {
		t.Fatalf("provider order = %+v", list.Providers)
	}
	for _, p := range list.Providers {
		if p.Active != (p.ID == gammaID) {
			t.Fatalf("active flag on %+v, want only gamma active", p)
		}
	}

	// PUT updates in place, preserves a blank APIKey, ignores Activate, and
	// leaves the active provider unchanged.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+alphaID, wire.ProviderRequest{
		Name: "Alpha Two", Protocol: "gemini", BaseURL: "https://alpha.example.test/v2",
		Model: "alpha-2", APIKey: "", ReasoningEffort: "medium", Activate: true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update alpha = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	if resp.Provider.ID != alphaID || resp.Provider.Name != "Alpha Two" || resp.Provider.Protocol != "gemini" ||
		resp.Provider.BaseURL != "https://alpha.example.test/v2" || resp.Provider.Model != "alpha-2" ||
		resp.Provider.ReasoningEffort != "medium" || !resp.Provider.APIKeySet || resp.Provider.Active {
		t.Fatalf("updated alpha provider = %+v", resp.Provider)
	}
	if resp.ActiveProviderID != gammaID {
		t.Fatalf("update changed active to %q, want %q", resp.ActiveProviderID, gammaID)
	}
	state, err := a.readProviderState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if idx := providerIndex(state.Providers, alphaID); idx < 0 || state.Providers[idx].APIKey != "sk-alpha-secret" {
		t.Fatalf("blank update APIKey did not preserve stored key: %+v", state.Providers)
	}

	// Activate persists the selection.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers/"+alphaID+"/activate", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("activate alpha = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	if resp.ActiveProviderID != alphaID || !resp.Provider.Active || resp.Provider.Name != "Alpha Two" {
		t.Fatalf("activate alpha response = %+v", resp)
	}

	// Unknown ids on every id-addressed operation return 404.
	unknownCalls := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPut, "/api/v1/providers/p_missing", wire.ProviderRequest{Name: "X", BaseURL: "https://x.test/v1", Model: "m"}},
		{http.MethodDelete, "/api/v1/providers/p_missing", nil},
		{http.MethodPost, "/api/v1/providers/p_missing/activate", nil},
	}
	for _, tc := range unknownCalls {
		w = jsonCall(t, h, tc.method, tc.path, tc.body)
		if w.Code != http.StatusNotFound || errorCode(t, w.Body.Bytes()) != failure.NotFound {
			t.Fatalf("%s %s = %d %s, want 404 NOT_FOUND", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Duplicate names are case-insensitive (after trimming) and rejected with 409.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+betaID, wire.ProviderRequest{
		Name: "  gAmMa ", Protocol: "anthropic", BaseURL: "https://beta.example.test/v1",
		Model: "beta-model", ReasoningEffort: "low",
	})
	if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict {
		t.Fatalf("duplicate rename = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	if w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil); mustDecodeProviderList(t, w).Providers[1].Name != "Beta" {
		t.Fatal("rejected duplicate rename modified beta")
	}

	// A non-empty update APIKey replaces the stored key; ClearAPIKey clears it.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+betaID, wire.ProviderRequest{
		Name: "Beta", Protocol: "anthropic", BaseURL: "https://beta.example.test/v1",
		Model: "beta-model", APIKey: "sk-beta-rotated", ReasoningEffort: "low", Activate: true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rotate beta key = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	if !resp.Provider.APIKeySet || resp.Provider.Active || resp.ActiveProviderID != alphaID {
		t.Fatalf("rotate beta key response = %+v", resp)
	}
	state, _ = a.readProviderState(ctx)
	if idx := providerIndex(state.Providers, betaID); idx < 0 || state.Providers[idx].APIKey != "sk-beta-rotated" {
		t.Fatalf("rotated beta key not stored: %+v", state.Providers)
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+betaID, wire.ProviderRequest{
		Name: "Beta", Protocol: "anthropic", BaseURL: "https://beta.example.test/v1",
		Model: "beta-model", ClearAPIKey: true, ReasoningEffort: "low",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("clear beta key = %d %s", w.Code, w.Body.String())
	}
	resp = mustDecodeProviderResponse(t, w)
	if resp.Provider.APIKeySet {
		t.Fatalf("ClearAPIKey did not clear key: %+v", resp.Provider)
	}
	state, _ = a.readProviderState(ctx)
	if idx := providerIndex(state.Providers, betaID); idx < 0 || state.Providers[idx].APIKey != "" {
		t.Fatalf("cleared beta key still stored: %+v", state.Providers)
	}

	// Deleting the active provider activates the first remaining profile.
	w = jsonCall(t, h, http.MethodDelete, "/api/v1/providers/"+alphaID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete active alpha = %d %s", w.Code, w.Body.String())
	}
	list = mustDecodeProviderList(t, w)
	if len(list.Providers) != 2 || list.ActiveProviderID != betaID {
		t.Fatalf("list after deleting active alpha = %+v", list)
	}
	if p, ok := findProviderByID(list.Providers, betaID); !ok || !p.Active {
		t.Fatalf("beta not active after deleting alpha: %+v", list.Providers)
	}
	if p, ok := findProviderByID(list.Providers, gammaID); !ok || p.Active {
		t.Fatalf("gamma should remain inactive: %+v", list.Providers)
	}

	// The selection and profiles persist across a Host restart against the same store.
	a2 := newAPI(st, testToken, time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC))
	h2 := a2.Handler()
	w = jsonCall(t, h2, http.MethodGet, "/api/v1/providers", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET providers after restart = %d %s", w.Code, w.Body.String())
	}
	list = mustDecodeProviderList(t, w)
	if list.ActiveProviderID != betaID || len(list.Providers) != 2 {
		t.Fatalf("providers after restart = %+v", list)
	}

	// Deleting a non-active provider keeps the active selection.
	w = jsonCall(t, h2, http.MethodDelete, "/api/v1/providers/"+gammaID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete inactive gamma = %d %s", w.Code, w.Body.String())
	}
	list = mustDecodeProviderList(t, w)
	if len(list.Providers) != 1 || list.ActiveProviderID != betaID {
		t.Fatalf("list after deleting inactive gamma = %+v", list)
	}

	// Deleting the last (active) provider leaves no active profile.
	w = jsonCall(t, h2, http.MethodDelete, "/api/v1/providers/"+betaID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete last beta = %d %s", w.Code, w.Body.String())
	}
	list = mustDecodeProviderList(t, w)
	if len(list.Providers) != 0 || list.ActiveProviderID != "" {
		t.Fatalf("list after deleting last provider = %+v", list)
	}
	cfg := getHostConfig(t, h2)
	if cfg.BaseURL != "" || cfg.Model != "" || cfg.APIKeySet || cfg.ActiveProviderID != "" || len(cfg.Providers) != 0 {
		t.Fatalf("config after deleting all providers = %+v", cfg)
	}
	// The legacy mirror is cleared, so reading again cannot resurrect "default".
	for _, key := range []string{
		store.SettingLLMBaseURL, store.SettingLLMModel, store.SettingLLMAPIKey,
		store.SettingLLMProtocol, store.SettingLLMReasoningEffort,
	} {
		if v, _, _ := st.GetSetting(ctx, key); v != "" {
			t.Fatalf("legacy mirror %s = %q after deleting all providers, want empty", key, v)
		}
	}
	if w = jsonCall(t, h2, http.MethodGet, "/api/v1/providers", nil); len(mustDecodeProviderList(t, w).Providers) != 0 {
		t.Fatal("deleting all providers was undone by legacy migration")
	}
}

func TestProviderValidationAndAPIKeyRules(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()
	validBase := wire.ProviderRequest{
		Name: "Existing", Protocol: "openai", BaseURL: "https://existing.example.test/v1",
		Model: "existing-model", ReasoningEffort: "low",
	}
	w := jsonCall(t, h, http.MethodPost, "/api/v1/providers", validBase)
	if w.Code != http.StatusCreated {
		t.Fatalf("create baseline = %d %s", w.Code, w.Body.String())
	}
	existingID := mustDecodeProviderResponse(t, w).Provider.ID

	invalid := []struct {
		name   string
		req    wire.ProviderRequest
		status int
		code   failure.Code
	}{
		{"blank name", wire.ProviderRequest{Name: "   ", Protocol: "openai", BaseURL: "https://x.test/v1", Model: "m"}, 400, failure.BadRequest},
		{"name too long", wire.ProviderRequest{Name: strings.Repeat("x", 81), Protocol: "openai", BaseURL: "https://x.test/v1", Model: "m"}, 400, failure.BadRequest},
		{"duplicate name", wire.ProviderRequest{Name: " eXiStInG ", Protocol: "openai", BaseURL: "https://x.test/v1", Model: "m"}, 409, failure.Conflict},
		{"bad protocol", wire.ProviderRequest{Name: "BadProto", Protocol: "cohere", BaseURL: "https://x.test/v1", Model: "m"}, 400, failure.BadRequest},
		{"blank base_url", wire.ProviderRequest{Name: "NoURL", Protocol: "openai", BaseURL: "   ", Model: "m"}, 400, failure.BadRequest},
		{"ftp base_url", wire.ProviderRequest{Name: "FTP", Protocol: "openai", BaseURL: "ftp://x.test/v1", Model: "m"}, 400, failure.BadRequest},
		{"hostless base_url", wire.ProviderRequest{Name: "Hostless", Protocol: "openai", BaseURL: "http://", Model: "m"}, 400, failure.BadRequest},
		{"blank model", wire.ProviderRequest{Name: "NoModel", Protocol: "openai", BaseURL: "https://x.test/v1", Model: "  "}, 400, failure.BadRequest},
		{"bad effort", wire.ProviderRequest{Name: "BadEffort", Protocol: "openai", BaseURL: "https://x.test/v1", Model: "m", ReasoningEffort: "extreme"}, 400, failure.BadRequest},
	}
	for i, tc := range invalid {
		tc.req.APIKey = "sk-invalid-secret-" + string(rune('a'+i))
		w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", tc.req)
		if w.Code != tc.status || errorCode(t, w.Body.Bytes()) != tc.code {
			t.Errorf("%s: create = %d %s, want %d %s", tc.name, w.Code, w.Body.String(), tc.status, tc.code)
		}
		if strings.Contains(w.Body.String(), "sk-invalid-secret") {
			t.Errorf("%s: error body leaked the API key", tc.name)
		}
	}

	// The maximum name length is accepted; blank protocol/effort are valid defaults.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: strings.Repeat("n", 80), Protocol: "", BaseURL: "http://boundary.example.test/v1", Model: "boundary-model", ReasoningEffort: "",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("boundary provider = %d %s", w.Code, w.Body.String())
	}
	boundary := mustDecodeProviderResponse(t, w).Provider
	if boundary.Protocol != "openai" || boundary.ReasoningEffort != "" || boundary.APIKeySet {
		t.Fatalf("boundary provider = %+v", boundary)
	}
	if w = jsonCall(t, h, http.MethodDelete, "/api/v1/providers/"+boundary.ID, nil); w.Code != http.StatusOK {
		t.Fatalf("delete boundary provider = %d %s", w.Code, w.Body.String())
	}

	// Malformed JSON is a 400 and does not change providers.
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/providers", "{")
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("malformed create body = %d %s", w.Code, w.Body.String())
	}

	// A second provider lets us prove duplicate names are rejected on update.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Other", Protocol: "anthropic", BaseURL: "https://other.example.test/v1", Model: "other-model",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create other = %d %s", w.Code, w.Body.String())
	}
	invalidUpdates := []struct {
		name   string
		mutate func(*wire.ProviderRequest)
		status int
		code   failure.Code
	}{
		{"blank name", func(r *wire.ProviderRequest) { r.Name = "  " }, 400, failure.BadRequest},
		{"name too long", func(r *wire.ProviderRequest) { r.Name = strings.Repeat("z", 81) }, 400, failure.BadRequest},
		{"duplicate name", func(r *wire.ProviderRequest) { r.Name = "oThEr" }, 409, failure.Conflict},
		{"bad protocol", func(r *wire.ProviderRequest) { r.Protocol = "cohere" }, 400, failure.BadRequest},
		{"bad base_url", func(r *wire.ProviderRequest) { r.BaseURL = "ftp://bad.test/v1" }, 400, failure.BadRequest},
		{"blank model", func(r *wire.ProviderRequest) { r.Model = " " }, 400, failure.BadRequest},
		{"bad effort", func(r *wire.ProviderRequest) { r.ReasoningEffort = "max" }, 400, failure.BadRequest},
	}
	for _, tc := range invalidUpdates {
		req := wire.ProviderRequest{
			Name: "Existing", Protocol: "openai", BaseURL: "https://existing.example.test/v1",
			Model: "existing-model", ReasoningEffort: "low", APIKey: "sk-update-invalid",
		}
		tc.mutate(&req)
		w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+existingID, req)
		if w.Code != tc.status || errorCode(t, w.Body.Bytes()) != tc.code {
			t.Errorf("%s: update = %d %s, want %d %s", tc.name, w.Code, w.Body.String(), tc.status, tc.code)
		}
		if strings.Contains(w.Body.String(), "sk-update-invalid") {
			t.Errorf("%s: update error leaked API key", tc.name)
		}
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 2 {
		t.Fatalf("invalid creates/updates changed provider count: %+v", list)
	}
	got, _ := findProviderByID(list.Providers, existingID)
	if got.Name != "Existing" || got.Protocol != "openai" || got.BaseURL != "https://existing.example.test/v1" ||
		got.Model != "existing-model" || got.ReasoningEffort != "low" || got.APIKeySet {
		t.Fatalf("rejected updates partially changed the provider: %+v", got)
	}

	// Valid update: uppercase protocol normalizes, empty effort clears.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/providers/"+existingID, wire.ProviderRequest{
		Name: "Existing", Protocol: "GEMINI", BaseURL: "https://existing.example.test/v2",
		Model: "existing-2", ReasoningEffort: "",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("valid update = %d %s", w.Code, w.Body.String())
	}
	resp := mustDecodeProviderResponse(t, w)
	if resp.Provider.Protocol != "gemini" || resp.Provider.ReasoningEffort != "" ||
		resp.Provider.BaseURL != "https://existing.example.test/v2" || resp.Provider.Model != "existing-2" {
		t.Fatalf("valid update response = %+v", resp.Provider)
	}
}

func TestProviderRoutesAuthProtocolLockAndMethods(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()

	w := jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Locked", Protocol: "openai", BaseURL: "https://locked.example.test/v1",
		Model: "locked-model", APIKey: "sk-locked-secret",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("seed provider = %d %s", w.Code, w.Body.String())
	}
	id := mustDecodeProviderResponse(t, w).Provider.ID

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/providers"},
		{http.MethodPost, "/api/v1/providers"},
		{http.MethodPut, "/api/v1/providers/" + id},
		{http.MethodDelete, "/api/v1/providers/" + id},
		{http.MethodPost, "/api/v1/providers/" + id + "/activate"},
	}
	for _, rt := range routes {
		// No bearer token: 401 before body parsing.
		w = request(t, h, rt.method, rt.path, "", version.Current.String())
		if w.Code != http.StatusUnauthorized || errorCode(t, w.Body.Bytes()) != failure.Unauthorized {
			t.Errorf("%s %s without token = %d %s, want 401", rt.method, rt.path, w.Code, w.Body.String())
		}
		// Valid bearer token but missing protocol header: 400.
		w = request(t, h, rt.method, rt.path, testToken, "")
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.ProtocolIncompatible {
			t.Errorf("%s %s without protocol = %d %s, want 400 PROTOCOL_INCOMPATIBLE", rt.method, rt.path, w.Code, w.Body.String())
		}
	}

	// Known paths with unsupported methods return 405 and the Allow header.
	w = jsonCall(t, h, http.MethodPatch, "/api/v1/providers", nil)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, POST" || errorCode(t, w.Body.Bytes()) != failure.MethodNotAllowed {
		t.Fatalf("PATCH /providers = %d allow=%q %s", w.Code, w.Header().Get("Allow"), w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers/"+id, nil)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "PUT, DELETE" {
		t.Fatalf("POST /providers/{id} = %d allow=%q %s", w.Code, w.Header().Get("Allow"), w.Body.String())
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers/"+id+"/activate", nil)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET activate = %d allow=%q %s", w.Code, w.Header().Get("Allow"), w.Body.String())
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers/"+id+"/bogus", nil)
	if w.Code != http.StatusNotFound || errorCode(t, w.Body.Bytes()) != failure.NotFound {
		t.Fatalf("unknown provider subpath = %d %s", w.Code, w.Body.String())
	}

	// Locking turns every provider route into 423 HOST_LOCKED.
	w = jsonRequest(t, h, http.MethodPut, "/api/v1/security/password", "{\"new_password\":\"lockpw\"}")
	if w.Code != http.StatusOK {
		t.Fatalf("set password = %d %s", w.Code, w.Body.String())
	}
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/lock", "")
	if w.Code != http.StatusOK {
		t.Fatalf("lock = %d %s", w.Code, w.Body.String())
	}
	lockedCalls := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/providers", nil},
		{http.MethodPost, "/api/v1/providers", wire.ProviderRequest{Name: "Nope", BaseURL: "https://nope.test/v1", Model: "m"}},
		{http.MethodPut, "/api/v1/providers/" + id, wire.ProviderRequest{Name: "Nope", BaseURL: "https://nope.test/v1", Model: "m"}},
		{http.MethodDelete, "/api/v1/providers/" + id, nil},
		{http.MethodPost, "/api/v1/providers/" + id + "/activate", nil},
		{http.MethodGet, "/api/v1/config", nil},
	}
	for _, tc := range lockedCalls {
		w = jsonCall(t, h, tc.method, tc.path, tc.body)
		if w.Code != http.StatusLocked || errorCode(t, w.Body.Bytes()) != failure.Locked {
			t.Errorf("locked %s %s = %d %s, want 423 HOST_LOCKED", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Unlocking restores access; the provider survived the encrypted store cycle.
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/unlock", "{\"password\":\"lockpw\"}")
	if w.Code != http.StatusOK {
		t.Fatalf("unlock = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodGet, "/api/v1/providers", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET providers after unlock = %d %s", w.Code, w.Body.String())
	}
	list := mustDecodeProviderList(t, w)
	if len(list.Providers) != 1 || list.ActiveProviderID != id || list.Providers[0].Name != "Locked" || !list.Providers[0].APIKeySet {
		t.Fatalf("provider after unlock = %+v", list)
	}
	// Unlock reopened the store internally; close it so TempDir cleanup can
	// remove the database file on Windows.
	if err := a.shutdownStorage(); err != nil {
		t.Fatalf("shutdownStorage after unlock: %v", err)
	}
}
