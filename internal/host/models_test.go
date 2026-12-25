package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func doModelRequest(t *testing.T, h http.Handler, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	var req *http.Request
	if reader != nil {
		req = httptest.NewRequest(method, "/api/v1/config/models", reader)
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, "/api/v1/config/models", nil)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set(wire.ProtocolHeader, version.Current.String())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func decodeModelList(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("model list = %d %s, want 200", w.Code, w.Body.String())
	}
	var out wire.ModelListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode model list: %v; body=%s", err, w.Body.String())
	}
	return out.Models
}

func TestModelListOpenAICompatible(t *testing.T) {
	const key = "sk-openai-model-list-secret-123"
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		path = r.URL.Path
		if r.Method != http.MethodGet {
			t.Errorf("upstream method = %s, want GET", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-z"},{"id":" gpt-a "},{"id":"gpt-z"},{"id":""},{"id":"gpt-m"}]}`))
	}))
	defer srv.Close()

	a, _ := newTestAPI(t)
	body := `{"base_url":"` + srv.URL + `/v1/","api_key":"` + key + `"}`
	w := doModelRequest(t, a.Handler(), http.MethodPost, body)
	got := decodeModelList(t, w)
	want := []string{"gpt-a", "gpt-m", "gpt-z"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", got, want)
	}
	if auth != "Bearer "+key {
		t.Errorf("upstream Authorization = %q", auth)
	}
	if path != "/v1/models" {
		t.Errorf("upstream path = %q, want /v1/models", path)
	}
	if strings.Contains(w.Body.String(), key) {
		t.Error("model list response leaked the API key")
	}
	if strings.Contains(w.Body.String(), "api_key") {
		t.Errorf("model list response must not echo an api_key field: %s", w.Body.String())
	}
}

func TestModelListAnthropicPaginated(t *testing.T) {
	const key = "sk-ant-model-list-secret-456"
	var calls int32
	var afterIDs, limits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/v1/models" {
			t.Errorf("upstream path = %q, want /v1/models", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Errorf("upstream method = %s, want GET", r.Method)
		}
		if got := r.Header.Get("x-api-key"); got != key {
			t.Errorf("x-api-key = %q, want supplied key", got)
		}
		if got := r.Header.Get("anthropic-version"); got != "2023-06-01" {
			t.Errorf("anthropic-version = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("anthropic must not send Authorization, got %q", got)
		}
		afterIDs = append(afterIDs, r.URL.Query().Get("after_id"))
		limits = append(limits, r.URL.Query().Get("limit"))
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-b"},{"id":"claude-a"}],"has_more":true,"last_id":"claude-b"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-c"},{"id":"claude-a"}],"has_more":false,"last_id":"claude-c"}`))
	}))
	defer srv.Close()

	a, _ := newTestAPI(t)
	body := `{"base_url":"` + srv.URL + `/v1/","protocol":"anthropic","api_key":"` + key + `"}`
	w := doModelRequest(t, a.Handler(), http.MethodPost, body)
	got := decodeModelList(t, w)
	want := []string{"claude-a", "claude-b", "claude-c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", got, want)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("upstream calls = %d, want 2 paginated calls", calls)
	}
	if strings.Join(afterIDs, "|") != "|claude-b" {
		t.Errorf("after_id sequence = %v, want [\"\" claude-b]", afterIDs)
	}
	if strings.Join(limits, ",") != "1000,1000" {
		t.Errorf("limit sequence = %v, want 1000 twice", limits)
	}
	if strings.Contains(w.Body.String(), key) {
		t.Error("model list response leaked the API key")
	}
}

func TestModelListGeminiPaginated(t *testing.T) {
	const key = "AIza-model-list-secret-789"
	var calls int32
	var tokens, sizes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/v1beta/models" {
			t.Errorf("upstream path = %q, want /v1beta/models", r.URL.Path)
		}
		if got := r.Header.Get("x-goog-api-key"); got != key {
			t.Errorf("x-goog-api-key = %q, want supplied key", got)
		}
		if r.URL.Query().Get("key") != "" {
			t.Error("Gemini model list must not put the API key in the URL")
		}
		tokens = append(tokens, r.URL.Query().Get("pageToken"))
		sizes = append(sizes, r.URL.Query().Get("pageSize"))
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro"},{"name":"models/gemini-2.5-flash"}],"nextPageToken":"page-2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.0-flash"},{"name":"models/gemini-2.5-flash"}]}`))
	}))
	defer srv.Close()

	a, _ := newTestAPI(t)
	body := `{"base_url":"` + srv.URL + `/v1beta/","protocol":"gemini","api_key":"` + key + `"}`
	w := doModelRequest(t, a.Handler(), http.MethodPost, body)
	got := decodeModelList(t, w)
	want := []string{"gemini-2.0-flash", "gemini-2.5-flash", "gemini-2.5-pro"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", got, want)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("upstream calls = %d, want 2 paginated calls", calls)
	}
	if strings.Join(tokens, "|") != "|page-2" {
		t.Errorf("pageToken sequence = %v, want [\"\" page-2]", tokens)
	}
	if strings.Join(sizes, ",") != "1000,1000" {
		t.Errorf("pageSize sequence = %v, want 1000 twice", sizes)
	}
	if strings.Contains(w.Body.String(), key) {
		t.Error("model list response leaked the API key")
	}
}

func TestModelListSavedKeyReuseRules(t *testing.T) {
	const savedKey = "sk-saved-model-list-secret"
	const explicitKey = "sk-explicit-model-list-secret"
	var hits int32
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		auths = append(auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"saved-model"}]}`))
		case "/v2/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"explicit-model"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, st := newTestAPI(t)
	ctx := context.Background()
	for key, value := range map[string]string{
		store.SettingLLMBaseURL:  srv.URL + "/v1",
		store.SettingLLMProtocol: "openai",
		store.SettingLLMAPIKey:   savedKey,
		store.SettingLLMModel:    "saved-model",
	} {
		if err := st.SetSetting(ctx, key, value); err != nil {
			t.Fatal(err)
		}
	}
	h := a.Handler()

	// Empty api_key + matching base URL (trailing slash ignored) and protocol:
	// the Host reuses the saved key.
	w := doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v1/","protocol":"openai"}`)
	if got := decodeModelList(t, w); len(got) != 1 || got[0] != "saved-model" {
		t.Fatalf("saved-key reuse models = %v, want [saved-model]", got)
	}
	if atomic.LoadInt32(&hits) != 1 || auths[0] != "Bearer "+savedKey {
		t.Fatalf("saved-key reuse upstream hit = %d auth=%v", hits, auths)
	}
	if strings.Contains(w.Body.String(), savedKey) {
		t.Fatal("saved-key reuse response leaked the saved key")
	}

	// A different base URL must not receive the saved key.
	before := atomic.LoadInt32(&hits)
	w = doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v2","protocol":"openai"}`)
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("saved-key wrong base = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if atomic.LoadInt32(&hits) != before {
		t.Fatal("wrong-base request reached the provider")
	}
	// A different protocol must not receive the saved key either.
	w = doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v1","protocol":"gemini"}`)
	if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
		t.Fatalf("saved-key wrong protocol = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if atomic.LoadInt32(&hits) != before {
		t.Fatal("wrong-protocol request reached the provider")
	}

	// A supplied key overrides the saved key, even for another base URL.
	w = doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v2","protocol":"openai","api_key":"`+explicitKey+`"}`)
	if got := decodeModelList(t, w); len(got) != 1 || got[0] != "explicit-model" {
		t.Fatalf("explicit-key models = %v, want [explicit-model]", got)
	}
	if atomic.LoadInt32(&hits) != before+1 || auths[len(auths)-1] != "Bearer "+explicitKey {
		t.Fatalf("explicit-key upstream auth = %v", auths)
	}
	if strings.Contains(w.Body.String(), explicitKey) {
		t.Fatal("explicit-key response leaked the key")
	}
	// The saved configuration (including the saved key) is unchanged.
	cfg, err := a.readLLMConfig(ctx)
	if err != nil || cfg.APIKey != savedKey || cfg.BaseURL != srv.URL+"/v1" {
		t.Fatalf("saved config changed by model discovery: base=%q keyMatches=%v err=%v", cfg.BaseURL, cfg.APIKey == savedKey, err)
	}
}

func TestModelListValidationAndGuards(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"data":[{"id":"should-not-be-called"}]}`))
	}))
	defer srv.Close()
	a, _ := newTestAPI(t)
	h := a.Handler()

	for name, body := range map[string]string{
		"missing base_url": `{"protocol":"openai","api_key":"sk-validation-secret"}`,
		"invalid base_url": `{"base_url":"ftp://example.test/v1","api_key":"sk-validation-secret"}`,
		"not a url":        `{"base_url":"not a url","api_key":"sk-validation-secret"}`,
		"invalid protocol": `{"base_url":"` + srv.URL + `/v1","protocol":"cohere","api_key":"sk-validation-secret"}`,
		"missing api_key":  `{"base_url":"` + srv.URL + `/v1","protocol":"openai"}`,
		"malformed json":   `{"base_url":`,
	} {
		w := doModelRequest(t, h, http.MethodPost, body)
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
			t.Errorf("%s = %d %s, want 400 BAD_REQUEST", name, w.Code, w.Body.String())
		}
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("validation failures reached the provider %d times", hits)
	}

	// Protocol defaults to openai and accepts an uppercase spelling.
	w := doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v1","protocol":"OpenAI","api_key":"sk-validation-secret"}`)
	if got := decodeModelList(t, w); len(got) != 1 || got[0] != "should-not-be-called" {
		t.Fatalf("default/case-insensitive protocol models = %v", got)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("upstream hits after valid request = %d, want 1", hits)
	}

	// Method, token, protocol header and locked-state guards.
	w = doModelRequest(t, h, http.MethodGet, "")
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodPost || errorCode(t, w.Body.Bytes()) != failure.MethodNotAllowed {
		t.Errorf("GET models = %d allow=%q %s", w.Code, w.Header().Get("Allow"), w.Body.String())
	}
	noAuth := httptest.NewRequest(http.MethodPost, "/api/v1/config/models", strings.NewReader(`{}`))
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, noAuth)
	if rw.Code != http.StatusUnauthorized || errorCode(t, rw.Body.Bytes()) != failure.Unauthorized {
		t.Errorf("models without token = %d %s", rw.Code, rw.Body.String())
	}
	noProto := httptest.NewRequest(http.MethodPost, "/api/v1/config/models", strings.NewReader(`{}`))
	noProto.Header.Set("Authorization", "Bearer "+testToken)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, noProto)
	if rw.Code != http.StatusBadRequest || errorCode(t, rw.Body.Bytes()) != failure.ProtocolIncompatible {
		t.Errorf("models without protocol header = %d %s", rw.Code, rw.Body.String())
	}
	a.locked = true
	w = doModelRequest(t, h, http.MethodPost, `{"base_url":"`+srv.URL+`/v1","api_key":"sk-validation-secret"}`)
	a.locked = false
	if w.Code != http.StatusLocked || errorCode(t, w.Body.Bytes()) != failure.Locked {
		t.Errorf("models while locked = %d %s, want 423 HOST_LOCKED", w.Code, w.Body.String())
	}
}

func TestModelListUpstreamFailuresAndRedaction(t *testing.T) {
	t.Run("non-2xx redacts key for every protocol", func(t *testing.T) {
		for _, tc := range []struct{ protocol, key string }{
			{"openai", "sk-openai-error-secret-aaa"},
			{"anthropic", "sk-ant-error-secret-bbb"},
			{"gemini", "AIza-error-secret-ccc"},
		} {
			key := tc.key
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("invalid credential " + key + " for model catalog"))
			}))
			a, _ := newTestAPI(t)
			body := `{"base_url":"` + srv.URL + `","protocol":"` + tc.protocol + `","api_key":"` + key + `"}`
			w := doModelRequest(t, a.Handler(), http.MethodPost, body)
			srv.Close()
			if w.Code != http.StatusBadGateway || errorCode(t, w.Body.Bytes()) != codeModelListFailed {
				t.Errorf("%s non-2xx = %d %s, want 502 MODEL_LIST_FAILED", tc.protocol, w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), key) {
				t.Errorf("%s error leaked the submitted API key: %s", tc.protocol, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "HTTP 401") || !strings.Contains(w.Body.String(), "[REDACTED]") {
				t.Errorf("%s error should keep the redacted upstream status/preview: %s", tc.protocol, w.Body.String())
			}
		}
	})

	t.Run("invalid JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("this is not json {"))
		}))
		defer srv.Close()
		a, _ := newTestAPI(t)
		w := doModelRequest(t, a.Handler(), http.MethodPost, `{"base_url":"`+srv.URL+`/v1","api_key":"sk-invalid-json-secret"}`)
		if w.Code != http.StatusBadGateway || errorCode(t, w.Body.Bytes()) != codeModelListFailed || !strings.Contains(w.Body.String(), "invalid JSON") {
			t.Errorf("invalid JSON = %d %s, want 502 with invalid JSON", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "sk-invalid-json-secret") {
			t.Error("invalid JSON response leaked the key")
		}
	})

	t.Run("empty list", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[]}`))
		}))
		defer srv.Close()
		a, _ := newTestAPI(t)
		w := doModelRequest(t, a.Handler(), http.MethodPost, `{"base_url":"`+srv.URL+`/v1","api_key":"sk-empty-list-secret"}`)
		if w.Code != http.StatusBadGateway || errorCode(t, w.Body.Bytes()) != codeModelListEmpty {
			t.Errorf("empty list = %d %s, want 502 MODEL_LIST_EMPTY", w.Code, w.Body.String())
		}
	})

	t.Run("timeout", func(t *testing.T) {
		requested := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requested <- struct{}{}
			<-r.Context().Done()
		}))
		defer srv.Close()
		a, _ := newTestAPI(t)
		a.modelsTimeout = 60 * time.Millisecond
		start := time.Now()
		w := doModelRequest(t, a.Handler(), http.MethodPost, `{"base_url":"`+srv.URL+`/v1","api_key":"sk-timeout-secret"}`)
		elapsed := time.Since(start)
		select {
		case <-requested:
		default:
			t.Error("timeout test never reached the upstream provider")
		}
		if w.Code != http.StatusGatewayTimeout || errorCode(t, w.Body.Bytes()) != codeModelListTimeout {
			t.Errorf("timeout = %d %s, want 504 MODEL_LIST_TIMEOUT", w.Code, w.Body.String())
		}
		if elapsed > 2*time.Second {
			t.Errorf("timeout took %v, want the configured short bound", elapsed)
		}
		if strings.Contains(w.Body.String(), "sk-timeout-secret") {
			t.Error("timeout error leaked the key")
		}
	})

	t.Run("secret echoed as a model id is redacted", func(t *testing.T) {
		const key = "sk-model-id-secret-ddd"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"` + key + `"},{"id":"safe-model"}]}`))
		}))
		defer srv.Close()
		a, _ := newTestAPI(t)
		w := doModelRequest(t, a.Handler(), http.MethodPost, `{"base_url":"`+srv.URL+`/v1","api_key":"`+key+`"}`)
		models := decodeModelList(t, w)
		if strings.Join(models, ",") != "[REDACTED],safe-model" {
			t.Errorf("sanitized models = %v, want [[REDACTED] safe-model]", models)
		}
		if strings.Contains(w.Body.String(), key) {
			t.Error("secret echoed as a model id reached the response")
		}
	})
}
