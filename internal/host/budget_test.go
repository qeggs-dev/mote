package host

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestContextBudgetEnvParsing(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		wantLimit int
		wantAfter int
		wantErr   bool
	}{
		{name: "unset"},
		{name: "only limit", env: map[string]string{envContextLimitTokens: "4096"}, wantLimit: 4096},
		{name: "both", env: map[string]string{envContextLimitTokens: " 4096 ", envCompactAfterTokens: " 3000 "}, wantLimit: 4096, wantAfter: 3000},
		{name: "only after", env: map[string]string{envCompactAfterTokens: "200000"}, wantAfter: 200000},
		{name: "empty values mean default", env: map[string]string{envContextLimitTokens: " ", envCompactAfterTokens: ""}},
		{name: "after exceeds limit", env: map[string]string{envContextLimitTokens: "100", envCompactAfterTokens: "101"}, wantErr: true},
		{name: "zero limit", env: map[string]string{envContextLimitTokens: "0"}, wantErr: true},
		{name: "negative after", env: map[string]string{envCompactAfterTokens: "-5"}, wantErr: true},
		{name: "non numeric", env: map[string]string{envContextLimitTokens: "many"}, wantErr: true},
		{name: "float", env: map[string]string{envCompactAfterTokens: "1.5"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := contextBudgetFromMap(tc.env)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("contextBudgetFromMap(%v) accepted invalid env: %+v", tc.env, got)
				}
				return
			}
			if err != nil || got.ContextLimitTokens != tc.wantLimit || got.CompactAfterTokens != tc.wantAfter {
				t.Fatalf("contextBudgetFromMap(%v) = %+v, %v; want limit %d after %d", tc.env, got, err, tc.wantLimit, tc.wantAfter)
			}
		})
	}
}

func TestInvalidContextBudgetEnvReturnsConfigurationRequired(t *testing.T) {
	cases := []struct {
		name     string
		limitEnv string
		afterEnv string
	}{
		{name: "non numeric limit", limitEnv: "lots"},
		{name: "zero after", afterEnv: "0"},
		{name: "after exceeds limit", limitEnv: "500", afterEnv: "501"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newTestAPI(t)
			a.workdir = t.TempDir()
			h := a.Handler()
			w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: "http://example.test/v1", Model: "m", APIKey: "k"})
			if w.Code != http.StatusOK {
				t.Fatalf("config = %d %s", w.Code, w.Body.String())
			}
			create := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "budget"})
			var created wire.SessionResponse
			if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
				t.Fatal(err)
			}
			t.Setenv(envContextLimitTokens, tc.limitEnv)
			t.Setenv(envCompactAfterTokens, tc.afterEnv)
			w = jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+created.Session.ID+"/messages", wire.SendMessageRequest{Text: "hi"})
			if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.ConfigurationRequired {
				t.Fatalf("send with invalid budget env = %d %s, want 400 CONFIG_REQUIRED", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "invalid") {
				t.Errorf("configuration error should explain the invalid env: %s", w.Body.String())
			}
		})
	}
}

// TestHostBuildAgentUsesCompactionBudgetFromEnv drives the real Host API with
// a fake OpenAI endpoint. The configured compact threshold must trigger a
// tools-free summary call, persist a Compaction boundary, and continue.
func TestHostBuildAgentUsesCompactionBudgetFromEnv(t *testing.T) {
	t.Setenv(envContextLimitTokens, "30000")
	// The stage-15 toolset (26 tools with elevated schemas and title) raises the baseline
	// prompt estimate, so this calibrated threshold sits above the initial
	// estimate and below the first provider-reported usage.
	t.Setenv(envCompactAfterTokens, "16000")
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if err := os.WriteFile(filepath.Join(workdir, "note.txt"), []byte("note for compaction test"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("provider request JSON: %v", err)
		}
		mu.Lock()
		requests = append(requests, decoded)
		call := len(requests) // 0-based after append below
		mu.Unlock()
		switch call {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_read", "read_file", `{"description":"Read the note for the user","path":"note.txt"}`, 18000, 10))
		case 2:
			if tools, _ := decoded["tools"].([]any); len(tools) != 0 {
				t.Errorf("summary request exposed %d tools", len(tools))
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("HOST_BRIEF: read note.txt; answer pending", 800, 100))
		case 3:
			if tools, _ := decoded["tools"].([]any); len(tools) != 0 {
				t.Errorf("ack request exposed %d tools", len(tools))
			}
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("Got It", 20, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("HOST_FINAL", 50, 10))
		default:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected call", 1, 1))
		}
	}))
	defer provider.Close()

	h := a.Handler()
	systemPrompt := "SHARED_SYSTEM_PROMPT"
	keepZero := 0
	if w := jsonCall(t, h, http.MethodGet, "/api/v1/config", nil); w.Code != http.StatusOK {
		t.Fatalf("initial config = %d %s", w.Code, w.Body.String())
	}
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "sk-test",
		SystemPrompt: &systemPrompt, KeepRecentMessages: &keepZero,
	}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	} else {
		var cfg wire.ConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.ContextLimitTokens != 30000 || cfg.CompactAfterTokens != 16000 || cfg.KeepRecentMessages != 0 {
			t.Fatalf("effective env-fallback config = %+v, want 30000/16000/0", cfg)
		}
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "env compaction"})
	var session wire.SessionResponse
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: "read the note"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Compactions != 1 || res.Content != "HOST_FINAL" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v, want one compaction, 2 main steps, 1 tool", res)
	}
	if want := (llm.Usage{PromptTokens: 18870, CompletionTokens: 125, TotalTokens: 18995}); res.Usage != want {
		t.Fatalf("usage = %+v, want %+v including summary and ack usage", res.Usage, want)
	}
	if len(res.Messages) != 4 || res.Messages[0].Role != "user" || !strings.Contains(res.Messages[0].Content, "HOST_BRIEF: read note.txt; answer pending") || !strings.Contains(res.Messages[0].Content, "Got It") || res.Messages[1].Role != "assistant" || res.Messages[1].Content != "Got It" || res.Messages[2].Role != "user" || res.Messages[2].Content != sessionlog.CompactionContinueMessage || res.Messages[3].Role != "assistant" || res.Messages[3].Content != "HOST_FINAL" {
		t.Fatalf("messages projection = %+v, want summary user handshake + final", res.Messages)
	}
	var boundary sessionlog.SystemMessageData
	found := 0
	for _, e := range res.Entries {
		if e.Type != sessionlog.TypeSystem {
			continue
		}
		if err := sessionlog.DecodeData(e, &boundary); err != nil {
			t.Fatal(err)
		}
		if boundary.Compaction {
			found++
		}
	}
	if found != 1 || boundary.TriggerTokens != 16000 || boundary.OriginalMessages != 3 || boundary.Strategy != sessionlog.CompactionStrategySummary || boundary.Ack != "Got It" || boundary.AckUsage == nil || boundary.AckUsage.TotalTokens != 25 || boundary.ContinueMessage != sessionlog.CompactionContinueMessage {
		t.Fatalf("persisted compaction boundary = %+v (count %d)", boundary, found)
	}
	// The old user/assistant/tool entries are still present before the boundary.
	if len(res.Entries) != 6 || res.Entries[4].Type != sessionlog.TypeSystem || res.Entries[5].Type != sessionlog.TypeAssistant {
		t.Fatalf("entry sequence = %+v", res.Entries)
	}
	log, err := st.ListLog(t.Context(), session.Session.ID)
	if err != nil || len(log) != 6 || !strings.Contains(string(log[0].Data), "read the note") {
		t.Fatalf("full log lost old user row: %v %+v", err, log)
	}
	mu.Lock()
	count := len(requests)
	mu.Unlock()
	if count != 4 {
		t.Fatalf("provider requests = %d, want main + summary + ack + final", count)
	}
}
