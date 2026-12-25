package host

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

func hostIntPtr(v int) *int { return &v }

func TestPerModelContextSettingsDefaultsPersistenceAndOldClients(t *testing.T) {
	t.Setenv(envContextLimitTokens, "")
	t.Setenv(envCompactAfterTokens, "")
	a, _ := newTestAPI(t)
	h := a.Handler()
	getConfig := func() wire.ConfigResponse {
		t.Helper()
		w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET config = %d %s", w.Code, w.Body.String())
		}
		var cfg wire.ConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := getConfig()
	if cfg.ContextLimitTokens != 128000 || cfg.CompactAfterTokens != 96000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("unconfigured effective context defaults = limit %d threshold %d keep %d, want 128000/96000/100", cfg.ContextLimitTokens, cfg.CompactAfterTokens, cfg.KeepRecentMessages)
	}
	if cfg.SendReasoning {
		t.Fatal("send_reasoning default must be false")
	}

	put := func(in wire.ConfigUpdateRequest) wire.ConfigResponse {
		t.Helper()
		w := jsonCall(t, h, http.MethodPut, "/api/v1/config", in)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT config = %d %s", w.Code, w.Body.String())
		}
		var out wire.ConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	base := "http://example.test/v1"
	cfg = put(wire.ConfigUpdateRequest{
		BaseURL: base, Model: "model-a", APIKey: "k",
		ContextLimitTokens: hostIntPtr(200000), CompactAfterTokens: hostIntPtr(150000), KeepRecentMessages: hostIntPtr(50), SendReasoning: boolPtr(true),
	})
	if cfg.ContextLimitTokens != 200000 || cfg.CompactAfterTokens != 150000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("model-a saved context = %+v", cfg)
	}

	// Old clients omit all three fields: the model's explicit values survive.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-a"})
	if cfg.ContextLimitTokens != 200000 || cfg.CompactAfterTokens != 150000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("old client cleared model-a context: %+v", cfg)
	}
	// Explicit JSON null also means preserve.
	w := jsonRequest(t, h, http.MethodPut, "/api/v1/config", `{"base_url":"`+base+`","model":"model-a","api_key":"","context_limit_tokens":null,"compact_after_tokens":null,"keep_recent_messages":null,"send_reasoning":null}`)
	if w.Code != http.StatusOK {
		t.Fatalf("null context update = %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.ContextLimitTokens != 200000 || cfg.CompactAfterTokens != 150000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("null fields cleared model-a context: %+v", cfg)
	}

	// A different model has independent values (built-in defaults here).
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b"})
	if cfg.ContextLimitTokens != 128000 || cfg.CompactAfterTokens != 96000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("model-b defaults = %+v", cfg)
	}
	if cfg.SendReasoning {
		t.Fatal("model-b send_reasoning default must be false")
	}
	// Only providing limit writes that field for target model-b; threshold is
	// 75% of the new limit and keep uses the default 100.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b", ContextLimitTokens: hostIntPtr(100000)})
	if cfg.ContextLimitTokens != 100000 || cfg.CompactAfterTokens != 75000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("model-b partial limit update = %+v", cfg)
	}
	// Explicit zero threshold means automatic 75% (not rejected, not env).
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b", CompactAfterTokens: hostIntPtr(0)})
	if cfg.CompactAfterTokens != 75000 || cfg.ContextLimitTokens != 100000 {
		t.Fatalf("model-b threshold=0 auto = %+v", cfg)
	}
	// zero is a valid KeepRecentMessages value.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b", KeepRecentMessages: hostIntPtr(0)})
	if cfg.ContextLimitTokens != 100000 || cfg.CompactAfterTokens != 75000 || cfg.KeepRecentMessages != 0 {
		t.Fatalf("model-b keep=0 = %+v", cfg)
	}
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b", SendReasoning: boolPtr(true)})
	if !cfg.SendReasoning || cfg.ContextLimitTokens != 100000 || cfg.CompactAfterTokens != 75000 || cfg.KeepRecentMessages != 0 {
		t.Fatalf("model-b send_reasoning-only update = %+v", cfg)
	}
	// Changing the active model back must show model-a's untouched values.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-a"})
	if cfg.ContextLimitTokens != 200000 || cfg.CompactAfterTokens != 150000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("model-a after model-b updates = %+v", cfg)
	}

	// Simultaneous model rename + settings targets the effective new model.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-renamed", ContextLimitTokens: hostIntPtr(300000), CompactAfterTokens: hostIntPtr(200000), KeepRecentMessages: hostIntPtr(2), SendReasoning: boolPtr(false)})
	if cfg.Model != "model-renamed" || cfg.ContextLimitTokens != 300000 || cfg.CompactAfterTokens != 200000 || cfg.KeepRecentMessages != 2 || cfg.SendReasoning {
		t.Fatalf("renamed model context = %+v", cfg)
	}
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-a"})
	if cfg.ContextLimitTokens != 200000 || cfg.CompactAfterTokens != 150000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("model-a polluted by model-renamed: %+v", cfg)
	}
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-b"})
	if cfg.ContextLimitTokens != 100000 || cfg.CompactAfterTokens != 75000 || cfg.KeepRecentMessages != 0 || !cfg.SendReasoning {
		t.Fatalf("model-b after switch = %+v", cfg)
	}

	// Upper bounds are accepted and persisted.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "model-max", ContextLimitTokens: hostIntPtr(4000000), CompactAfterTokens: hostIntPtr(0), KeepRecentMessages: hostIntPtr(1000)})
	if cfg.ContextLimitTokens != 4000000 || cfg.CompactAfterTokens != 3000000 || cfg.KeepRecentMessages != 1000 {
		t.Fatalf("max boundary context = %+v, want 4000000/3000000/1000", cfg)
	}
}

func TestPerModelContextSettingsValidation(t *testing.T) {
	t.Setenv(envContextLimitTokens, "")
	t.Setenv(envCompactAfterTokens, "")
	a, _ := newTestAPI(t)
	h := a.Handler()
	base := "http://example.test/v1"
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: base, Model: "guard", APIKey: "k",
		ContextLimitTokens: hostIntPtr(100000), CompactAfterTokens: hostIntPtr(80000), KeepRecentMessages: hostIntPtr(50), SendReasoning: boolPtr(true),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("initial config = %d %s", w.Code, w.Body.String())
	}
	bad := []struct {
		name string
		in   wire.ConfigUpdateRequest
	}{
		{"limit zero", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", ContextLimitTokens: hostIntPtr(0)}},
		{"limit negative", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", ContextLimitTokens: hostIntPtr(-5)}},
		{"limit too large", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", ContextLimitTokens: hostIntPtr(4000001)}},
		{"threshold negative", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", CompactAfterTokens: hostIntPtr(-1)}},
		{"threshold too large", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", CompactAfterTokens: hostIntPtr(4000001)}},
		{"threshold exceeds existing limit", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", CompactAfterTokens: hostIntPtr(100001)}},
		{"lower limit below existing threshold", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", ContextLimitTokens: hostIntPtr(50000)}},
		{"keep negative", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", KeepRecentMessages: hostIntPtr(-1)}},
		{"keep too large", wire.ConfigUpdateRequest{BaseURL: base, Model: "guard", KeepRecentMessages: hostIntPtr(1001)}},
		{"new model invalid context", wire.ConfigUpdateRequest{BaseURL: base, Model: "new-bad", ContextLimitTokens: hostIntPtr(0), KeepRecentMessages: hostIntPtr(2)}},
		{"new model threshold exceeds new limit", wire.ConfigUpdateRequest{BaseURL: base, Model: "new-bad", ContextLimitTokens: hostIntPtr(1000), CompactAfterTokens: hostIntPtr(1001)}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			w := jsonCall(t, h, http.MethodPut, "/api/v1/config", tc.in)
			if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
				t.Fatalf("invalid update = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
			}
		})
	}
	// Wrong JSON scalar types are also 400 BAD_REQUEST, not coerced.
	for _, raw := range []string{
		`{"base_url":"http://example.test/v1","model":"guard","context_limit_tokens":100.5}`,
		`{"base_url":"http://example.test/v1","model":"guard","keep_recent_messages":"50"}`,
		`{"base_url":"http://example.test/v1","model":"guard","compact_after_tokens":true}`,
		`{"base_url":"http://example.test/v1","model":"guard","send_reasoning":"yes"}`,
		`{"base_url":"http://example.test/v1","model":"guard","send_reasoning":1}`,
	} {
		w := jsonRequest(t, h, http.MethodPut, "/api/v1/config", raw)
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
			t.Errorf("non-integer field = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
		}
	}
	// None of the rejected requests may change the active model or its values.
	w = jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET after invalid updates = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Model != "guard" || cfg.ContextLimitTokens != 100000 || cfg.CompactAfterTokens != 80000 || cfg.KeepRecentMessages != 50 || !cfg.SendReasoning {
		t.Fatalf("invalid requests mutated config: %+v", cfg)
	}
	w = jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: base, Model: "new-bad"})
	if w.Code != http.StatusOK {
		t.Fatalf("switching to new-bad = %d %s", w.Code, w.Body.String())
	}
	cfg = wire.ConfigResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.ContextLimitTokens != 128000 || cfg.CompactAfterTokens != 96000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("rejected new-bad values leaked: %+v", cfg)
	}
	if cfg.SendReasoning {
		t.Fatal("rejected new-bad send_reasoning leaked true")
	}
}

func TestContextSettingsEnvironmentFallbackAndExplicitOverride(t *testing.T) {
	t.Setenv(envContextLimitTokens, "30000")
	t.Setenv(envCompactAfterTokens, "20000")
	a, _ := newTestAPI(t)
	h := a.Handler()
	base := "http://example.test/v1"
	put := func(in wire.ConfigUpdateRequest) wire.ConfigResponse {
		t.Helper()
		w := jsonCall(t, h, http.MethodPut, "/api/v1/config", in)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT config = %d %s", w.Code, w.Body.String())
		}
		var out wire.ConfigResponse
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	cfg := put(wire.ConfigUpdateRequest{BaseURL: base, Model: "env-default"})
	if cfg.ContextLimitTokens != 30000 || cfg.CompactAfterTokens != 20000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("env fallback = %+v, want 30000/20000/100", cfg)
	}
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "explicit", ContextLimitTokens: hostIntPtr(50000), CompactAfterTokens: hostIntPtr(30000), KeepRecentMessages: hostIntPtr(2)})
	if cfg.ContextLimitTokens != 50000 || cfg.CompactAfterTokens != 30000 || cfg.KeepRecentMessages != 2 {
		t.Fatalf("explicit over env = %+v", cfg)
	}
	// only limit is explicit; threshold falls back to env and keep to built-in.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "partial", ContextLimitTokens: hostIntPtr(80000)})
	if cfg.ContextLimitTokens != 80000 || cfg.CompactAfterTokens != 20000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("partial explicit with env threshold = %+v, want 80000/20000/100", cfg)
	}
	// explicit threshold overrides env; explicit limit is also required for the
	// larger threshold to fit.
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "explicit-threshold", ContextLimitTokens: hostIntPtr(80000), CompactAfterTokens: hostIntPtr(50000)})
	if cfg.CompactAfterTokens != 50000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("explicit threshold over env = %+v", cfg)
	}
	cfg = put(wire.ConfigUpdateRequest{BaseURL: base, Model: "env-default"})
	if cfg.ContextLimitTokens != 30000 || cfg.CompactAfterTokens != 20000 || cfg.KeepRecentMessages != 100 {
		t.Fatalf("env-default after explicit models = %+v", cfg)
	}

	// env limit only => threshold is 75% of that limit.
	t.Setenv(envCompactAfterTokens, "")
	t.Setenv(envContextLimitTokens, "40000")
	w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET env limit only = %d %s", w.Code, w.Body.String())
	}
	var got wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.ContextLimitTokens != 40000 || got.CompactAfterTokens != 30000 || got.KeepRecentMessages != 100 {
		t.Fatalf("env limit only effective = %+v, want 40000/30000/100", got)
	}

	// Compatibility: env threshold only over the default limit raises the env
	// limit to the threshold, as the previous agent resolver did.
	t.Setenv(envContextLimitTokens, "")
	t.Setenv(envCompactAfterTokens, "200000")
	w = jsonCall(t, h, http.MethodGet, "/api/v1/config", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET env threshold only = %d %s", w.Code, w.Body.String())
	}
	got = wire.ConfigResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.ContextLimitTokens != 200000 || got.CompactAfterTokens != 200000 || got.KeepRecentMessages != 100 {
		t.Fatalf("env threshold only effective = %+v, want 200000/200000/100", got)
	}
}

func TestHostBuildAgentUsesPerModelBudgetOverEnv(t *testing.T) {
	t.Setenv(envContextLimitTokens, "50000")
	t.Setenv(envCompactAfterTokens, "10000")
	a, _ := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if err := os.WriteFile(filepath.Join(workdir, "model-note.txt"), []byte("model context note"), 0o644); err != nil {
		t.Fatal(err)
	}
	var providerCalls int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls++
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		switch providerCalls {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_model_read", "read_file", `{"description":"Read model note for context budget test","path":"model-note.txt"}`, 17000, 10))
		case 2:
			if tools, _ := decoded["tools"].([]any); len(tools) != 0 {
				t.Errorf("summary call exposed %d tools", len(tools))
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("MODEL_BRIEF", 100, 20))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("Got It", 5, 1))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("MODEL_FINAL", 30, 5))
		}
	}))
	defer provider.Close()
	h := a.Handler()
	keepZero := 0
	configBody := wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "model-override", APIKey: "k",
		ContextLimitTokens: hostIntPtr(40000), CompactAfterTokens: hostIntPtr(16500), KeepRecentMessages: &keepZero,
	}
	w := jsonCall(t, h, http.MethodPut, "/api/v1/config", configBody)
	if w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.ContextLimitTokens != 40000 || cfg.CompactAfterTokens != 16500 || cfg.KeepRecentMessages != 0 {
		t.Fatalf("PUT config effective context = %+v, want 40000/16500/0 over env", cfg)
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "model budget integration"})
	var session wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &session)
	w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: "read the model note"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if res.Compactions != 1 || res.Content != "MODEL_FINAL" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v, want compaction under explicit model threshold", res)
	}
	var boundary sessionlog.SystemMessageData
	found := false
	for _, e := range res.Entries {
		if e.Type == sessionlog.TypeSystem {
			if err := sessionlog.DecodeData(e, &boundary); err != nil {
				t.Fatal(err)
			}
			found = boundary.Compaction
		}
	}
	if !found || boundary.TriggerTokens != 16500 || boundary.Text != "MODEL_BRIEF" {
		t.Fatalf("boundary = %+v (found %v), want per-model trigger 16500 not env 10000", boundary, found)
	}
	if len(boundary.KeptMessages) != 0 {
		t.Fatalf("explicit keep_recent_messages=0 wrote %d kept messages", len(boundary.KeptMessages))
	}
	if providerCalls != 4 {
		t.Fatalf("provider calls = %d, want main + summary + ack + final", providerCalls)
	}
	if len(res.Messages) != 4 || res.Messages[0].Role != "user" || !strings.Contains(res.Messages[0].Content, "MODEL_BRIEF") || res.Messages[1].Role != "assistant" || res.Messages[1].Content != "Got It" || res.Messages[2].Role != "user" || res.Messages[2].Content != sessionlog.CompactionContinueMessage || res.Messages[3].Role != "assistant" || res.Messages[3].Content != "MODEL_FINAL" {
		t.Fatalf("projection = %+v, want summary handshake + final", res.Messages)
	}
}
