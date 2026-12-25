package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

type recordedRequest struct {
	Method        string
	Path          string
	Authorization string
	Protocol      string
	Body          string
}

type fakeState struct {
	mu            sync.Mutex
	config        wire.ConfigResponse
	apiKey        string
	sessions      []store.Session
	messages      map[string][]llm.Message
	next          int
	requests      []recordedRequest
	configUpdates []wire.ConfigUpdateRequest
	// webuiURL is the value returned by the fake Host GET /api/v1/webui.
	webuiURL string

	// getConfigStatus, when non-zero, makes GET /api/v1/config fail with that status.
	getConfigStatus int
	// updateError, when set, makes PUT /api/v1/config fail with that message.
	// The placeholder {{key}} is replaced by the submitted API key.
	updateError string
	// reply, when set, returns the messages appended after the user message.
	reply func(id, text string) []llm.Message
	// configRead receives a signal on every successful GET /api/v1/config.
	configRead chan struct{}
}

func newFakeHost(t *testing.T) (*httptest.Server, *fakeState) {
	t.Helper()
	st := &fakeState{messages: map[string][]llm.Message{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rec := recordedRequest{
			Method:        r.Method,
			Path:          r.URL.Path,
			Authorization: r.Header.Get("Authorization"),
			Protocol:      r.Header.Get(wire.ProtocolHeader),
			Body:          string(body),
		}
		st.mu.Lock()
		st.requests = append(st.requests, rec)
		st.mu.Unlock()

		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
			return
		}
		if rec.Authorization != "Bearer tok" || rec.Protocol != version.Current.String() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "denied"))
			return
		}
		switch {
		case r.URL.Path == "/api/v1/status":
			_ = json.NewEncoder(w).Encode(wire.StatusResponse{Status: "ok", PID: 4242, Version: "0.1.0-test", Protocol: version.Current, SchemaVersion: store.SchemaVersion, StartedAt: "2026-01-02T03:04:05Z"})
		case r.URL.Path == "/api/v1/config" && r.Method == http.MethodGet:
			st.mu.Lock()
			status := st.getConfigStatus
			cfg := st.config
			ch := st.configRead
			st.mu.Unlock()
			if status != 0 {
				w.WriteHeader(status)
				_ = failure.WriteJSON(w, failure.New(failure.Internal, "config unavailable"))
				return
			}
			if ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
			_ = json.NewEncoder(w).Encode(cfg)
		case r.URL.Path == "/api/v1/config" && r.Method == http.MethodPut:
			var in wire.ConfigUpdateRequest
			_ = json.Unmarshal(body, &in)
			st.mu.Lock()
			st.configUpdates = append(st.configUpdates, in)
			if st.updateError != "" {
				msg := strings.ReplaceAll(st.updateError, "{{key}}", in.APIKey)
				st.mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "%s", msg))
				return
			}
			if in.CLILanguage != nil {
				code := strings.TrimSpace(*in.CLILanguage)
				if code == "" {
					st.config.CLILanguage = "en"
				} else if norm, ok := NormalizeLanguage(code); ok {
					st.config.CLILanguage = norm
				} else {
					st.mu.Unlock()
					w.WriteHeader(http.StatusBadRequest)
					_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "cli_language must be one of %s", LanguageList()))
					return
				}
			}
			if in.APIKey != "" {
				st.apiKey = in.APIKey
				st.config.APIKeySet = true
			}
			st.config.BaseURL, st.config.Model = in.BaseURL, in.Model
			cfg := st.config
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(cfg)
		case r.URL.Path == "/api/v1/sessions" && r.Method == http.MethodGet:
			st.mu.Lock()
			sessions := append([]store.Session(nil), st.sessions...)
			st.mu.Unlock()
			if sessions == nil {
				sessions = []store.Session{}
			}
			_ = json.NewEncoder(w).Encode(wire.SessionListResponse{Sessions: sessions})
		case r.URL.Path == "/api/v1/webui" && r.Method == http.MethodGet:
			st.mu.Lock()
			webURL := st.webuiURL
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(wire.WebUIResponse{Available: webURL != "", URL: webURL})
		case r.URL.Path == "/api/v1/sessions" && r.Method == http.MethodPost:
			var in wire.CreateSessionRequest
			_ = json.Unmarshal(body, &in)
			st.mu.Lock()
			st.next++
			sess := store.Session{ID: fmt.Sprintf("ses_%04d", st.next), Title: in.Title, CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-02T03:04:05Z"}
			st.sessions = append([]store.Session{sess}, st.sessions...)
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(wire.SessionResponse{Session: sess})
		case strings.HasPrefix(r.URL.Path, "/api/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/messages"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/sessions/"), "/messages")
			st.mu.Lock()
			idx := -1
			for i := range st.sessions {
				if st.sessions[i].ID == id {
					idx = i
					break
				}
			}
			if idx < 0 {
				st.mu.Unlock()
				w.WriteHeader(http.StatusNotFound)
				_ = failure.WriteJSON(w, failure.New(failure.NotFound, "session not found"))
				return
			}
			sess := st.sessions[idx]
			if r.Method == http.MethodGet {
				msgs := append([]llm.Message(nil), st.messages[id]...)
				st.mu.Unlock()
				if msgs == nil {
					msgs = []llm.Message{}
				}
				_ = json.NewEncoder(w).Encode(wire.MessageListResponse{Session: sess, Messages: msgs})
				return
			}
			var in wire.SendMessageRequest
			_ = json.Unmarshal(body, &in)
			msgs := append([]llm.Message(nil), st.messages[id]...)
			msgs = append(msgs, llm.Message{Role: llm.RoleUser, Content: in.Text})
			extra := []llm.Message{{Role: llm.RoleAssistant, Content: "echo: " + in.Text}}
			if st.reply != nil {
				extra = st.reply(id, in.Text)
			}
			msgs = append(msgs, extra...)
			st.messages[id] = msgs
			outMsgs := append([]llm.Message(nil), msgs...)
			st.mu.Unlock()
			content := ""
			toolCalls := 0
			for _, m := range extra {
				if m.Role == llm.RoleAssistant {
					if m.Content != "" {
						content = m.Content
					}
					toolCalls += len(m.ToolCalls)
				}
			}
			steps := len(extra)
			if steps == 0 {
				steps = 1
			}
			_ = json.NewEncoder(w).Encode(wire.SendMessageResponse{Content: content, Steps: steps, ToolCalls: toolCalls, Usage: llm.Usage{TotalTokens: 42}, Messages: outMsgs})
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, st
}

func (st *fakeState) requestLog() []recordedRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]recordedRequest(nil), st.requests...)
}

func (st *fakeState) updates() []wire.ConfigUpdateRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]wire.ConfigUpdateRequest(nil), st.configUpdates...)
}

func (st *fakeState) messagesFor(id string) []llm.Message {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]llm.Message(nil), st.messages[id]...)
}

func (st *fakeState) sessionList() []store.Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]store.Session(nil), st.sessions...)
}

func countRequests(reqs []recordedRequest, method, path string) int {
	n := 0
	for _, r := range reqs {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func assertProtectedRequests(t *testing.T, reqs []recordedRequest, token string) {
	t.Helper()
	protected := 0
	for _, r := range reqs {
		if r.Path == "/version" {
			continue
		}
		protected++
		if r.Authorization != "Bearer "+token {
			t.Errorf("%s %s Authorization = %q, want Bearer %s", r.Method, r.Path, r.Authorization, token)
		}
		if r.Protocol != version.Current.String() {
			t.Errorf("%s %s %s = %q, want %q", r.Method, r.Path, wire.ProtocolHeader, r.Protocol, version.Current.String())
		}
	}
	if protected == 0 {
		t.Fatal("no protected Host requests were recorded")
	}
}

func TestRunHelpStatusVersion(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader("/help\n/status\n/version\n/quit\n"), Out: &out, Err: &errOut})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"connected to host 0.1.0-test",
		"Commands:", "/config", "/exit",
		"status: ok",
		"schema version: 4",
		"host pid: 4242",
		"host version: 0.1.0-test",
		"protocol: " + version.Current.String(),
		"model not configured",
		"/config set URL MODEL [KEY]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q", errOut.String())
	}
	assertProtectedRequests(t, st.requestLog(), "tok")
}

func TestRunStartupConfigHint(t *testing.T) {
	t.Run("unconfigured", func(t *testing.T) {
		srv, st := newFakeHost(t)
		defer srv.Close()
		var out, errOut bytes.Buffer
		if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"model not configured", "/config set URL MODEL [KEY]"} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
		if errOut.Len() != 0 {
			t.Errorf("stderr = %q", errOut.String())
		}
		if n := countRequests(st.requestLog(), http.MethodGet, "/api/v1/config"); n != 1 {
			t.Errorf("startup config reads = %d, want 1", n)
		}
	})

	t.Run("configured", func(t *testing.T) {
		srv, st := newFakeHost(t)
		st.config = wire.ConfigResponse{BaseURL: "https://llm.example.test/v1", Model: "model-ready", APIKeySet: true}
		st.apiKey = "sk-startup-secret"
		defer srv.Close()
		var out, errOut bytes.Buffer
		if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"model model-ready configured", "base_url: https://llm.example.test/v1", "api_key_set: true"} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "not configured") {
			t.Errorf("configured host reported as unconfigured:\n%s", got)
		}
		if strings.Contains(got+errOut.String(), "sk-startup-secret") {
			t.Fatal("startup hint leaked the API key")
		}
		if n := countRequests(st.requestLog(), http.MethodGet, "/api/v1/config"); n != 1 {
			t.Errorf("startup config reads = %d, want 1", n)
		}
	})

	t.Run("configured without api key", func(t *testing.T) {
		srv, st := newFakeHost(t)
		st.config = wire.ConfigResponse{BaseURL: "https://llm.example.test/v1", Model: "model-nokey"}
		defer srv.Close()
		var out, errOut bytes.Buffer
		if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &errOut}); err != nil {
			t.Fatal(err)
		}
		got := out.String()
		for _, want := range []string{"model model-nokey configured", "api_key_set: false", "api_key_set is false"} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q:\n%s", want, got)
			}
		}
	})
}

func TestRunConfigReadFailureDoesNotExit(t *testing.T) {
	srv, st := newFakeHost(t)
	st.getConfigStatus = http.StatusInternalServerError
	defer srv.Close()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader("/status\n/quit\n"), Out: &out, Err: &errOut})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "warning: could not read LLM config") {
		t.Errorf("stderr missing warning: %q", errOut.String())
	}
	if !strings.Contains(out.String(), "status: ok") {
		t.Errorf("CLI did not continue after config read failure:\n%s", out.String())
	}
}

func TestRunConfigShowAndSet(t *testing.T) {
	srv, st := newFakeHost(t)
	st.config = wire.ConfigResponse{BaseURL: "https://old.example.test/v1", Model: "old-model", APIKeySet: true}
	st.apiKey = "sk-startup-secret"
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := strings.Join([]string{
		"/config",
		"/config show",
		"/config set https://llm.example.test/v1 model-x sk-first-secret",
		"/config set model model-y",
		"/config set base_url https://llm2.example.test/v1",
		"/config set api_key sk-second-secret",
		"/config",
		"/quit",
	}, "\n") + "\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"base_url: https://old.example.test/v1",
		"model: old-model",
		"base_url: https://llm.example.test/v1",
		"model: model-x",
		"base_url: https://llm2.example.test/v1",
		"model: model-y",
		"model: model-y\napi_key_set: true",
		"api_key_set: true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	for _, secret := range []string{"sk-startup-secret", "sk-first-secret", "sk-second-secret"} {
		if strings.Contains(got+errOut.String(), secret) {
			t.Fatalf("CLI output leaked the API key %q", secret)
		}
	}
	if st.config.BaseURL != "https://llm2.example.test/v1" || st.config.Model != "model-y" || !st.config.APIKeySet || st.apiKey != "sk-second-secret" {
		t.Fatalf("final config = %+v key=%q", st.config, st.apiKey)
	}
	wantUpdates := []wire.ConfigUpdateRequest{
		{BaseURL: "https://llm.example.test/v1", Model: "model-x", APIKey: "sk-first-secret"},
		{BaseURL: "https://llm.example.test/v1", Model: "model-y"},
		{BaseURL: "https://llm2.example.test/v1", Model: "model-y"},
		{BaseURL: "https://llm2.example.test/v1", Model: "model-y", APIKey: "sk-second-secret"},
	}
	updates := st.updates()
	if len(updates) != len(wantUpdates) {
		t.Fatalf("config updates = %+v, want %+v", updates, wantUpdates)
	}
	for i, want := range wantUpdates {
		if updates[i] != want {
			t.Errorf("update %d = %+v, want %+v", i, updates[i], want)
		}
	}
	reqs := st.requestLog()
	assertProtectedRequests(t, reqs, "tok")
	var putBodies []string
	for _, r := range reqs {
		if r.Path == "/api/v1/config" && r.Method == http.MethodPut {
			putBodies = append(putBodies, r.Body)
		}
	}
	if len(putBodies) != 4 {
		t.Fatalf("PUT config bodies = %d, want 4", len(putBodies))
	}
	if !strings.Contains(putBodies[0], `"api_key":"sk-first-secret"`) {
		t.Errorf("first PUT body missing new key: %s", putBodies[0])
	}
	if strings.Contains(putBodies[1], `"api_key"`) {
		t.Errorf("single-field PUT body must omit api_key to preserve it: %s", putBodies[1])
	}
	if !strings.Contains(putBodies[3], `"api_key":"sk-second-secret"`) {
		t.Errorf("last PUT body missing rotated key: %s", putBodies[3])
	}
}

func TestRunConfigUpdateErrorRedactsAPIKey(t *testing.T) {
	srv, st := newFakeHost(t)
	st.updateError = "provider rejected {{key}}"
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/config set https://llm.example.test/v1 model-x sk-very-secret\n/status\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	combined := out.String() + errOut.String()
	if strings.Contains(combined, "sk-very-secret") {
		t.Fatal("API key leaked through an update error")
	}
	if !strings.Contains(errOut.String(), "error:") || !strings.Contains(errOut.String(), "[redacted]") {
		t.Errorf("stderr = %q, want a redacted error", errOut.String())
	}
	if !strings.Contains(out.String(), "status: ok") {
		t.Errorf("CLI did not continue after config error:\n%s", out.String())
	}
}

func TestRunConfigValidationErrorsDoNotExit(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := strings.Join([]string{
		"/config set",
		"/config set onlyurl",
		"/config set model",
		"/config set base_url",
		"/config set api_key",
		"/config set model m1",
		"/config set base_url https://llm.example.test/v1",
		"/config set api_key sk-orphan-secret",
		"/status",
		"/quit",
	}, "\n") + "\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	se := errOut.String()
	for _, want := range []string{
		"missing fields",
		"missing MODEL",
		"missing value for model",
		"missing value for base_url",
		"missing value for api_key",
		"missing base_url",
		"missing model",
	} {
		if !strings.Contains(se, want) {
			t.Errorf("stderr missing %q:\n%s", want, se)
		}
	}
	if len(st.updates()) != 0 {
		t.Errorf("invalid /config commands reached the Host: %+v", st.updates())
	}
	if !strings.Contains(out.String(), "status: ok") {
		t.Errorf("CLI did not continue after config validation errors:\n%s", out.String())
	}
	if strings.Contains(out.String()+se, "sk-orphan-secret") {
		t.Fatal("API key leaked through a validation error")
	}
}

func TestRunSessionsNewUseHistoryAndMultiTurn(t *testing.T) {
	srv, st := newFakeHost(t)
	st.sessions = append(st.sessions, store.Session{ID: "ses_known", Title: "Known", CreatedAt: "a", UpdatedAt: "b"})
	st.messages["ses_known"] = []llm.Message{{Role: llm.RoleUser, Content: "old"}}
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/new   My   chat  \nsecond message\nthird message\n/use ses_known\n/history\n/sessions\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"created session ses_0001 (My chat)",
		"echo: second message",
		"echo: third message",
		"current session: ses_known (Known), 1 message(s)",
		"[user] old",
		"* ses_known",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	msgs := st.messagesFor("ses_0001")
	if len(msgs) != 4 {
		t.Fatalf("ses_0001 messages = %d, want 4: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != llm.RoleUser || msgs[0].Content != "second message" || msgs[3].Role != llm.RoleAssistant || msgs[3].Content != "echo: third message" {
		t.Errorf("multi-turn messages = %+v", msgs)
	}
	assertProtectedRequests(t, st.requestLog(), "tok")
}

func TestRunUseNonexistentKeepsCurrent(t *testing.T) {
	srv, st := newFakeHost(t)
	st.sessions = append(st.sessions, store.Session{ID: "ses_known", Title: "Known", CreatedAt: "a", UpdatedAt: "b"})
	st.messages["ses_known"] = []llm.Message{{Role: llm.RoleUser, Content: "still here"}}
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/use ses_known\n/use missing-id\n/use\n/sessions\n/history\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	se := errOut.String()
	for _, want := range []string{"session not found", "usage: /use SESSION-ID"} {
		if !strings.Contains(se, want) {
			t.Errorf("stderr missing %q:\n%s", want, se)
		}
	}
	got := out.String()
	if !strings.Contains(got, "* ses_known") {
		t.Errorf("current session marker lost:\n%s", got)
	}
	if strings.Contains(got, "* missing-id") {
		t.Errorf("missing session became current:\n%s", got)
	}
	if !strings.Contains(got, "[user] still here") {
		t.Errorf("history did not stay on the previous session:\n%s", got)
	}
}

func TestRunPlainTextCreatesSessionAndKeepsConversation(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "   hello    world   \nsecond line\n/sessions\n/history\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	sessions := st.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v, want 1", sessions)
	}
	if sessions[0].Title != "hello world" {
		t.Errorf("auto title = %q, want %q", sessions[0].Title, "hello world")
	}
	msgs := st.messagesFor(sessions[0].ID)
	if len(msgs) != 4 {
		t.Fatalf("messages = %d, want 4: %+v", len(msgs), msgs)
	}
	if msgs[0].Content != "hello    world" || msgs[3].Content != "echo: second line" {
		t.Errorf("messages = %+v", msgs)
	}
	got := out.String()
	for _, want := range []string{"(new session ses_0001)", "echo: hello    world", "echo: second line", "(new session", "* ses_0001"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	reqs := st.requestLog()
	if n := countRequests(reqs, http.MethodPost, "/api/v1/sessions"); n != 1 {
		t.Errorf("auto-created sessions requests = %d, want 1", n)
	}
	var createBody string
	var sendBodies []string
	for _, req := range reqs {
		if req.Method == http.MethodPost && req.Path == "/api/v1/sessions" {
			createBody = req.Body
		}
		if req.Method == http.MethodPost && req.Path == "/api/v1/sessions/ses_0001/messages" {
			sendBodies = append(sendBodies, req.Body)
		}
	}
	if !strings.Contains(createBody, `"title":"hello world"`) {
		t.Errorf("create session body = %q, want collapsed title", createBody)
	}
	if len(sendBodies) != 2 {
		t.Fatalf("send message bodies = %d, want 2", len(sendBodies))
	}
	if !strings.Contains(sendBodies[0], `"text":"hello    world"`) || !strings.Contains(sendBodies[1], `"text":"second line"`) {
		t.Errorf("send message bodies = %q", sendBodies)
	}
	assertProtectedRequests(t, reqs, "tok")
}

func TestRunNewWithEmptyTitleAndEmptyHistory(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/new\n/history\n/sessions\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	got := out.String()
	for _, want := range []string{"created session ses_0001 (New chat)", "(no messages)", "* ses_0001"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	sessions := st.sessionList()
	if len(sessions) != 1 || sessions[0].Title != "New chat" {
		t.Errorf("sessions = %+v, want one with default title", sessions)
	}
}

func TestRunHistoryRendersToolCallsAndResults(t *testing.T) {
	srv, st := newFakeHost(t)
	st.sessions = append(st.sessions, store.Session{ID: "ses_hist", Title: "History"})
	st.messages["ses_hist"] = []llm.Message{
		{Role: llm.RoleUser, Content: "make a note"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "edit_file", Arguments: `{"path":"notes.txt","old_text":"a","new_text":"b"}`}}},
		{Role: llm.RoleTool, ToolCallID: "call_1", Content: "edited notes.txt (1 replacement)"},
		{Role: llm.RoleAssistant, Content: "Done."},
	}
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/use ses_hist\n/history\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"[user] make a note",
		"[assistant tool call] edit_file {\"path\":\"notes.txt\",\"old_text\":\"a\",\"new_text\":\"b\"}",
		"[tool edit_file call_1] edited notes.txt (1 replacement)",
		"[assistant] Done.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("history output missing %q:\n%s", want, got)
		}
	}
}

func TestTitleFromText(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", "New chat"},
		{"  \t\n", "New chat"},
		{"hello   world\tagain", "hello world again"},
		{strings.Repeat("b", 48), strings.Repeat("b", 48)},
	}
	for _, tc := range cases {
		if got := titleFromText(tc.in); got != tc.want {
			t.Errorf("titleFromText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	long := titleFromText(strings.Repeat("a", 60))
	if runes := []rune(long); len(runes) != 48 || runes[47] != '…' {
		t.Errorf("long title = %q (%d runes), want 48 runes ending in an ellipsis", long, len([]rune(long)))
	}
	cjk := titleFromText(strings.Repeat("中", 50))
	if runes := []rune(cjk); len(runes) != 48 || runes[47] != '…' {
		t.Errorf("long CJK title = %q (%d runes)", cjk, len([]rune(cjk)))
	}
}

func TestRunRendersTurnToolInteractionsOnly(t *testing.T) {
	srv, st := newFakeHost(t)
	st.sessions = append(st.sessions, store.Session{ID: "ses_tools", Title: "Tools"})
	st.messages["ses_tools"] = []llm.Message{
		{Role: llm.RoleUser, Content: "old prompt"},
		{Role: llm.RoleAssistant, Content: "OLD ASSISTANT ANSWER", ToolCalls: []llm.ToolCall{{ID: "old_call", Name: "old_tool", Arguments: `{"old":true}`}}},
		{Role: llm.RoleTool, ToolCallID: "old_call", Content: "OLD TOOL RESULT"},
	}
	huge := strings.Repeat("x", 100000) + "\nsecond line\nthird line"
	st.reply = func(id, text string) []llm.Message {
		return []llm.Message{
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call_edit_1", Name: "edit_file", Arguments: `{"path":"greeting.txt","old_text":"hello world","new_text":"hello mote"}`}}},
			{Role: llm.RoleTool, ToolCallID: "call_edit_1", Content: huge},
			{Role: llm.RoleAssistant, Content: "I edited greeting.txt."},
		}
	}
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/use ses_tools\nplease edit greeting.txt\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	got := out.String()
	for _, want := range []string{
		"→ edit_file ",
		`"path":"greeting.txt"`,
		"← edit_file",
		"… (+",
		"more lines)",
		"I edited greeting.txt.",
		"[1 tool call(s), 3 step(s), 42 tokens]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"OLD ASSISTANT ANSWER", "old_tool", "OLD TOOL RESULT", "old prompt"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("output unexpectedly reprinted old turn content %q:\n%s", unwanted, got)
		}
	}
	if strings.Contains(got, strings.Repeat("x", 500)) {
		t.Fatal("large tool result was not truncated")
	}
	if out.Len() > 4096 {
		t.Fatalf("tool turn output too long: %d bytes", out.Len())
	}
}

func TestRunCommandErrorsDoNotExit(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/history\n/use does-not-exist\n/bogus\n/status\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"no current session", "session not found", "unknown command /bogus", "(try /help)"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr missing %q: %s", want, errOut.String())
		}
	}
	if !strings.Contains(out.String(), "status: ok") {
		t.Errorf("CLI did not continue after command errors: %s", out.String())
	}
	if strings.Contains(out.String(), "error:") {
		t.Errorf("command errors must go to stderr only: %s", out.String())
	}
}

func TestRunEOFExitsSuccessfully(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &out}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"connected to host", "model not configured"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
}

func TestRunExitAliasStopsWithoutFurtherCommands(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader("/exit\n/status\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "status: ok") {
		t.Errorf("commands after /exit were executed:\n%s", out.String())
	}
}

func TestRunContextCancelExitsNormally(t *testing.T) {
	srv, st := newFakeHost(t)
	st.configRead = make(chan struct{}, 1)
	defer srv.Close()
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out, errOut bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{HostURL: srv.URL, Token: "tok", In: pr, Out: &out, Err: &errOut})
	}()
	select {
	case <-st.configRead:
	case <-time.After(3 * time.Second):
		t.Fatal("CLI never reached the config startup step")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after cancel = %v; stderr=%s", err, errOut.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}

func TestRunMissingEnvironment(t *testing.T) {
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	if err := Run(context.Background(), Options{In: strings.NewReader("")}); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("error = %v", err)
	}
}

func TestRunSurfacesAuthFailure(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "wrong", In: strings.NewReader(""), Out: &out, Err: &errOut})
	if failure.CodeOf(err) != failure.Unauthorized {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
	var status *recordedRequest
	for _, r := range st.requestLog() {
		if r.Path == "/api/v1/status" {
			r := r
			status = &r
		}
	}
	if status == nil {
		t.Fatal("status request was not sent")
	}
	if status.Authorization != "Bearer wrong" {
		t.Errorf("status Authorization = %q", status.Authorization)
	}
	if status.Protocol != version.Current.String() {
		t.Errorf("status protocol header = %q", status.Protocol)
	}
	if n := countRequests(st.requestLog(), http.MethodGet, "/api/v1/config"); n != 0 {
		t.Errorf("config was requested despite failed status: %d", n)
	}
}

func TestRunRejectsIncompatibleHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "future", Protocol: version.Protocol{Major: 99, Minor: 0, Patch: 0}})
	}))
	defer srv.Close()
	var out bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &out})
	if failure.CodeOf(err) != failure.ProtocolIncompatible {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}
