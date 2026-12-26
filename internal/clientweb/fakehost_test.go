package clientweb

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	hostSecret  = "host-secret-token"
	browserKey  = "browser-key-0123456789"
	fakeHostVer = "0.1.0-test"
	fakeHostPID = 4242
	fakeAPIKey  = "sk-host-stored-secret-7f3a"
	newAPIKey   = "sk-updated-agent-secret-b91c"
	fakeNewPass = "correct horse battery staple"
)

// hostEvent is one request observed by the fake Host.
type hostEvent struct {
	Method string
	Path   string
	Auth   string
	Proto  string
	Body   string
}

// fakeHost is an in-memory Host HTTP API used only by tests. It never dials
// the network and records every authenticated request it receives.
type fakeHost struct {
	t   *testing.T
	srv *httptest.Server

	mu              sync.Mutex
	events          []hostEvent
	sessions        []store.Session
	entries         map[string][]sessionlog.Entry
	baseURL         string
	model           string
	apiKey          string
	protocol        string
	reasoningEffort string
	systemPrompt    string
	cliLanguage     string
	models          []string
	contexts        map[string]fakeModelContext
	password        string
	locked          bool
	activeTurns     map[string]bool
	nextID          int
	errors          map[string]*failure.Error
	approvals       map[string]*wire.ApprovalRequest
	// webuiURL is the in-memory WebUI registration served by /api/v1/webui.
	webuiURL string

	// Multi-provider state. baseURL/model/apiKey/protocol/reasoningEffort above
	// mirror the active provider so the legacy config assertions keep working.
	providers        []fakeProvider
	activeProviderID string
	nextProviderID   int
}

// fakeProvider is one stored provider profile on the in-memory fake Host. The
// APIKey never leaves the fake Host; responses only carry api_key_set.
type fakeProvider struct {
	ID              string
	Name            string
	Protocol        string
	BaseURL         string
	Model           string
	APIKey          string
	ReasoningEffort string
}

type fakeModelContext struct {
	ContextLimitTokens int
	CompactAfterTokens int
	KeepRecentMessages int
	SendReasoning      bool
	Streaming          bool
}

func defaultFakeModelContext() fakeModelContext {
	return fakeModelContext{ContextLimitTokens: 128000, CompactAfterTokens: 96000, KeepRecentMessages: 100, Streaming: true}
}

func (f *fakeHost) effectiveContextLocked(model string) fakeModelContext {
	if c, ok := f.contexts[model]; ok {
		return c
	}
	return defaultFakeModelContext()
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	f := &fakeHost{
		t:           t,
		entries:     map[string][]sessionlog.Entry{},
		baseURL:     "https://llm.example.test/v1",
		model:       "test-model",
		apiKey:      fakeAPIKey,
		protocol:    "openai",
		cliLanguage: "en",
		models:      []string{"fake-model-a", "fake-model-b"},
		contexts:    map[string]fakeModelContext{},
		activeTurns: map[string]bool{},
		approvals:   map[string]*wire.ApprovalRequest{},
		nextID:      1,
		errors:      map[string]*failure.Error{},
	}
	// The legacy single configuration is migrated to the reserved `default`
	// provider, matching the Host migration contract.
	f.providers = []fakeProvider{{
		ID: "default", Name: "Default", Protocol: f.protocol, BaseURL: f.baseURL,
		Model: f.model, APIKey: f.apiKey, ReasoningEffort: f.reasoningEffort,
	}}
	f.activeProviderID = "default"
	f.nextProviderID = 1
	f.srv = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.srv.Close)
	return f
}

// testLogEntry builds one append-only session log entry for fake Host fixtures.
func testLogEntry(seq int64, typ sessionlog.Type, data any) sessionlog.Entry {
	raw, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return sessionlog.Entry{Seq: seq, Type: typ, Time: "2026-01-02T03:04:05Z", Data: raw}
}

// seedSession adds a session at the top of the most-recently-updated list.
// entries is the complete append-only session log the Host returns for it.
func (f *fakeHost) seedSession(id, title string, entries ...sessionlog.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions = append([]store.Session{{
		ID: id, Title: title,
		CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-03T04:05:06Z",
	}}, f.sessions...)
	f.entries[id] = append([]sessionlog.Entry{}, entries...)
}

// failRoute makes the next matching Host route answer with an error envelope.
// setApproval sets or clears the fake Host pending approval for a session.
func (f *fakeHost) setApproval(sessionID string, p *wire.ApprovalRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p == nil {
		delete(f.approvals, sessionID)
		return
	}
	cp := *p
	f.approvals[sessionID] = &cp
}

func (f *fakeHost) failRoute(method, path string, err *failure.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors[method+" "+path] = err
}

func (f *fakeHost) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *fakeHost) eventsSnapshot() []hostEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hostEvent{}, f.events...)
}

func (f *fakeHost) lastEvent() hostEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) == 0 {
		f.t.Fatal("fake host received no requests")
	}
	return f.events[len(f.events)-1]
}

func (f *fakeHost) configSnapshot() (baseURL, model, apiKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.baseURL, f.model, f.apiKey
}

// configRuntimeSnapshot returns the settings added in phase 8.
func (f *fakeHost) configRuntimeSnapshot() (protocol, reasoningEffort, systemPrompt string, passwordSet bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.protocol, f.reasoningEffort, f.systemPrompt, f.password != ""
}

// activeProviderLocked returns a pointer to the active provider, or nil.
func (f *fakeHost) activeProviderLocked() *fakeProvider {
	for i := range f.providers {
		if f.providers[i].ID == f.activeProviderID {
			return &f.providers[i]
		}
	}
	return nil
}

// publicProvidersLocked builds the redacted wire view (never includes APIKey).
func (f *fakeHost) publicProvidersLocked() []wire.LLMProvider {
	out := make([]wire.LLMProvider, 0, len(f.providers))
	for _, p := range f.providers {
		out = append(out, wire.LLMProvider{
			ID: p.ID, Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseURL, Model: p.Model,
			APIKeySet: p.APIKey != "", ReasoningEffort: p.ReasoningEffort, Active: p.ID == f.activeProviderID,
		})
	}
	return out
}

func (f *fakeHost) publicProvider(p fakeProvider) wire.LLMProvider {
	return wire.LLMProvider{
		ID: p.ID, Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseURL, Model: p.Model,
		APIKeySet: p.APIKey != "", ReasoningEffort: p.ReasoningEffort, Active: p.ID == f.activeProviderID,
	}
}

// mirrorActiveProviderLocked copies the active profile into the legacy fields
// read by the config handlers and existing tests.
func (f *fakeHost) mirrorActiveProviderLocked() {
	if p := f.activeProviderLocked(); p != nil {
		f.baseURL, f.model, f.apiKey, f.protocol, f.reasoningEffort = p.BaseURL, p.Model, p.APIKey, p.Protocol, p.ReasoningEffort
		return
	}
	f.baseURL, f.model, f.apiKey, f.protocol, f.reasoningEffort = "", "", "", "openai", ""
}

func (f *fakeHost) providerIndexLocked(id string) int {
	for i := range f.providers {
		if f.providers[i].ID == id {
			return i
		}
	}
	return -1
}

func (f *fakeHost) providerNameTakenLocked(name, exceptID string) bool {
	for _, p := range f.providers {
		if p.ID != exceptID && strings.EqualFold(p.Name, name) {
			return true
		}
	}
	return false
}

// addFakeProvider seeds a provider directly, bypassing HTTP, for tests that
// need several profiles. An empty ID gets the next generated value.
func (f *fakeHost) addFakeProvider(p fakeProvider, activate bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p.ID == "" {
		p.ID = fmt.Sprintf("p_%d", f.nextProviderID)
		f.nextProviderID++
	}
	if p.Protocol == "" {
		p.Protocol = "openai"
	}
	f.providers = append(f.providers, p)
	if activate || f.activeProviderID == "" {
		f.activeProviderID = p.ID
		f.mirrorActiveProviderLocked()
	}
}

// deleteFakeProvider removes a provider by id (test helper, no HTTP).
func (f *fakeHost) deleteFakeProvider(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := f.providerIndexLocked(id)
	if idx < 0 {
		return
	}
	f.providers = append(f.providers[:idx], f.providers[idx+1:]...)
	if f.activeProviderID == id {
		if len(f.providers) > 0 {
			f.activeProviderID = f.providers[0].ID
		} else {
			f.activeProviderID = ""
		}
	}
	f.mirrorActiveProviderLocked()
}

func (f *fakeHost) setActiveTurn(id string, active bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activeTurns[id] = active
}

func (f *fakeHost) setPassword(password string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.password = password
}

func (f *fakeHost) setLocked(locked bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = locked
}

func (f *fakeHost) findSessionLocked(id string) (store.Session, bool) {
	for _, s := range f.sessions {
		if s.ID == id {
			return s, true
		}
	}
	return store.Session{}, false
}

func (f *fakeHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	path := r.URL.Path
	if path == "/version" {
		writeTestJSON(w, http.StatusOK, wire.VersionResponse{Version: fakeHostVer, Protocol: version.Current})
		return
	}
	ev := hostEvent{
		Method: r.Method, Path: path,
		Auth:  r.Header.Get("Authorization"),
		Proto: r.Header.Get(wire.ProtocolHeader),
		Body:  string(bodyBytes),
	}
	f.mu.Lock()
	f.events = append(f.events, ev)
	injected := f.errors[r.Method+" "+path]
	f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+hostSecret || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
		writeTestError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "missing or invalid bearer token"))
		return
	}
	if injected != nil {
		writeTestError(w, http.StatusInternalServerError, injected)
		return
	}
	f.mu.Lock()
	locked := f.locked
	f.mu.Unlock()
	if locked && path != "/api/v1/webui" && !(r.Method == http.MethodGet && path == "/api/v1/status") && !(r.Method == http.MethodPost && path == "/api/v1/unlock") {
		writeTestError(w, http.StatusLocked, failure.New(failure.Locked, "host is locked"))
		return
	}

	switch {
	case path == "/api/v1/webui":
		f.serveWebUI(w, r, bodyBytes)
	case r.Method == http.MethodGet && path == "/api/v1/status":
		f.mu.Lock()
		locked = f.locked
		schema := 2
		if locked {
			schema = 0
		}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.StatusResponse{
			Status: "ok", PID: fakeHostPID, StartedAt: "2026-01-02T03:04:05Z",
			Version: fakeHostVer, Protocol: version.Current, SchemaVersion: schema, Locked: locked,
			Workspace: "/workspace/fake", SandboxMode: "workspace",
		})
	case r.Method == http.MethodGet && path == "/api/v1/config":
		f.mu.Lock()
		ctx := f.effectiveContextLocked(f.model)
		cfg := wire.ConfigResponse{
			BaseURL: f.baseURL, Model: f.model, APIKeySet: f.apiKey != "",
			Protocol: f.protocol, ReasoningEffort: f.reasoningEffort, SystemPrompt: f.systemPrompt,
			ContextLimitTokens: ctx.ContextLimitTokens, CompactAfterTokens: ctx.CompactAfterTokens,
			KeepRecentMessages: ctx.KeepRecentMessages, SendReasoning: ctx.SendReasoning, Streaming: ctx.Streaming,
			PasswordSet: f.password != "", CLILanguage: f.cliLanguage,
			Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID,
		}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, cfg)
	case r.Method == http.MethodPut && path == "/api/v1/config":
		var in wire.ConfigUpdateRequest
		if err := json.Unmarshal(bodyBytes, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		in.BaseURL = strings.TrimSpace(in.BaseURL)
		in.Model = strings.TrimSpace(in.Model)
		in.APIKey = strings.TrimSpace(in.APIKey)
		if in.BaseURL == "" || in.Model == "" {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url and model are required"))
			return
		}
		if in.Protocol != "" && in.Protocol != "openai" && in.Protocol != "anthropic" && in.Protocol != "gemini" {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "unsupported protocol"))
			return
		}
		if in.ReasoningEffort != nil {
			switch *in.ReasoningEffort {
			case "", "low", "medium", "high":
			default:
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid reasoning_effort"))
				return
			}
		}
		if in.ContextLimitTokens != nil && (*in.ContextLimitTokens < 1 || *in.ContextLimitTokens > 4000000) {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid context_limit_tokens"))
			return
		}
		if in.CompactAfterTokens != nil && *in.CompactAfterTokens < 0 {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid compact_after_tokens"))
			return
		}
		if in.KeepRecentMessages != nil && (*in.KeepRecentMessages < 0 || *in.KeepRecentMessages > 1000) {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid keep_recent_messages"))
			return
		}
		if in.CLILanguage != nil {
			canonical, ok := testNormalizeCLILanguage(*in.CLILanguage)
			if !ok {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "cli_language must be one of the 12 supported locale codes"))
				return
			}
			in.CLILanguage = &canonical
		}
		f.mu.Lock()
		var newName string
		if in.ProviderName != nil {
			newName = strings.TrimSpace(*in.ProviderName)
			if newName == "" || len([]rune(newName)) > 80 {
				f.mu.Unlock()
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "provider name must be 1-80 characters"))
				return
			}
			if f.providerNameTakenLocked(newName, f.activeProviderID) {
				f.mu.Unlock()
				writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "a provider named %q already exists", newName))
				return
			}
		}
		active := f.activeProviderLocked()
		if active == nil {
			name := newName
			if name == "" {
				name = "Default"
			}
			proto := in.Protocol
			if proto == "" {
				proto = "openai"
			}
			p := fakeProvider{ID: "default", Name: name, Protocol: proto, BaseURL: in.BaseURL, Model: in.Model, APIKey: in.APIKey}
			if in.ReasoningEffort != nil {
				p.ReasoningEffort = *in.ReasoningEffort
			}
			f.providers = append(f.providers, p)
			f.activeProviderID = "default"
		} else {
			active.BaseURL = in.BaseURL
			active.Model = in.Model
			if in.APIKey != "" {
				active.APIKey = in.APIKey
			}
			if in.Protocol != "" {
				active.Protocol = in.Protocol
			}
			if in.ReasoningEffort != nil {
				active.ReasoningEffort = *in.ReasoningEffort
			}
			if newName != "" {
				active.Name = newName
			}
		}
		f.mirrorActiveProviderLocked()
		if in.SystemPrompt != nil {
			f.systemPrompt = *in.SystemPrompt
		}
		if in.CLILanguage != nil {
			f.cliLanguage = *in.CLILanguage
		}
		ctx := f.effectiveContextLocked(in.Model)
		if in.ContextLimitTokens != nil {
			ctx.ContextLimitTokens = *in.ContextLimitTokens
		}
		if in.CompactAfterTokens != nil {
			if *in.CompactAfterTokens == 0 {
				ctx.CompactAfterTokens = ctx.ContextLimitTokens * 3 / 4
			} else {
				ctx.CompactAfterTokens = *in.CompactAfterTokens
			}
		} else if ctx.CompactAfterTokens > ctx.ContextLimitTokens {
			ctx.CompactAfterTokens = ctx.ContextLimitTokens * 3 / 4
		}
		if in.KeepRecentMessages != nil {
			ctx.KeepRecentMessages = *in.KeepRecentMessages
		}
		if in.SendReasoning != nil {
			ctx.SendReasoning = *in.SendReasoning
		}
		if in.Streaming != nil {
			ctx.Streaming = *in.Streaming
		}
		if ctx.CompactAfterTokens > ctx.ContextLimitTokens {
			f.mu.Unlock()
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "compact_after_tokens exceeds context_limit_tokens"))
			return
		}
		f.contexts[in.Model] = ctx
		cfg := wire.ConfigResponse{
			BaseURL: f.baseURL, Model: f.model, APIKeySet: f.apiKey != "",
			Protocol: f.protocol, ReasoningEffort: f.reasoningEffort, SystemPrompt: f.systemPrompt,
			ContextLimitTokens: ctx.ContextLimitTokens, CompactAfterTokens: ctx.CompactAfterTokens,
			KeepRecentMessages: ctx.KeepRecentMessages, SendReasoning: ctx.SendReasoning, Streaming: ctx.Streaming,
			PasswordSet: f.password != "", CLILanguage: f.cliLanguage,
			Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID,
		}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, cfg)
	case strings.HasPrefix(path, "/api/v1/providers"):
		f.serveProviders(w, r, bodyBytes)
	case r.Method == http.MethodPost && path == "/api/v1/config/models":
		var in wire.ModelListRequest
		if err := json.Unmarshal(bodyBytes, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		if strings.TrimSpace(in.BaseURL) == "" {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url is required for model discovery"))
			return
		}
		f.mu.Lock()
		models := append([]string{}, f.models...)
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.ModelListResponse{Models: models})
	case r.Method == http.MethodPut && path == "/api/v1/security/password":
		var in wire.PasswordUpdateRequest
		if err := json.Unmarshal(bodyBytes, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		f.mu.Lock()
		if f.password != "" && in.CurrentPassword != f.password {
			f.mu.Unlock()
			writeTestError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "current password is incorrect"))
			return
		}
		f.password = in.NewPassword
		set := f.password != ""
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.PasswordResponse{PasswordSet: set})
	case r.Method == http.MethodPost && path == "/api/v1/lock":
		f.mu.Lock()
		if f.password == "" {
			f.mu.Unlock()
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "a password must be set before locking"))
			return
		}
		f.locked = true
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, wire.LockResponse{Locked: true})
	case r.Method == http.MethodPost && path == "/api/v1/unlock":
		var in wire.UnlockRequest
		if err := json.Unmarshal(bodyBytes, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		f.mu.Lock()
		ok := f.password != "" && in.Password == f.password
		if ok {
			f.locked = false
		}
		f.mu.Unlock()
		if !ok {
			writeTestError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "incorrect password"))
			return
		}
		writeTestJSON(w, http.StatusOK, wire.UnlockResponse{Locked: false})
	case r.Method == http.MethodGet && path == "/api/v1/sessions":
		f.mu.Lock()
		list := append([]store.Session{}, f.sessions...)
		f.mu.Unlock()
		if list == nil {
			list = []store.Session{}
		}
		writeTestJSON(w, http.StatusOK, wire.SessionListResponse{Sessions: list})
	case r.Method == http.MethodPost && path == "/api/v1/sessions":
		var in wire.CreateSessionRequest
		if len(bodyBytes) > 0 {
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = "New chat"
		}
		f.mu.Lock()
		id := fmt.Sprintf("sess-%d", f.nextID)
		f.nextID++
		now := "2026-01-05T06:07:08Z"
		sess := store.Session{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}
		f.sessions = append([]store.Session{sess}, f.sessions...)
		if f.entries[id] == nil {
			f.entries[id] = []sessionlog.Entry{}
		}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusCreated, wire.SessionResponse{Session: sess})
	default:
		if id, ok := testSessionActionPath(path, "steer"); ok {
			if r.Method != http.MethodPost {
				writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
				return
			}
			var in wire.SteerRequest
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
				return
			}
			f.mu.Lock()
			_, found := f.findSessionLocked(id)
			active := f.activeTurns[id]
			f.mu.Unlock()
			if !found {
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			if !active {
				writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "no active turn"))
				return
			}
			writeTestJSON(w, http.StatusAccepted, wire.SteerResponse{Accepted: true})
			return
		}
		if id, ok := testSessionActionPath(path, "approval"); ok {
			f.mu.Lock()
			_, found := f.findSessionLocked(id)
			pending := f.approvals[id]
			f.mu.Unlock()
			if !found {
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			switch r.Method {
			case http.MethodGet:
				var out wire.ApprovalResponse
				if pending != nil {
					cp := *pending
					out.Pending = &cp
				}
				writeTestJSON(w, http.StatusOK, out)
			case http.MethodPost:
				var in wire.ApprovalDecisionRequest
				if err := json.Unmarshal(bodyBytes, &in); err != nil {
					writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
					return
				}
				if strings.TrimSpace(in.ID) == "" || in.Approve == nil {
					writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "id and approve (boolean) are required"))
					return
				}
				f.mu.Lock()
				pending = f.approvals[id]
				if pending == nil {
					f.mu.Unlock()
					writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "no pending approval for this session"))
					return
				}
				if pending.ID != in.ID {
					f.mu.Unlock()
					writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "approval id is stale or does not match the pending request"))
					return
				}
				delete(f.approvals, id)
				f.mu.Unlock()
				writeTestJSON(w, http.StatusOK, wire.ApprovalDecisionResponse{OK: true, ID: in.ID, Approve: *in.Approve})
			default:
				writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
			}
			return
		}
		if id, ok := testSessionActionPath(path, "export"); ok {
			if r.Method != http.MethodGet {
				writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
				return
			}
			f.mu.Lock()
			sess, found := f.findSessionLocked(id)
			entries := append([]sessionlog.Entry{}, f.entries[id]...)
			f.mu.Unlock()
			if !found {
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			if entries == nil {
				entries = []sessionlog.Entry{}
			}
			writeTestJSON(w, http.StatusOK, wire.SessionExport{
				Format: "mote-session-log", Version: 1, ExportedAt: "2026-01-06T07:08:09Z",
				Session: sess, Entries: entries,
			})
			return
		}
		if sid, ok := testSessionMessagesStreamID(path); ok {
			if r.Method != http.MethodPost {
				writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
				return
			}
			var in wire.SendMessageRequest
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
				return
			}
			f.mu.Lock()
			sess, found := f.findSessionLocked(sid)
			if !found {
				f.mu.Unlock()
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", sid))
				return
			}
			reply := "回声：" + text
			next := int64(len(f.entries[sid]) + 1)
			f.entries[sid] = append(f.entries[sid],
				testLogEntry(next, sessionlog.TypeUser, sessionlog.UserMessageData{Text: text}),
				testLogEntry(next+1, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: reply}),
			)
			sess.UpdatedAt = "2026-01-05T06:07:10Z"
			for i := range f.sessions {
				if f.sessions[i].ID == sid {
					f.sessions[i] = sess
				}
			}
			entries := append([]sessionlog.Entry{}, f.entries[sid]...)
			msgs, err := sessionlog.ModelMessages(entries)
			if err != nil {
				f.mu.Unlock()
				writeTestError(w, http.StatusInternalServerError, failure.New(failure.Internal, "project messages: %v", err))
				return
			}
			resp := wire.SendMessageResponse{Content: reply, Steps: 1, Messages: msgs, Entries: entries}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			send := func(ev wire.StreamEvent) {
				data, _ := json.Marshal(ev)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
				if fl != nil {
					fl.Flush()
				}
			}
			_, _ = io.WriteString(w, ": stream-open\n\n")
			send(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
			send(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: reply})
			send(wire.StreamEvent{Type: wire.StreamEventStepCompleted, Step: 1})
			send(wire.StreamEvent{Type: wire.StreamEventDone, Response: &resp})
			return
		}
		id, ok := testSessionMessagesID(path)
		if !ok {
			writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", path))
			return
		}
		switch r.Method {
		case http.MethodGet:
			f.mu.Lock()
			sess, found := f.findSessionLocked(id)
			entries := append([]sessionlog.Entry(nil), f.entries[id]...)
			f.mu.Unlock()
			if !found {
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			msgs, err := sessionlog.ModelMessages(entries)
			if err != nil {
				writeTestError(w, http.StatusInternalServerError, failure.New(failure.Internal, "project messages: %v", err))
				return
			}
			writeTestJSON(w, http.StatusOK, wire.MessageListResponse{Session: sess, Messages: msgs, Entries: entries})
		case http.MethodPost:
			var in wire.SendMessageRequest
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
				return
			}
			f.mu.Lock()
			sess, found := f.findSessionLocked(id)
			if !found {
				f.mu.Unlock()
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			reply := "回声：" + text
			next := int64(len(f.entries[id]) + 1)
			f.entries[id] = append(f.entries[id],
				testLogEntry(next, sessionlog.TypeUser, sessionlog.UserMessageData{Text: text}),
				testLogEntry(next+1, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: reply}),
			)
			sess.UpdatedAt = "2026-01-05T06:07:09Z"
			for i := range f.sessions {
				if f.sessions[i].ID == id {
					f.sessions[i] = sess
				}
			}
			entries := append([]sessionlog.Entry{}, f.entries[id]...)
			msgs, err := sessionlog.ModelMessages(entries)
			if err != nil {
				f.mu.Unlock()
				writeTestError(w, http.StatusInternalServerError, failure.New(failure.Internal, "project messages: %v", err))
				return
			}
			resp := wire.SendMessageResponse{Content: reply, Steps: 1, Messages: msgs, Entries: entries}
			f.mu.Unlock()
			writeTestJSON(w, http.StatusOK, resp)
		default:
			writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
		}
	}
}

// testSessionMessagesID mirrors the Host route shape without touching the
// production helper, so tests exercise the WebUI proxy independently.
func testSessionMessagesID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v1/sessions/")
	if !ok {
		return "", false
	}
	id, tail, ok := strings.Cut(rest, "/")
	return id, ok && id != "" && tail == "messages"
}

// testSessionActionPath mirrors one-phase-8 Host session subresource route.
func testSessionMessagesStreamID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v1/sessions/")
	if !ok {
		return "", false
	}
	id, tail, ok := strings.Cut(rest, "/")
	return id, ok && id != "" && tail == "messages/stream"
}

func testSessionActionPath(path, action string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v1/sessions/")
	if !ok {
		return "", false
	}
	id, tail, ok := strings.Cut(rest, "/")
	return id, ok && id != "" && tail == action
}

func normalizeFakeProviderRequest(in wire.ProviderRequest) wire.ProviderRequest {
	in.Name = strings.TrimSpace(in.Name)
	in.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol))
	if in.Protocol == "" {
		in.Protocol = "openai"
	}
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Model = strings.TrimSpace(in.Model)
	in.ReasoningEffort = strings.TrimSpace(in.ReasoningEffort)
	return in
}

func validateFakeProviderRequest(in wire.ProviderRequest) *failure.Error {
	if n := len([]rune(in.Name)); n < 1 || n > 80 {
		return failure.New(failure.BadRequest, "name must be 1-80 characters")
	}
	switch in.Protocol {
	case "openai", "anthropic", "gemini":
	default:
		return failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini")
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return failure.New(failure.BadRequest, "base_url must be a valid http(s) URL")
	}
	if in.Model == "" {
		return failure.New(failure.BadRequest, "model is required")
	}
	switch in.ReasoningEffort {
	case "", "low", "medium", "high":
	default:
		return failure.New(failure.BadRequest, "reasoning_effort must be empty, low, medium or high")
	}
	return nil
}

// serveProviders implements the Host /api/v1/providers* contract in memory.
// The in-memory fake never serializes a stored API key.
func (f *fakeHost) serveProviders(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.URL.Path == "/api/v1/providers" {
		switch r.Method {
		case http.MethodGet:
			f.mu.Lock()
			out := wire.ProviderListResponse{Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID}
			f.mu.Unlock()
			writeTestJSON(w, http.StatusOK, out)
		case http.MethodPost:
			var in wire.ProviderRequest
			if err := json.Unmarshal(body, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
			in = normalizeFakeProviderRequest(in)
			if ferr := validateFakeProviderRequest(in); ferr != nil {
				writeTestError(w, http.StatusBadRequest, ferr)
				return
			}
			f.mu.Lock()
			if f.providerNameTakenLocked(in.Name, "") {
				f.mu.Unlock()
				writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "a provider named %q already exists", in.Name))
				return
			}
			id := fmt.Sprintf("p_%d", f.nextProviderID)
			f.nextProviderID++
			p := fakeProvider{ID: id, Name: in.Name, Protocol: in.Protocol, BaseURL: in.BaseURL, Model: in.Model, APIKey: in.APIKey, ReasoningEffort: in.ReasoningEffort}
			f.providers = append(f.providers, p)
			if in.Activate || f.activeProviderID == "" {
				f.activeProviderID = id
				f.mirrorActiveProviderLocked()
			}
			resp := wire.ProviderResponse{Provider: f.publicProvider(p), Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID}
			resp.Provider.Active = resp.Provider.ID == f.activeProviderID
			f.mu.Unlock()
			writeTestJSON(w, http.StatusCreated, resp)
		default:
			writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
		}
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/providers/")
	idPart, action, hasAction := strings.Cut(rest, "/")
	id, err := url.PathUnescape(idPart)
	if err != nil || id == "" || (hasAction && action != "activate") {
		writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", r.URL.Path))
		return
	}
	if hasAction {
		if r.Method != http.MethodPost {
			writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
			return
		}
		f.mu.Lock()
		idx := f.providerIndexLocked(id)
		if idx < 0 {
			f.mu.Unlock()
			writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider not found: %s", id))
			return
		}
		f.activeProviderID = id
		f.mirrorActiveProviderLocked()
		p := f.providers[idx]
		resp := wire.ProviderResponse{Provider: f.publicProvider(p), Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, resp)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var in wire.ProviderRequest
		if err := json.Unmarshal(body, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		in = normalizeFakeProviderRequest(in)
		if ferr := validateFakeProviderRequest(in); ferr != nil {
			writeTestError(w, http.StatusBadRequest, ferr)
			return
		}
		f.mu.Lock()
		idx := f.providerIndexLocked(id)
		if idx < 0 {
			f.mu.Unlock()
			writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider not found: %s", id))
			return
		}
		if f.providerNameTakenLocked(in.Name, id) {
			f.mu.Unlock()
			writeTestError(w, http.StatusConflict, failure.New(failure.Conflict, "a provider named %q already exists", in.Name))
			return
		}
		p := &f.providers[idx]
		p.Name = in.Name
		p.Protocol = in.Protocol
		p.BaseURL = in.BaseURL
		p.Model = in.Model
		p.ReasoningEffort = in.ReasoningEffort
		if in.ClearAPIKey {
			p.APIKey = ""
		} else if in.APIKey != "" {
			p.APIKey = in.APIKey
		}
		f.mirrorActiveProviderLocked()
		stored := *p
		resp := wire.ProviderResponse{Provider: f.publicProvider(stored), Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, resp)
	case http.MethodDelete:
		f.mu.Lock()
		idx := f.providerIndexLocked(id)
		if idx < 0 {
			f.mu.Unlock()
			writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "provider not found: %s", id))
			return
		}
		wasActive := f.activeProviderID == id
		f.providers = append(f.providers[:idx], f.providers[idx+1:]...)
		if wasActive {
			if len(f.providers) > 0 {
				f.activeProviderID = f.providers[0].ID
			} else {
				f.activeProviderID = ""
			}
		}
		f.mirrorActiveProviderLocked()
		resp := wire.ProviderListResponse{Providers: f.publicProvidersLocked(), ActiveProviderID: f.activeProviderID}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, resp)
	default:
		writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
	}
}

func writeTestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeTestError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, err)
}

// webClient drives the WebUI handler with an exchanged loopback cookie.
type webClient struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

// newWebClient performs the real /?key= exchange and keeps the cookie.
func newWebClient(t *testing.T, h http.Handler) *webClient {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/?key="+browserKey, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("key exchange = %d, want 303", w.Code)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("key exchange did not set the browser session cookie")
	}
	return &webClient{t: t, h: h, cookie: cookie}
}

func (c *webClient) get(target string) *httptest.ResponseRecorder {
	return c.do(http.MethodGet, target, "", nil)
}

func (c *webClient) do(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	// Every browser-visible response is checked for Host bearer material.
	requireNoHostSecret(c.t, method+" "+target, w.Body.String())
	return w
}

// write sends a browser write with the mandatory custom header and same-origin
// metadata that a real browser fetch would attach.
func (c *webClient) write(method, target, body string) *httptest.ResponseRecorder {
	return c.do(method, target, body, map[string]string{
		"X-Mote-Web":     "1",
		"Origin":         "http://example.com",
		"Sec-Fetch-Site": "same-origin",
	})
}

func decodeBodyMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not a JSON object: %v; body=%q", err, w.Body.String())
	}
	return m
}

func responseErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := decodeBodyMap(t, w)
	env, _ := m["error"].(map[string]any)
	code, _ := env["code"].(string)
	return code
}

func requireNoHostSecret(t *testing.T, label, body string) {
	t.Helper()
	for _, secret := range []string{hostSecret, "MOTE_HOST_TOKEN"} {
		if strings.Contains(body, secret) {
			t.Fatalf("%s leaked Host token material %q", label, secret)
		}
	}
}
