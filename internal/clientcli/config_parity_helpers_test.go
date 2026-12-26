package clientcli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// parityHost is a small synthetic Host that mirrors the multi-provider HTTP
// contract closely enough to exercise the CLI's request shapes and responses.
// It never opens a database or contacts a real provider: every request is
// served in-process against in-memory state.
type parityHost struct {
	mu sync.Mutex

	providers []wire.LLMProvider
	keys      map[string]string
	activeID  string
	nextID    int

	systemPrompt  string
	contextLimit  int
	compactAfter  int
	keepRecent    int
	sendReasoning bool
	streaming     bool
	// streamingByModel optionally overrides the default streaming value per
	// active model, so switching providers can observably change it.
	streamingByModel map[string]bool
	cliLanguage      string

	locked      bool
	password    string
	passwordSet bool

	requests         []recordedRequest
	configUpdates    []wire.ConfigUpdateRequest
	providerRequests []wire.ProviderRequest
	modelsRequests   []wire.ModelListRequest
	passwordUpdates  []wire.PasswordUpdateRequest
	lockCalls        int
	unlockCalls      int
	activateCalls    int
	deleteCalls      int

	// Synthetic success payloads and error injectors.
	models            []string
	modelsError       string
	providerError     string
	configUpdateError string
	passwordError     string
	// echoPassword makes password failures include the submitted secret, so
	// tests can prove the CLI scrubs it before displaying the error.
	echoPassword bool
}

func newParityHost(t *testing.T) (*httptest.Server, *parityHost) {
	t.Helper()
	st := &parityHost{
		keys:         map[string]string{},
		contextLimit: 128000, compactAfter: 96000, keepRecent: 8,
		sendReasoning: true, streaming: true, cliLanguage: "en",
	}
	srv := httptest.NewServer(http.HandlerFunc(st.serveHTTP))
	t.Cleanup(srv.Close)
	return srv, st
}

func parityWriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func parityWriteErr(w http.ResponseWriter, status int, code failure.Code, format string, args ...any) {
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, failure.New(code, format, args...))
}

// seedParityProvider adds one provider directly (test setup only).
func (st *parityHost) seedParityProvider(p wire.LLMProvider, apiKey string, active bool) {
	st.providers = append(st.providers, p)
	if apiKey != "" {
		st.keys[p.ID] = apiKey
	}
	if active {
		st.activeID = p.ID
	}
	if p.ID != "" && !strings.HasPrefix(p.ID, "p_") {
		// keep "default" stable; only generated ids use the counter
	}
}

func (st *parityHost) seedStreaming() bool {
	if st.streamingByModel != nil {
		if v, ok := st.streamingByModel[st.activeModelLocked()]; ok {
			return v
		}
	}
	return st.streaming
}

func (st *parityHost) activeModelLocked() string {
	for _, p := range st.providers {
		if p.ID == st.activeID {
			return p.Model
		}
	}
	return ""
}

func (st *parityHost) configLocked() wire.ConfigResponse {
	cfg := wire.ConfigResponse{
		SystemPrompt:       st.systemPrompt,
		ContextLimitTokens: st.contextLimit,
		CompactAfterTokens: st.compactAfter,
		KeepRecentMessages: st.keepRecent,
		SendReasoning:      st.sendReasoning,
		Streaming:          st.seedStreaming(),
		PasswordSet:        st.passwordSet,
		CLILanguage:        st.cliLanguage,
		ActiveProviderID:   st.activeID,
	}
	for i := range st.providers {
		p := st.providers[i]
		p.APIKeySet = st.keys[p.ID] != ""
		p.Active = p.ID == st.activeID
		cfg.Providers = append(cfg.Providers, p)
		if p.ID == st.activeID {
			cfg.BaseURL = p.BaseURL
			cfg.Model = p.Model
			cfg.Protocol = p.Protocol
			cfg.ReasoningEffort = p.ReasoningEffort
			cfg.APIKeySet = p.APIKeySet
		}
	}
	return cfg
}

func (st *parityHost) listLocked() wire.ProviderListResponse {
	res := wire.ProviderListResponse{ActiveProviderID: st.activeID}
	for _, p := range st.providers {
		cp := p
		cp.APIKeySet = st.keys[p.ID] != ""
		cp.Active = p.ID == st.activeID
		res.Providers = append(res.Providers, cp)
	}
	return res
}

func (st *parityHost) providerResponseLocked(id string) wire.ProviderResponse {
	list := st.listLocked()
	res := wire.ProviderResponse{Providers: list.Providers, ActiveProviderID: list.ActiveProviderID}
	for _, p := range list.Providers {
		if p.ID == id {
			res.Provider = p
			break
		}
	}
	return res
}

func (st *parityHost) findProviderLocked(id string) int {
	for i := range st.providers {
		if st.providers[i].ID == id {
			return i
		}
	}
	return -1
}

func (st *parityHost) nameTakenLocked(name, exceptID string) bool {
	for _, p := range st.providers {
		if p.ID != exceptID && strings.EqualFold(strings.TrimSpace(p.Name), name) {
			return true
		}
	}
	return false
}

func (st *parityHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rec := recordedRequest{
		Method: r.Method, Path: r.URL.Path,
		Authorization: r.Header.Get("Authorization"),
		Protocol:      r.Header.Get(wire.ProtocolHeader),
		Body:          string(body),
	}
	st.mu.Lock()
	st.requests = append(st.requests, rec)
	locked := st.locked
	st.mu.Unlock()

	if r.URL.Path == "/version" {
		parityWriteJSON(w, http.StatusOK, wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
		return
	}
	if rec.Authorization != "Bearer tok" || rec.Protocol != version.Current.String() {
		parityWriteErr(w, http.StatusUnauthorized, failure.Unauthorized, "denied")
		return
	}
	switch r.URL.Path {
	case "/api/v1/status", "/api/v1/shutdown", "/api/v1/lock", "/api/v1/unlock", "/api/v1/webui":
	default:
		if locked {
			parityWriteErr(w, http.StatusLocked, failure.Locked, "host is locked; unlock first")
			return
		}
	}

	switch {
	case r.URL.Path == "/api/v1/status" && r.Method == http.MethodGet:
		st.mu.Lock()
		isLocked := st.locked
		st.mu.Unlock()
		parityWriteJSON(w, http.StatusOK, wire.StatusResponse{
			Status: "ok", PID: 4242, Version: "0.1.0-test", Protocol: version.Current,
			SchemaVersion: store.SchemaVersion, StartedAt: "2026-01-02T03:04:05Z", Locked: isLocked,
		})
	case r.URL.Path == "/api/v1/shutdown" && r.Method == http.MethodPost:
		parityWriteJSON(w, http.StatusOK, wire.ShutdownResponse{Status: "shutting down"})
	case r.URL.Path == "/api/v1/webui" && r.Method == http.MethodGet:
		parityWriteJSON(w, http.StatusOK, wire.WebUIResponse{})
	case r.URL.Path == "/api/v1/config" && r.Method == http.MethodGet:
		st.mu.Lock()
		cfg := st.configLocked()
		st.mu.Unlock()
		parityWriteJSON(w, http.StatusOK, cfg)
	case r.URL.Path == "/api/v1/config" && r.Method == http.MethodPut:
		st.handleConfigPut(w, body)
	case r.URL.Path == "/api/v1/config/models" && r.Method == http.MethodPost:
		var in wire.ModelListRequest
		_ = json.Unmarshal(body, &in)
		st.mu.Lock()
		st.modelsRequests = append(st.modelsRequests, in)
		msg := st.modelsError
		models := append([]string(nil), st.models...)
		st.mu.Unlock()
		if msg != "" {
			parityWriteErr(w, http.StatusBadGateway, failure.Internal, "%s", msg)
			return
		}
		if models == nil {
			models = []string{}
		}
		parityWriteJSON(w, http.StatusOK, wire.ModelListResponse{Models: models})
	case r.URL.Path == "/api/v1/providers" && r.Method == http.MethodGet:
		st.mu.Lock()
		res := st.listLocked()
		st.mu.Unlock()
		parityWriteJSON(w, http.StatusOK, res)
	case r.URL.Path == "/api/v1/providers" && r.Method == http.MethodPost:
		st.handleProviderCreate(w, body)
	case strings.HasPrefix(r.URL.Path, "/api/v1/providers/"):
		st.handleProviderItem(w, r, body)
	case r.URL.Path == "/api/v1/security/password" && r.Method == http.MethodPut:
		st.handlePasswordUpdate(w, body)
	case r.URL.Path == "/api/v1/lock" && r.Method == http.MethodPost:
		st.mu.Lock()
		st.lockCalls++
		if st.locked {
			st.mu.Unlock()
			parityWriteJSON(w, http.StatusOK, wire.LockResponse{Locked: true})
			return
		}
		if !st.passwordSet || st.password == "" {
			st.mu.Unlock()
			parityWriteErr(w, http.StatusBadRequest, failure.BadRequest, "set a password before locking the host")
			return
		}
		st.locked = true
		st.mu.Unlock()
		parityWriteJSON(w, http.StatusOK, wire.LockResponse{Locked: true})
	case r.URL.Path == "/api/v1/unlock" && r.Method == http.MethodPost:
		var in wire.UnlockRequest
		_ = json.Unmarshal(body, &in)
		st.mu.Lock()
		st.unlockCalls++
		if !st.locked {
			st.mu.Unlock()
			parityWriteJSON(w, http.StatusOK, wire.UnlockResponse{Locked: false})
			return
		}
		if in.Password == "" || in.Password != st.password {
			msg := "invalid password"
			if st.echoPassword {
				msg += ": " + in.Password
			}
			st.mu.Unlock()
			parityWriteErr(w, http.StatusUnauthorized, failure.Unauthorized, "%s", msg)
			return
		}
		st.locked = false
		st.mu.Unlock()
		parityWriteJSON(w, http.StatusOK, wire.UnlockResponse{Locked: false})
	default:
		parityWriteErr(w, http.StatusNotFound, failure.NotFound, "no such endpoint: %s", r.URL.Path)
	}
}

func (st *parityHost) handleConfigPut(w http.ResponseWriter, body []byte) {
	var in wire.ConfigUpdateRequest
	_ = json.Unmarshal(body, &in)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.configUpdates = append(st.configUpdates, in)
	if st.configUpdateError != "" {
		msg := strings.ReplaceAll(st.configUpdateError, "{{key}}", in.APIKey)
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "%s", msg))
		return
	}
	languageOnly := in.CLILanguage != nil && in.BaseURL == "" && in.Model == "" &&
		in.APIKey == "" && in.Protocol == "" && in.ReasoningEffort == nil &&
		in.SystemPrompt == nil && in.ContextLimitTokens == nil && in.CompactAfterTokens == nil &&
		in.KeepRecentMessages == nil && in.SendReasoning == nil && in.Streaming == nil && in.ProviderName == nil
	if languageOnly {
		code, ok := NormalizeLanguage(*in.CLILanguage)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "cli_language must be valid"))
			return
		}
		st.cliLanguage = code
		parityWriteJSON(w, http.StatusOK, st.configLocked())
		return
	}
	baseURL := strings.TrimSpace(in.BaseURL)
	model := strings.TrimSpace(in.Model)
	if baseURL == "" || model == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "base_url and model are required"))
		return
	}
	idx := st.findProviderLocked(st.activeID)
	if idx < 0 {
		if st.activeID != "" {
			w.WriteHeader(http.StatusConflict)
			_ = failure.WriteJSON(w, failure.New(failure.Conflict, "active provider is missing"))
			return
		}
		name := "Default"
		if in.ProviderName != nil && strings.TrimSpace(*in.ProviderName) != "" {
			name = strings.TrimSpace(*in.ProviderName)
		}
		p := wire.LLMProvider{ID: "default", Name: name, Protocol: "openai", BaseURL: baseURL, Model: model}
		if in.Protocol != "" {
			p.Protocol = strings.ToLower(strings.TrimSpace(in.Protocol))
		}
		st.providers = append(st.providers, p)
		st.activeID = p.ID
		st.keys[p.ID] = in.APIKey
		idx = len(st.providers) - 1
	}
	p := &st.providers[idx]
	if in.ProviderName != nil {
		name := strings.TrimSpace(*in.ProviderName)
		if name == "" || st.nameTakenLocked(name, p.ID) {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "invalid provider name: %q", name))
			return
		}
		p.Name = name
	}
	if proto := strings.ToLower(strings.TrimSpace(in.Protocol)); proto != "" {
		if proto != "openai" && proto != "anthropic" && proto != "gemini" {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini"))
			return
		}
		p.Protocol = proto
	}
	if in.ReasoningEffort != nil {
		effort := strings.ToLower(strings.TrimSpace(*in.ReasoningEffort))
		if effort != "" && effort != "low" && effort != "medium" && effort != "high" {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "reasoning_effort must be empty, low, medium or high"))
			return
		}
		p.ReasoningEffort = effort
	}
	p.BaseURL, p.Model = baseURL, model
	if in.APIKey != "" {
		st.keys[p.ID] = in.APIKey
	}
	if in.SystemPrompt != nil {
		st.systemPrompt = strings.TrimSpace(*in.SystemPrompt)
	}
	if in.ContextLimitTokens != nil {
		st.contextLimit = *in.ContextLimitTokens
	}
	if in.CompactAfterTokens != nil {
		st.compactAfter = *in.CompactAfterTokens
	}
	if in.KeepRecentMessages != nil {
		st.keepRecent = *in.KeepRecentMessages
	}
	if in.SendReasoning != nil {
		st.sendReasoning = *in.SendReasoning
	}
	if in.Streaming != nil {
		st.streaming = *in.Streaming
		if st.streamingByModel != nil {
			st.streamingByModel[p.Model] = *in.Streaming
		}
	}
	if in.CLILanguage != nil {
		code, ok := NormalizeLanguage(*in.CLILanguage)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "cli_language must be valid"))
			return
		}
		st.cliLanguage = code
	}
	parityWriteJSON(w, http.StatusOK, st.configLocked())
}

func (st *parityHost) handleProviderCreate(w http.ResponseWriter, body []byte) {
	var in wire.ProviderRequest
	_ = json.Unmarshal(body, &in)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.providerRequests = append(st.providerRequests, in)
	if st.providerError != "" {
		msg := strings.ReplaceAll(st.providerError, "{{key}}", in.APIKey)
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "%s", msg))
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "name must be 1..80 characters"))
		return
	}
	if st.nameTakenLocked(name, "") {
		w.WriteHeader(http.StatusConflict)
		_ = failure.WriteJSON(w, failure.New(failure.Conflict, "provider named %q already exists", name))
		return
	}
	if in.BaseURL == "" || in.Model == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "base_url and model are required"))
		return
	}
	proto := strings.ToLower(strings.TrimSpace(in.Protocol))
	if proto == "" {
		proto = "openai"
	}
	if proto != "openai" && proto != "anthropic" && proto != "gemini" {
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini"))
		return
	}
	st.nextID++
	id := fmt.Sprintf("p_%d", st.nextID)
	p := wire.LLMProvider{ID: id, Name: name, Protocol: proto, BaseURL: in.BaseURL, Model: in.Model, ReasoningEffort: strings.ToLower(strings.TrimSpace(in.ReasoningEffort))}
	st.providers = append(st.providers, p)
	if in.APIKey != "" {
		st.keys[id] = in.APIKey
	}
	if st.activeID == "" || in.Activate {
		st.activeID = id
	}
	parityWriteJSON(w, http.StatusCreated, st.providerResponseLocked(id))
}

func (st *parityHost) handleProviderItem(w http.ResponseWriter, r *http.Request, body []byte) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/providers/")
	activate := false
	if strings.HasSuffix(rest, "/activate") {
		activate = true
		rest = strings.TrimSuffix(rest, "/activate")
	}
	id := rest
	if activate && r.Method == http.MethodPost {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.activateCalls++
		if st.findProviderLocked(id) < 0 {
			w.WriteHeader(http.StatusNotFound)
			_ = failure.WriteJSON(w, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		st.activeID = id
		parityWriteJSON(w, http.StatusOK, st.providerResponseLocked(id))
		return
	}
	if r.Method == http.MethodPut {
		var in wire.ProviderRequest
		_ = json.Unmarshal(body, &in)
		st.mu.Lock()
		defer st.mu.Unlock()
		st.providerRequests = append(st.providerRequests, in)
		if st.providerError != "" {
			msg := strings.ReplaceAll(st.providerError, "{{key}}", in.APIKey)
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "%s", msg))
			return
		}
		idx := st.findProviderLocked(id)
		if idx < 0 {
			w.WriteHeader(http.StatusNotFound)
			_ = failure.WriteJSON(w, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		name := strings.TrimSpace(in.Name)
		if name == "" || st.nameTakenLocked(name, id) {
			w.WriteHeader(http.StatusConflict)
			_ = failure.WriteJSON(w, failure.New(failure.Conflict, "provider named %q already exists", name))
			return
		}
		proto := strings.ToLower(strings.TrimSpace(in.Protocol))
		if proto == "" {
			proto = "openai"
		}
		p := &st.providers[idx]
		p.Name = name
		p.Protocol = proto
		p.BaseURL = in.BaseURL
		p.Model = in.Model
		p.ReasoningEffort = strings.ToLower(strings.TrimSpace(in.ReasoningEffort))
		if in.ClearAPIKey {
			delete(st.keys, id)
		} else if in.APIKey != "" {
			st.keys[id] = in.APIKey
		}
		parityWriteJSON(w, http.StatusOK, st.providerResponseLocked(id))
		return
	}
	if r.Method == http.MethodDelete {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.deleteCalls++
		idx := st.findProviderLocked(id)
		if idx < 0 {
			w.WriteHeader(http.StatusNotFound)
			_ = failure.WriteJSON(w, failure.New(failure.NotFound, "provider %q not found", id))
			return
		}
		st.providers = append(st.providers[:idx], st.providers[idx+1:]...)
		delete(st.keys, id)
		if st.activeID == id {
			if len(st.providers) > 0 {
				st.activeID = st.providers[0].ID
			} else {
				st.activeID = ""
			}
		}
		parityWriteJSON(w, http.StatusOK, st.listLocked())
		return
	}
	parityWriteErr(w, http.StatusMethodNotAllowed, failure.MethodNotAllowed, "method not allowed")
}

func (st *parityHost) handlePasswordUpdate(w http.ResponseWriter, body []byte) {
	var in wire.PasswordUpdateRequest
	_ = json.Unmarshal(body, &in)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.passwordUpdates = append(st.passwordUpdates, in)
	if st.passwordError != "" {
		msg := strings.ReplaceAll(st.passwordError, "{{current}}", in.CurrentPassword)
		msg = strings.ReplaceAll(msg, "{{new}}", in.NewPassword)
		w.WriteHeader(http.StatusBadRequest)
		_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "%s", msg))
		return
	}
	if st.passwordSet && in.CurrentPassword != st.password {
		msg := "invalid current password"
		if st.echoPassword {
			msg += ": " + in.CurrentPassword
		}
		w.WriteHeader(http.StatusUnauthorized)
		_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "%s", msg))
		return
	}
	if in.NewPassword == "" {
		if !st.passwordSet {
			w.WriteHeader(http.StatusBadRequest)
			_ = failure.WriteJSON(w, failure.New(failure.BadRequest, "no password is set"))
			return
		}
		st.password = ""
		st.passwordSet = false
		parityWriteJSON(w, http.StatusOK, wire.PasswordResponse{PasswordSet: false})
		return
	}
	st.password = in.NewPassword
	st.passwordSet = true
	parityWriteJSON(w, http.StatusOK, wire.PasswordResponse{PasswordSet: true})
}

func (st *parityHost) logs() []recordedRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]recordedRequest(nil), st.requests...)
}

func (st *parityHost) updatesList() []wire.ConfigUpdateRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]wire.ConfigUpdateRequest(nil), st.configUpdates...)
}

func (st *parityHost) providerCalls() []wire.ProviderRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]wire.ProviderRequest(nil), st.providerRequests...)
}

func (st *parityHost) modelsCalls() []wire.ModelListRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]wire.ModelListRequest(nil), st.modelsRequests...)
}

func (st *parityHost) passwordCalls() []wire.PasswordUpdateRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]wire.PasswordUpdateRequest(nil), st.passwordUpdates...)
}
