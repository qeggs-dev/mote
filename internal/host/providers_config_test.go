package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

func providerStringPtr(v string) *string { return &v }

func decodeConfigResponse(t *testing.T, w *httptest.ResponseRecorder) wire.ConfigResponse {
	t.Helper()
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config response: %v (body %s)", err, w.Body.String())
	}
	return cfg
}

func TestConfigCreatesDefaultProviderAndKeepsGlobalFields(t *testing.T) {
	t.Setenv(envContextLimitTokens, "")
	t.Setenv(envCompactAfterTokens, "")
	a, st := newTestAPI(t)
	ctx := context.Background()
	h := a.Handler()

	// Language-only still works before any provider exists.
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "JA"})
	if w.Code != http.StatusOK {
		t.Fatalf("language-only update = %d %s", w.Code, w.Body.String())
	}
	cfg := decodeConfigResponse(t, w)
	if cfg.CLILanguage != "ja" || cfg.ActiveProviderID != "" || len(cfg.Providers) != 0 {
		t.Fatalf("language-only config = %+v", cfg)
	}
	// provider_name makes a payload non-language-only: missing endpoint is rejected.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "fr", "provider_name": "Nope"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("language-only plus provider_name = %d %s, want 400", w.Code, w.Body.String())
	}
	if state, _ := a.readProviderState(ctx); len(state.Providers) != 0 {
		t.Fatal("rejected language-only payload created a provider")
	}

	// Invalid base_url before any provider exists: 400, nothing created.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "ftp://bad", Model: "m"})
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("invalid initial config = %d %s", w.Code, w.Body.String())
	}
	if state, _ := a.readProviderState(ctx); len(state.Providers) != 0 {
		t.Fatal("invalid initial config created a provider")
	}

	// A full legacy update creates the reserved default provider, named from
	// provider_name, and saves all global settings.
	prompt := "Be brief."
	limit, after, keep := 32768, 24576, 16
	in := wire.ConfigUpdateRequest{
		BaseURL: "https://one.example.test/v1", Model: "model-one", APIKey: "sk-one-secret",
		ReasoningEffort: providerStringPtr("HIGH"), SystemPrompt: &prompt,
		ProviderName: providerStringPtr("Primary"), CLILanguage: providerStringPtr("de"),
		ContextLimitTokens: &limit, CompactAfterTokens: &after, KeepRecentMessages: &keep,
		SendReasoning: boolPtr(true), Streaming: boolPtr(false),
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", in)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "sk-one-secret") {
		t.Fatalf("create via config = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.BaseURL != "https://one.example.test/v1" || cfg.Model != "model-one" || cfg.Protocol != "openai" ||
		cfg.ReasoningEffort != "high" || !cfg.APIKeySet || cfg.ActiveProviderID != "default" || len(cfg.Providers) != 1 {
		t.Fatalf("config after creation = %+v", cfg)
	}
	p := cfg.Providers[0]
	if p.ID != "default" || p.Name != "Primary" || p.Protocol != "openai" || p.BaseURL != "https://one.example.test/v1" ||
		p.Model != "model-one" || !p.APIKeySet || p.ReasoningEffort != "high" || !p.Active {
		t.Fatalf("created provider = %+v", p)
	}
	if cfg.SystemPrompt != prompt || cfg.ContextLimitTokens != limit || cfg.CompactAfterTokens != after ||
		cfg.KeepRecentMessages != keep || !cfg.SendReasoning || cfg.Streaming || cfg.CLILanguage != "de" {
		t.Fatalf("global fields after creation = %+v", cfg)
	}
	state, err := a.readProviderState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Providers) != 1 || state.ActiveID != "default" || state.Providers[0].APIKey != "sk-one-secret" {
		t.Fatalf("persisted state = %+v", state)
	}
	if key, ok, err := st.GetSetting(ctx, store.SettingLLMAPIKey); err != nil || !ok || key != "sk-one-secret" {
		t.Fatalf("legacy api_key mirror = %q ok=%v err=%v", key, ok, err)
	}
	if model, _, _ := st.GetSetting(ctx, store.SettingLLMModel); model != "model-one" {
		t.Fatalf("legacy model mirror = %q", model)
	}

	// Old-style update with a new model/base_url and no new API key: key,
	// protocol, reasoning effort, provider name and global fields survive.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://one.example.test/v2", Model: "model-two",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("legacy update = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.BaseURL != "https://one.example.test/v2" || cfg.Model != "model-two" ||
		cfg.Protocol != "openai" || cfg.ReasoningEffort != "high" || !cfg.APIKeySet ||
		cfg.SystemPrompt != prompt || cfg.CLILanguage != "de" || cfg.ActiveProviderID != "default" ||
		len(cfg.Providers) != 1 || cfg.Providers[0].ID != "default" || cfg.Providers[0].Name != "Primary" ||
		cfg.Providers[0].Model != "model-two" || !cfg.Providers[0].APIKeySet {
		t.Fatalf("config after legacy update = %+v", cfg)
	}
	state, _ = a.readProviderState(ctx)
	if len(state.Providers) != 1 || state.Providers[0].APIKey != "sk-one-secret" {
		t.Fatalf("blank config API key did not preserve stored key: %+v", state.Providers)
	}

	// A non-empty config APIKey replaces the stored key.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://one.example.test/v2", Model: "model-two", APIKey: "sk-one-rotated",
	})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "sk-one-rotated") {
		t.Fatalf("rotate key via config = %d %s", w.Code, w.Body.String())
	}
	state, _ = a.readProviderState(ctx)
	if state.Providers[0].APIKey != "sk-one-rotated" {
		t.Fatalf("rotated key via config not persisted: %+v", state.Providers)
	}

	// Explicit empty string clears reasoning_effort and system_prompt; new name,
	// language and per-model context values are saved for the active provider.
	empty := ""
	limit2, after2, keep2 := 4096, 3072, 4
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://one.example.test/v2", Model: "model-two",
		ReasoningEffort: &empty, SystemPrompt: &empty, ProviderName: providerStringPtr("Primary Renamed"),
		CLILanguage: providerStringPtr("fr"), ContextLimitTokens: &limit2, CompactAfterTokens: &after2,
		KeepRecentMessages: &keep2, SendReasoning: boolPtr(false), Streaming: boolPtr(true),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("explicit clear update = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.ReasoningEffort != "" || cfg.SystemPrompt != "" || cfg.CLILanguage != "fr" ||
		cfg.ContextLimitTokens != limit2 || cfg.CompactAfterTokens != after2 || cfg.KeepRecentMessages != keep2 ||
		cfg.SendReasoning || !cfg.Streaming || !cfg.APIKeySet || cfg.Protocol != "openai" {
		t.Fatalf("config after explicit clear = %+v", cfg)
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].ID != "default" || cfg.Providers[0].Name != "Primary Renamed" ||
		cfg.Providers[0].ReasoningEffort != "" || !cfg.Providers[0].APIKeySet {
		t.Fatalf("provider after explicit clear = %+v", cfg.Providers)
	}
}

func TestConfigUpdatesActiveProviderAndProtectsNameConflicts(t *testing.T) {
	a, st := newTestAPI(t)
	ctx := context.Background()
	h := a.Handler()

	// First provider created via legacy config: id "default", default name.
	prompt := "Global prompt"
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://first.example.test/v1", Model: "model-first", APIKey: "sk-first",
		ReasoningEffort: providerStringPtr("high"), SystemPrompt: &prompt,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("initial config = %d %s", w.Code, w.Body.String())
	}
	cfg := decodeConfigResponse(t, w)
	if len(cfg.Providers) != 1 || cfg.Providers[0].ID != "default" || cfg.Providers[0].Name != "Default" ||
		cfg.ActiveProviderID != "default" || cfg.Providers[0].ReasoningEffort != "high" {
		t.Fatalf("default-named provider = %+v", cfg)
	}

	// A second provider activated via the provider API becomes the active one.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Secondary", Protocol: "anthropic", BaseURL: "https://second.example.test/v1",
		Model: "model-second", APIKey: "sk-second", ReasoningEffort: "low", Activate: true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create secondary = %d %s", w.Code, w.Body.String())
	}
	secondID := mustDecodeProviderResponse(t, w).Provider.ID
	cfg = getHostConfig(t, h)
	if cfg.ActiveProviderID != secondID || cfg.BaseURL != "https://second.example.test/v1" ||
		cfg.Model != "model-second" || cfg.Protocol != "anthropic" || cfg.ReasoningEffort != "low" ||
		!cfg.APIKeySet || len(cfg.Providers) != 2 {
		t.Fatalf("config with active secondary = %+v", cfg)
	}

	// Legacy PUT /config updates only the active profile.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://second.example.test/v2", Model: "model-second-2",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("update active secondary = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.BaseURL != "https://second.example.test/v2" || cfg.Model != "model-second-2" ||
		cfg.Protocol != "anthropic" || cfg.ReasoningEffort != "low" || !cfg.APIKeySet ||
		cfg.ActiveProviderID != secondID {
		t.Fatalf("config after updating active secondary = %+v", cfg)
	}
	if p, ok := findProviderByID(cfg.Providers, secondID); !ok || p.Name != "Secondary" || p.Model != "model-second-2" || !p.Active {
		t.Fatalf("secondary after config update = %+v", cfg.Providers)
	}
	state, err := a.readProviderState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Providers) != 2 {
		t.Fatalf("provider count = %d", len(state.Providers))
	}
	first := state.Providers[providerIndex(state.Providers, "default")]
	if first.Name != "Default" || first.BaseURL != "https://first.example.test/v1" || first.Model != "model-first" ||
		first.APIKey != "sk-first" || first.ReasoningEffort != "high" || first.Protocol != "openai" {
		t.Fatalf("inactive first provider was modified: %+v", first)
	}
	second := state.Providers[providerIndex(state.Providers, secondID)]
	if second.Name != "Secondary" || second.BaseURL != "https://second.example.test/v2" || second.Model != "model-second-2" ||
		second.APIKey != "sk-second" || second.ReasoningEffort != "low" || second.Protocol != "anthropic" {
		t.Fatalf("active secondary state = %+v", second)
	}
	// The legacy mirror describes the active (second) profile.
	if base, _, _ := st.GetSetting(ctx, store.SettingLLMBaseURL); base != "https://second.example.test/v2" {
		t.Fatalf("legacy base mirror = %q, want active secondary", base)
	}
	if key, _, _ := st.GetSetting(ctx, store.SettingLLMAPIKey); key != "sk-second" {
		t.Fatalf("legacy key mirror = %q, want active secondary key", key)
	}

	// Renaming the active provider to a name already in use is a conflict and
	// no field from that payload (provider or global) may be partially written.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://second.example.test/v2", Model: "must-not-write", ProviderName: providerStringPtr("dEfAuLt"),
		ReasoningEffort: providerStringPtr("high"), SystemPrompt: providerStringPtr("Changed prompt"),
	})
	if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict {
		t.Fatalf("duplicate config rename = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	cfg = getHostConfig(t, h)
	if cfg.Model != "model-second-2" || cfg.ReasoningEffort != "low" || cfg.SystemPrompt != prompt ||
		cfg.BaseURL != "https://second.example.test/v2" || cfg.ActiveProviderID != secondID {
		t.Fatalf("duplicate rename partially wrote config: %+v", cfg)
	}
	if p, _ := findProviderByID(cfg.Providers, secondID); p.Name != "Secondary" {
		t.Fatalf("duplicate rename changed name: %+v", p)
	}

	// Invalid protocol/reasoning_effort with otherwise valid fields: 400 and no
	// provider or global field is written.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://second.example.test/v2", Model: "must-not-write-2", Protocol: "cohere",
		ReasoningEffort: providerStringPtr("high"), SystemPrompt: providerStringPtr("Changed prompt 2"),
	})
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("invalid protocol config = %d %s", w.Code, w.Body.String())
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://second.example.test/v2", Model: "must-not-write-3", Protocol: "gemini",
		ReasoningEffort: providerStringPtr("extreme"), SystemPrompt: providerStringPtr("Changed prompt 3"),
	})
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("invalid effort config = %d %s", w.Code, w.Body.String())
	}
	cfg = getHostConfig(t, h)
	if cfg.BaseURL != "https://second.example.test/v2" || cfg.Model != "model-second-2" || cfg.Protocol != "anthropic" ||
		cfg.ReasoningEffort != "low" || cfg.SystemPrompt != prompt || cfg.CLILanguage != "en" {
		t.Fatalf("invalid config update partially wrote fields: %+v", cfg)
	}
	if p, _ := findProviderByID(cfg.Providers, secondID); p.Name != "Secondary" || p.Protocol != "anthropic" {
		t.Fatalf("invalid config update changed provider: %+v", p)
	}

	// Valid rename of the active provider via config plus global updates.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://second.example.test/v2", Model: "model-second-2", Protocol: "gemini",
		ReasoningEffort: providerStringPtr("medium"), ProviderName: providerStringPtr("Secondary Renamed"),
		SystemPrompt: providerStringPtr("Updated prompt"), CLILanguage: providerStringPtr("IT"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rename active via config = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.ActiveProviderID != secondID || cfg.Protocol != "gemini" || cfg.ReasoningEffort != "medium" ||
		!cfg.APIKeySet || cfg.SystemPrompt != "Updated prompt" || cfg.CLILanguage != "it" {
		t.Fatalf("config after valid rename = %+v", cfg)
	}
	if p, _ := findProviderByID(cfg.Providers, secondID); p.Name != "Secondary Renamed" || p.ReasoningEffort != "medium" || p.Protocol != "gemini" {
		t.Fatalf("renamed provider = %+v", p)
	}
	state, _ = a.readProviderState(ctx)
	if got := state.Providers[providerIndex(state.Providers, secondID)]; got.APIKey != "sk-second" || got.Name != "Secondary Renamed" {
		t.Fatalf("state after rename = %+v", got)
	}

	// Switching active via provider API flips the top-level legacy fields;
	// global fields remain active-independent.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers/default/activate", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("activate default = %d %s", w.Code, w.Body.String())
	}
	cfg = getHostConfig(t, h)
	if cfg.ActiveProviderID != "default" || cfg.BaseURL != "https://first.example.test/v1" || cfg.Model != "model-first" ||
		cfg.Protocol != "openai" || cfg.ReasoningEffort != "high" || !cfg.APIKeySet ||
		cfg.SystemPrompt != "Updated prompt" || cfg.CLILanguage != "it" || len(cfg.Providers) != 2 {
		t.Fatalf("config after switching back to default = %+v", cfg)
	}
	if p, _ := findProviderByID(cfg.Providers, "default"); !p.Active || p.Name != "Default" {
		t.Fatalf("default active flag = %+v", cfg.Providers)
	}
	if p, _ := findProviderByID(cfg.Providers, secondID); p.Active || p.Name != "Secondary Renamed" {
		t.Fatalf("secondary active flag = %+v", cfg.Providers)
	}

	// Remove all providers, then a legacy config PUT creates a fresh default
	// provider again (with provider_name honored).
	if w = jsonCall(t, h, http.MethodDelete, "/api/v1/providers/"+secondID, nil); w.Code != http.StatusOK {
		t.Fatalf("delete secondary = %d %s", w.Code, w.Body.String())
	}
	if w = jsonCall(t, h, http.MethodDelete, "/api/v1/providers/default", nil); w.Code != http.StatusOK {
		t.Fatalf("delete default = %d %s", w.Code, w.Body.String())
	}
	if cfg = getHostConfig(t, h); cfg.BaseURL != "" || cfg.Model != "" || cfg.ActiveProviderID != "" || len(cfg.Providers) != 0 {
		t.Fatalf("config after deleting all providers = %+v", cfg)
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: "https://fresh.example.test/v1", Model: "fresh-model", APIKey: "sk-fresh", ProviderName: providerStringPtr("Fresh"),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create fresh provider via config = %d %s", w.Code, w.Body.String())
	}
	cfg = decodeConfigResponse(t, w)
	if cfg.ActiveProviderID != "default" || len(cfg.Providers) != 1 || cfg.Providers[0].ID != "default" ||
		cfg.Providers[0].Name != "Fresh" || cfg.Providers[0].BaseURL != "https://fresh.example.test/v1" || !cfg.Providers[0].Active || !cfg.APIKeySet {
		t.Fatalf("recreated provider via config = %+v", cfg)
	}
}

func TestRuntimeUsesActiveProviderProfile(t *testing.T) {
	type observedCall struct {
		auth  string
		path  string
		model string
	}
	var mu sync.Mutex
	var callsA, callsB []observedCall
	newFake := func(label string, target *[]observedCall) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			model, _ := body["model"].(string)
			mu.Lock()
			*target = append(*target, observedCall{auth: r.Header.Get("Authorization"), path: r.URL.Path, model: model})
			mu.Unlock()
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse(label+" reply", 4, 2))
		}))
	}
	srvA := newFake("alpha", &callsA)
	defer srvA.Close()
	srvB := newFake("beta", &callsB)
	defer srvB.Close()

	a, _ := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	a.sandboxCandidate = workdir
	h := a.Handler()

	w := jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Alpha", Protocol: "openai", BaseURL: srvA.URL + "/v1", Model: "alpha-model",
		APIKey: "sk-alpha-runtime", ReasoningEffort: "high", Activate: true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create alpha = %d %s", w.Code, w.Body.String())
	}
	alphaID := mustDecodeProviderResponse(t, w).Provider.ID
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers", wire.ProviderRequest{
		Name: "Beta", Protocol: "openai", BaseURL: srvB.URL + "/v1", Model: "beta-model",
		APIKey: "sk-beta-runtime", ReasoningEffort: "low",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create beta = %d %s", w.Code, w.Body.String())
	}
	betaID := mustDecodeProviderResponse(t, w).Provider.ID
	if got := mustDecodeProviderResponse(t, w).ActiveProviderID; got != alphaID {
		t.Fatalf("active after creating beta = %q, want alpha %q", got, alphaID)
	}

	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "provider runtime"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create session = %d %s", w.Code, w.Body.String())
	}
	var created wire.SessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	sid := created.Session.ID
	send := func(text string) wire.SendMessageResponse {
		t.Helper()
		ww := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+sid+"/messages", wire.SendMessageRequest{Text: text})
		if ww.Code != http.StatusOK {
			t.Fatalf("send %q = %d %s", text, ww.Code, ww.Body.String())
		}
		if strings.Contains(ww.Body.String(), "sk-alpha-runtime") || strings.Contains(ww.Body.String(), "sk-beta-runtime") {
			t.Fatalf("chat response leaked provider API key: %s", ww.Body.String())
		}
		var out wire.SendMessageResponse
		if err := json.Unmarshal(ww.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	snapshot := func() ([]observedCall, []observedCall) {
		mu.Lock()
		defer mu.Unlock()
		return append([]observedCall(nil), callsA...), append([]observedCall(nil), callsB...)
	}

	res := send("hello alpha")
	if res.Content != "alpha reply" {
		t.Fatalf("alpha response content = %q, want %q", res.Content, "alpha reply")
	}
	gotA, gotB := snapshot()
	if len(gotA) != 1 || len(gotB) != 0 {
		t.Fatalf("calls after alpha turn: alpha=%d beta=%d, want 1/0", len(gotA), len(gotB))
	}
	if gotA[0].auth != "Bearer sk-alpha-runtime" || gotA[0].model != "alpha-model" || gotA[0].path != "/v1/chat/completions" {
		t.Fatalf("alpha request = %+v", gotA[0])
	}

	// Activate beta; the next turn must use beta's endpoint, model and key.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers/"+betaID+"/activate", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("activate beta = %d %s", w.Code, w.Body.String())
	}
	res = send("hello beta")
	if res.Content != "beta reply" {
		t.Fatalf("beta response content = %q, want %q", res.Content, "beta reply")
	}
	gotA, gotB = snapshot()
	if len(gotA) != 1 || len(gotB) != 1 {
		t.Fatalf("calls after beta turn: alpha=%d beta=%d, want 1/1", len(gotA), len(gotB))
	}
	if gotB[0].auth != "Bearer sk-beta-runtime" || gotB[0].model != "beta-model" || gotB[0].path != "/v1/chat/completions" {
		t.Fatalf("beta request = %+v", gotB[0])
	}

	// Switching back must use alpha again; proves selection is read per turn.
	w = jsonCall(t, h, http.MethodPost, "/api/v1/providers/"+alphaID+"/activate", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("activate alpha again = %d %s", w.Code, w.Body.String())
	}
	res = send("hello alpha again")
	if res.Content != "alpha reply" {
		t.Fatalf("second alpha response content = %q", res.Content)
	}
	gotA, gotB = snapshot()
	if len(gotA) != 2 || len(gotB) != 1 {
		t.Fatalf("calls after switching back: alpha=%d beta=%d, want 2/1", len(gotA), len(gotB))
	}
	if gotA[1].auth != "Bearer sk-alpha-runtime" || gotA[1].model != "alpha-model" {
		t.Fatalf("second alpha request = %+v", gotA[1])
	}
}
