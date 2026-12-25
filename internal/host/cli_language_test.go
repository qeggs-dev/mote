package host

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func getHostConfig(t *testing.T, h http.Handler) wire.ConfigResponse {
	t.Helper()
	w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET config = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode config: %v", err)
	}
	return cfg
}

func TestCLILanguageDefaultPersistAndNormalize(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	ctx := context.Background()

	// Default when the setting is absent.
	w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"cli_language":"en"`) {
		t.Fatalf("default config = %d %s, want cli_language en", w.Code, w.Body.String())
	}
	if cfg := getHostConfig(t, h); cfg.CLILanguage != "en" {
		t.Fatalf("default cli_language = %q, want en", cfg.CLILanguage)
	}

	// A language-only update works before any model endpoint is configured.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "JA"})
	if w.Code != http.StatusOK {
		t.Fatalf("language-only update before model setup = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.CLILanguage != "ja" || cfg.BaseURL != "" || cfg.Model != "" {
		t.Fatalf("language-only response = %+v", cfg)
	}
	stored, ok, err := st.GetSetting(ctx, settingCLILanguage)
	if err != nil || !ok || stored != "ja" {
		t.Fatalf("stored cli.language = %q (ok=%v err=%v), want ja", stored, ok, err)
	}

	// Configuring the model with an old-style payload (no cli_language) keeps it.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{
		"base_url": "http://example.test/v1", "model": "model-a", "api_key": "sk-cli-lang-secret",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("configure without cli_language = %d %s", w.Code, w.Body.String())
	}
	if cfg = getHostConfig(t, h); cfg.CLILanguage != "ja" || cfg.Model != "model-a" || !cfg.APIKeySet {
		t.Fatalf("old client overwrote cli_language or config: %+v", cfg)
	}
	// Global, not per-model: switching models without the field keeps the value.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{
		"base_url": "http://example.test/v1", "model": "model-b",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("switch model = %d %s", w.Code, w.Body.String())
	}
	if cfg = getHostConfig(t, h); cfg.CLILanguage != "ja" || cfg.Model != "model-b" {
		t.Fatalf("cli_language must be global across models: %+v", cfg)
	}

	// Case-insensitive canonicalization for all 12 locale codes.
	for _, tc := range []struct{ input, want string }{
		{"ZH-cn", "zh-CN"}, {"zh-tw", "zh-TW"}, {"EN", "en"}, {"Ja", "ja"},
		{"KO", "ko"}, {"es", "es"}, {"FR", "fr"}, {"de", "de"},
		{"It", "it"}, {"PT-br", "pt-BR"}, {"RU", "ru"}, {"vi", "vi"},
	} {
		w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": tc.input})
		if w.Code != http.StatusOK {
			t.Errorf("cli_language %q = %d %s", tc.input, w.Code, w.Body.String())
			continue
		}
		var got wire.ConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.CLILanguage != tc.want {
			t.Errorf("cli_language %q canonical = %q (err=%v), want %q", tc.input, got.CLILanguage, err, tc.want)
		}
	}

	// An explicitly blank value resets to the default locale.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "  "})
	if w.Code != http.StatusOK {
		t.Fatalf("blank cli_language = %d %s, want reset to default", w.Code, w.Body.String())
	}
	if cfg = getHostConfig(t, h); cfg.CLILanguage != "en" {
		t.Fatalf("blank cli_language reset = %q, want en", cfg.CLILanguage)
	}
}

func TestCLILanguageValidationAndNoPartialWrites(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()

	// A valid baseline.
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{
		"base_url": "http://example.test/v1", "model": "model-a", "cli_language": "fr",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("baseline config = %d %s", w.Code, w.Body.String())
	}

	// Invalid locale codes are rejected even when the rest of the payload is valid.
	for _, bad := range []string{"klingon", "zh", "zh-Hans", "pt-PT", "en_US"} {
		w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{
			"base_url": "http://example.test/v2", "model": "must-not-write", "cli_language": bad,
		})
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
			t.Errorf("cli_language %q = %d %s, want 400 BAD_REQUEST", bad, w.Code, w.Body.String())
		}
	}
	// The rejected updates did not write any partial field.
	cfg := getHostConfig(t, h)
	if cfg.BaseURL != "http://example.test/v1" || cfg.Model != "model-a" || cfg.CLILanguage != "fr" {
		t.Fatalf("invalid cli_language produced partial writes: %+v", cfg)
	}

	// A language-only payload is still accepted with an invalid language? no:
	// it must be a valid value, and the existing config must stay intact.
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", map[string]any{"cli_language": "klingon"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid language-only update = %d %s, want 400", w.Code, w.Body.String())
	}
	if cfg = getHostConfig(t, h); cfg.CLILanguage != "fr" || cfg.Model != "model-a" {
		t.Fatalf("invalid language-only update changed config: %+v", cfg)
	}

	// Partial model configuration is still rejected; cli_language does not
	// open a loophole for missing base_url/model.
	for name, body := range map[string]map[string]any{
		"base URL only + language": {"base_url": "http://example.test/v1", "cli_language": "de"},
		"model only + language":    {"model": "model-a", "cli_language": "de"},
		"api key only + language":  {"api_key": "sk-only-key", "cli_language": "de"},
	} {
		w = jsonCall(t, h, http.MethodPut, "/api/v1/config", body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", name, w.Code, w.Body.String())
		}
	}
	if cfg = getHostConfig(t, h); cfg.CLILanguage != "fr" || cfg.Model != "model-a" || cfg.APIKeySet {
		t.Fatalf("partial + language requests changed config: %+v", cfg)
	}
}
