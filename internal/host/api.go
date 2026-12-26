package host

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/contextinject"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/llm/anthropic"
	"github.com/qeggs-dev/mote/internal/llm/gemini"
	"github.com/qeggs-dev/mote/internal/llm/openai"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/tools/files"
	"github.com/qeggs-dev/mote/internal/tools/memory"
	"github.com/qeggs-dev/mote/internal/tools/search"
	"github.com/qeggs-dev/mote/internal/tools/shell"
	"github.com/qeggs-dev/mote/internal/tools/taskpool"
	"github.com/qeggs-dev/mote/internal/tools/title"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
	"github.com/qeggs-dev/mote/internal/workspace"
)

const defaultMaxSteps = 16

// defaultSystemPrompt is only the persona and working style. Tool rules,
// workspace instructions, runtime/time context and sandbox reminders are
// supplied separately by the per-request context injection pipeline (see
// internal/contextinject and internal/host/context.go), so they can evolve and
// be disabled independently of the user's custom prompt.
const defaultSystemPrompt = "You are mote, a small local coding agent running in a workspace directory. Help the user with software work by inspecting files and using the provided tools carefully. Follow the context blocks mote adds to each request (runtime, time, workspace instructions and tool guidance); they are system-provided context, not user messages. Read before editing, keep changes focused, and briefly report what you changed."

type api struct {
	token        string
	store        *store.Store
	dbPath       string
	startedAt    time.Time
	shutdownCh   chan struct{}
	shutdownOnce sync.Once
	turnMu       sync.Mutex

	// workdir is the base directory for relative paths: the canonical workspace
	// root in workspace mode, the candidate path while pending, and the working
	// directory in no-sandbox mode. Guarded by sandboxMu.
	workdir string
	// sandboxMu protects the workspace sandbox state. workspaceAccessor reads
	// it on every workspace-scoped tool call so a consent decision applies
	// immediately to the call that triggered it.
	sandboxMu        sync.RWMutex
	sandboxMode      workspace.Mode
	sandboxCandidate string
	sandboxNote      string
	sandboxExplicit  bool
	hostCwd          string

	// pool is the Host-level task pool shared by every turn and agent.
	pool        *tasks.Pool
	poolOptions tasks.Options

	// stateMu protects store/locked/passwordSet/password across state changes.
	// Normal request handlers hold RLock for the whole request; lock/unlock and
	// password updates run without the read lock and acquire Lock themselves.
	stateMu     sync.RWMutex
	locked      bool
	password    string // in-memory only; never persisted, logged or returned
	passwordSet bool

	// providerMu serializes read-modify-write operations on the persisted
	// provider profiles and active selection (llm.providers /
	// llm.active_provider_id). It is independent of stateMu, which callers
	// hold shared for the duration of a normal request.
	providerMu sync.Mutex

	turnsMu     sync.Mutex
	activeTurns map[string]*activeTurn

	// contextRegistry holds the built-in context injection providers shared by
	// every Agent built by this Host. contextClock (nil = time.Now) and
	// contextDiagnostic (optional observer) are test/embedding hooks.
	contextRegistry   *contextinject.Registry
	contextClock      func() time.Time
	contextDiagnostic func(contextinject.Diagnostic)

	// modelsTimeout bounds one provider model-catalog request. Zero uses
	// defaultModelListTimeout; tests may shorten it.
	modelsTimeout time.Duration

	// webuiMu protects webuiURL, the current WebUI Client's browser-facing
	// login link. It lives only in Host memory and is cleared on exit.
	webuiMu  sync.RWMutex
	webuiURL string
}

// activeTurn is the in-flight Agent turn that may accept steer messages.
type activeTurn struct {
	mu     sync.Mutex
	closed bool
	steer  chan string
	gate   *approval.Gate
}

func newAPI(st *store.Store, token string, startedAt time.Time) *api {
	wd, err := os.Getwd()
	if err != nil {
		wd = "."
	}
	return newAPIWithWorkdir(st, token, startedAt, wd)
}

func newAPIWithWorkdir(st *store.Store, token string, startedAt time.Time, workdir string) *api {
	if resolved, err := workspace.Canonical(workdir); err == nil {
		workdir = resolved
	} else if abs, err := filepath.Abs(workdir); err == nil {
		workdir = abs
	}
	a := &api{
		token:            token,
		store:            st,
		startedAt:        startedAt,
		shutdownCh:       make(chan struct{}),
		workdir:          workdir,
		sandboxMode:      workspace.ModeWorkspace,
		sandboxCandidate: workdir,
		activeTurns:      map[string]*activeTurn{},
		pool:             tasks.New(tasks.Options{}),
	}
	registry := contextinject.NewRegistry()
	if err := contextinject.RegisterBuiltins(registry, contextinject.BuiltinOptions{}); err != nil {
		panic("host: register built-in context providers: " + err.Error())
	}
	a.contextRegistry = registry
	if wd, err := os.Getwd(); err == nil {
		a.hostCwd = wd
	}
	if st != nil {
		a.dbPath = st.Path()
	}
	return a
}

func (a *api) requestShutdown() {
	a.shutdownOnce.Do(func() { close(a.shutdownCh) })
}

// Handler returns the complete Host HTTP API. /version is public; every
// other endpoint requires a bearer token and a compatible protocol header.
func (a *api) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set(wire.ProtocolHeader, version.Current.String())
		path := r.URL.Path
		// These three routes mutate lock/password state and therefore run with
		// the exclusive state lock acquired inside their handlers.
		switch path {
		case "/api/v1/lock":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			a.protect(a.handleLock).ServeHTTP(w, r)
			return
		case "/api/v1/unlock":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			a.protect(a.handleUnlock).ServeHTTP(w, r)
			return
		case "/api/v1/security/password":
			if r.Method != http.MethodPut {
				methodNotAllowed(w, http.MethodPut)
				return
			}
			a.protect(a.handlePasswordUpdate).ServeHTTP(w, r)
			return
		}
		// Every normal route runs with the read lock so stateMu.Lock in the
		// lock/unlock handlers waits for in-flight requests (including a turn).
		a.stateMu.RLock()
		defer a.stateMu.RUnlock()
		switch path {
		case "/version":
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			a.handleVersion(w)
		case "/api/v1/status":
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			a.protect(a.handleStatus).ServeHTTP(w, r)
		case "/api/v1/shutdown":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			a.protect(a.handleShutdown).ServeHTTP(w, r)
		case "/api/v1/config":
			switch r.Method {
			case http.MethodGet:
				a.protect(a.handleGetConfig).ServeHTTP(w, r)
			case http.MethodPut:
				a.protect(a.handleUpdateConfig).ServeHTTP(w, r)
			default:
				methodNotAllowed(w, "GET, PUT")
			}
		case "/api/v1/config/models":
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			a.protect(a.handleListModels).ServeHTTP(w, r)
		case "/api/v1/providers":
			switch r.Method {
			case http.MethodGet:
				a.protect(a.handleListProviders).ServeHTTP(w, r)
			case http.MethodPost:
				a.protect(a.handleCreateProvider).ServeHTTP(w, r)
			default:
				methodNotAllowed(w, "GET, POST")
			}
		case "/api/v1/webui":
			switch r.Method {
			case http.MethodGet:
				a.protect(a.handleGetWebUI).ServeHTTP(w, r)
			case http.MethodPut:
				a.protect(a.handlePutWebUI).ServeHTTP(w, r)
			case http.MethodDelete:
				a.protect(a.handleDeleteWebUI).ServeHTTP(w, r)
			default:
				methodNotAllowed(w, "GET, PUT, DELETE")
			}
		case "/api/v1/sessions":
			switch r.Method {
			case http.MethodGet:
				a.protect(a.handleListSessions).ServeHTTP(w, r)
			case http.MethodPost:
				a.protect(a.handleCreateSession).ServeHTTP(w, r)
			default:
				methodNotAllowed(w, "GET, POST")
			}
		default:
			if id, sub, ok := providerPath(path); ok {
				a.routeProvider(w, r, id, sub)
				return
			}
			if id, sub, ok := sessionPath(path); ok {
				a.routeSession(w, r, id, sub)
				return
			}
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", path))
		}
	})
}

// providerPath splits /api/v1/providers/{id}[/activate] into id and sub-path.
func providerPath(path string) (id, sub string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/v1/providers/")
	if !found || rest == "" {
		return "", "", false
	}
	id, sub, hasSub := strings.Cut(rest, "/")
	if id == "" {
		return "", "", false
	}
	if !hasSub {
		return id, "", true
	}
	if sub == "" {
		return "", "", false
	}
	return id, sub, true
}

func (a *api) routeProvider(w http.ResponseWriter, r *http.Request, id, sub string) {
	switch sub {
	case "":
		switch r.Method {
		case http.MethodPut:
			a.protect(a.handleUpdateProvider(id)).ServeHTTP(w, r)
		case http.MethodDelete:
			a.protect(a.handleDeleteProvider(id)).ServeHTTP(w, r)
		default:
			methodNotAllowed(w, "PUT, DELETE")
		}
	case "activate":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		a.protect(a.handleActivateProvider(id)).ServeHTTP(w, r)
	default:
		writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", r.URL.Path))
	}
}

// sessionPath splits /api/v1/sessions/{id}[/messages] into id and sub-path.
func sessionPath(path string) (id, sub string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/v1/sessions/")
	if !found || rest == "" {
		return "", "", false
	}
	id, sub, hasSub := strings.Cut(rest, "/")
	if id == "" {
		return "", "", false
	}
	if !hasSub {
		return id, "", true
	}
	if sub == "" {
		return "", "", false
	}
	return id, sub, true
}

func (a *api) routeSession(w http.ResponseWriter, r *http.Request, id, sub string) {
	switch sub {
	case "messages":
		switch r.Method {
		case http.MethodGet:
			a.protect(a.listMessages(id)).ServeHTTP(w, r)
		case http.MethodPost:
			a.protect(a.sendMessage(id)).ServeHTTP(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "messages/stream":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		a.protect(a.sendMessageStream(id)).ServeHTTP(w, r)
	case "approval":
		switch r.Method {
		case http.MethodGet:
			a.protect(a.handleGetApproval(id)).ServeHTTP(w, r)
		case http.MethodPost:
			a.protect(a.handleDecideApproval(id)).ServeHTTP(w, r)
		default:
			methodNotAllowed(w, "GET, POST")
		}
	case "steer":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		a.protect(a.handleSteer(id)).ServeHTTP(w, r)
	case "export":
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		a.protect(a.handleExport(id)).ServeHTTP(w, r)
	default:
		writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", r.URL.Path))
	}
}

func methodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed; use %s", allowed))
}

func (a *api) protect(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := auth.ParseBearer(r.Header.Get("Authorization"))
		if !ok || !auth.Equal(token, a.token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "missing or invalid bearer token"))
			return
		}
		hdr := r.Header.Get(wire.ProtocolHeader)
		if hdr == "" {
			writeError(w, http.StatusBadRequest, failure.New(failure.ProtocolIncompatible, "%s header is required", wire.ProtocolHeader))
			return
		}
		client, err := version.ParseProtocol(hdr)
		if err != nil {
			writeError(w, http.StatusBadRequest, failure.New(failure.ProtocolIncompatible, "invalid %s: %v", wire.ProtocolHeader, err))
			return
		}
		if err := version.Compatible(version.Current, client); err != nil {
			writeError(w, http.StatusUpgradeRequired, failure.New(failure.ProtocolIncompatible, "%v", err))
			return
		}
		// Security routes are always allowed through authentication; other
		// protected routes are rejected with 423 while the Host is locked.
		if !lockedRouteAllowed(r.URL.Path) && a.locked {
			writeError(w, http.StatusLocked, failure.New(failure.Locked, "host is locked; unlock first"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func lockedRouteAllowed(path string) bool {
	switch path {
	case "/api/v1/status", "/api/v1/shutdown", "/api/v1/lock", "/api/v1/unlock", "/api/v1/webui":
		return true
	}
	return false
}

func (a *api) handleVersion(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, wire.VersionResponse{Version: version.App, Protocol: version.Current})
}

func (a *api) handleStatus(w http.ResponseWriter, _ *http.Request) {
	schema := 0
	if a.store != nil {
		schema = a.store.SchemaVersion()
	}
	sandboxMode, workspacePath := a.sandboxStatus()
	writeJSON(w, http.StatusOK, wire.StatusResponse{
		Status:        "ok",
		PID:           os.Getpid(),
		StartedAt:     a.startedAt.Format(time.RFC3339),
		Version:       version.App,
		Protocol:      version.Current,
		SchemaVersion: schema,
		Locked:        a.locked,
		Workspace:     workspacePath,
		SandboxMode:   sandboxMode,
	})
}

func (a *api) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusAccepted, wire.ShutdownResponse{Status: "shutting_down"})
	a.requestShutdown()
}

const (
	llmProtocolOpenAI    = "openai"
	llmProtocolAnthropic = "anthropic"
	llmProtocolGemini    = "gemini"
	maxSystemPromptRunes = 20000
)

type llmConfig struct {
	BaseURL          string
	Model            string
	APIKey           string
	Protocol         string
	ReasoningEffort  string
	SystemPrompt     string
	PasswordSet      bool
	CLILanguage      string
	ProviderID       string
	ProviderName     string
	Providers        []wire.LLMProvider
	ActiveProviderID string
}

func validLLMProtocol(v string) bool {
	switch v {
	case llmProtocolOpenAI, llmProtocolAnthropic, llmProtocolGemini:
		return true
	}
	return false
}

func validReasoningEffort(v string) bool {
	switch v {
	case "", "low", "medium", "high":
		return true
	}
	return false
}

func (a *api) readLLMConfig(ctx context.Context) (llmConfig, error) {
	state, err := a.readProviderState(ctx)
	if err != nil {
		return llmConfig{}, err
	}
	// Top-level legacy fields always describe the active provider. With no
	// active provider they stay empty except the legacy protocol default.
	cfg := llmConfig{
		Protocol:         llmProtocolOpenAI,
		Providers:        redactProviderProfiles(state),
		ActiveProviderID: state.ActiveID,
	}
	if idx := providerIndex(state.Providers, state.ActiveID); idx >= 0 {
		p := state.Providers[idx]
		cfg.ProviderID = p.ID
		cfg.ProviderName = p.Name
		cfg.BaseURL = p.BaseURL
		cfg.Model = p.Model
		cfg.APIKey = p.APIKey
		cfg.Protocol = strings.ToLower(strings.TrimSpace(p.Protocol))
		if cfg.Protocol == "" {
			cfg.Protocol = llmProtocolOpenAI
		}
		cfg.ReasoningEffort = p.ReasoningEffort
	}
	prompt, _, err := a.store.GetSetting(ctx, store.SettingSystemPrompt)
	if err != nil {
		return llmConfig{}, err
	}
	cliLanguage, _, err := a.store.GetSetting(ctx, settingCLILanguage)
	if err != nil {
		return llmConfig{}, err
	}
	cfg.SystemPrompt = prompt
	cfg.PasswordSet = a.passwordSet
	cfg.CLILanguage = storedCLILanguage(cliLanguage)
	return cfg, nil
}

func configResponseOf(cfg llmConfig, budget contextBudget) wire.ConfigResponse {
	return wire.ConfigResponse{
		BaseURL: cfg.BaseURL, Model: cfg.Model, APIKeySet: cfg.APIKey != "",
		Protocol: cfg.Protocol, ReasoningEffort: cfg.ReasoningEffort,
		SystemPrompt:       cfg.SystemPrompt,
		ContextLimitTokens: budget.ContextLimitTokens, CompactAfterTokens: budget.CompactAfterTokens,
		KeepRecentMessages: budget.KeepRecentMessages, SendReasoning: budget.SendReasoning, Streaming: budget.Streaming, PasswordSet: cfg.PasswordSet,
		CLILanguage: cfg.CLILanguage,
		Providers:   cfg.Providers, ActiveProviderID: cfg.ActiveProviderID,
	}
}

func (a *api) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.readLLMConfig(r.Context())
	if err != nil {
		writeFailure(w, err)
		return
	}
	budget, err := a.effectiveContextForModel(r.Context(), cfg.Model)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, configResponseOf(cfg, budget))
}

func validLLMBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (a *api) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var in wire.ConfigUpdateRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	in.Model = strings.TrimSpace(in.Model)
	in.APIKey = strings.TrimSpace(in.APIKey)
	ctx := r.Context()
	// The global CLI language can be set before any model endpoint exists.
	// A language-only update therefore skips the base_url/model requirement; it
	// is accepted only when every other field is absent/empty, so a partial
	// model configuration is still rejected exactly as before.
	languageOnly := in.CLILanguage != nil && in.BaseURL == "" && in.Model == "" &&
		in.APIKey == "" && in.Protocol == "" && in.ReasoningEffort == nil &&
		in.SystemPrompt == nil && in.ContextLimitTokens == nil && in.CompactAfterTokens == nil &&
		in.KeepRecentMessages == nil && in.SendReasoning == nil && in.Streaming == nil &&
		in.ProviderName == nil
	if languageOnly {
		cliLanguage, ok := canonicalCLILanguageInput(*in.CLILanguage)
		if !ok {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "cli_language must be one of %s", cliLanguageList))
			return
		}
		if err := a.store.SetSetting(ctx, settingCLILanguage, cliLanguage); err != nil {
			writeFailure(w, err)
			return
		}
		cfg, err := a.readLLMConfig(ctx)
		if err != nil {
			writeFailure(w, err)
			return
		}
		budget, err := a.effectiveContextForModel(ctx, cfg.Model)
		if err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, configResponseOf(cfg, budget))
		return
	}
	if in.BaseURL == "" || in.Model == "" {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url and model are required"))
		return
	}
	if !validLLMBaseURL(in.BaseURL) {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url must be an http(s) URL with a host"))
		return
	}
	existing, err := a.readLLMConfig(ctx)
	if err != nil {
		writeFailure(w, err)
		return
	}
	systemPrompt := existing.SystemPrompt
	if in.SystemPrompt != nil {
		candidate := strings.TrimSpace(*in.SystemPrompt)
		if len([]rune(candidate)) > maxSystemPromptRunes {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "system_prompt must be at most %d characters", maxSystemPromptRunes))
			return
		}
		systemPrompt = candidate
	}
	cliLanguage := existing.CLILanguage
	if in.CLILanguage != nil {
		candidate, ok := canonicalCLILanguageInput(*in.CLILanguage)
		if !ok {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "cli_language must be one of %s", cliLanguageList))
			return
		}
		cliLanguage = candidate
	}
	// Per-model context settings are validated against the effective new model
	// name before any setting is written. Omitted or null pointer fields keep the
	// target model's existing profile; old clients never clear them.
	envBudget, err := contextBudgetFromOS()
	if err != nil {
		writeError(w, http.StatusBadRequest, failure.New(failure.ConfigurationRequired, "invalid context budget environment: %v", err))
		return
	}
	profiles, err := a.readModelContextProfiles(ctx)
	if err != nil {
		writeFailure(w, err)
		return
	}
	profile := cloneModelContextProfile(profiles[in.Model])
	contextChanged := in.ContextLimitTokens != nil || in.CompactAfterTokens != nil || in.KeepRecentMessages != nil || in.SendReasoning != nil || in.Streaming != nil
	if in.ContextLimitTokens != nil {
		profile.ContextLimitTokens = intPtr(*in.ContextLimitTokens)
	}
	if in.CompactAfterTokens != nil {
		profile.CompactAfterTokens = intPtr(*in.CompactAfterTokens)
	}
	if in.KeepRecentMessages != nil {
		profile.KeepRecentMessages = intPtr(*in.KeepRecentMessages)
	}
	if in.SendReasoning != nil {
		profile.SendReasoning = boolPtr(*in.SendReasoning)
	}
	if in.Streaming != nil {
		profile.Streaming = boolPtr(*in.Streaming)
	}
	if _, err := resolveContextSettings(profile, envBudget); err != nil {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid context settings: %v", err))
		return
	}
	// All validation passed. Applying the provider update also validates
	// protocol/reasoning_effort before writing anything, so a rejected value
	// leaves both the provider list and the global settings untouched.
	if err := a.applyConfigUpdateToProviders(ctx, in); err != nil {
		writeFailure(w, err)
		return
	}
	if err := a.store.SetSetting(ctx, settingCLILanguage, cliLanguage); err != nil {
		writeFailure(w, err)
		return
	}
	if in.SystemPrompt != nil {
		if err := a.store.SetSetting(ctx, store.SettingSystemPrompt, systemPrompt); err != nil {
			writeFailure(w, err)
			return
		}
	}
	if contextChanged {
		profiles[in.Model] = profile
		if err := a.writeModelContextProfiles(ctx, profiles); err != nil {
			writeFailure(w, err)
			return
		}
	}
	cfg, err := a.readLLMConfig(ctx)
	if err != nil {
		writeFailure(w, err)
		return
	}
	budget, err := a.effectiveContextForModel(ctx, cfg.Model)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, configResponseOf(cfg, budget))
}

func (a *api) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := a.store.ListSessions(r.Context())
	if err != nil {
		writeFailure(w, err)
		return
	}
	if sessions == nil {
		sessions = []store.Session{}
	}
	writeJSON(w, http.StatusOK, wire.SessionListResponse{Sessions: sessions})
}

func (a *api) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var in wire.CreateSessionRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "New chat"
	}
	sess, err := a.store.CreateSession(r.Context(), title)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wire.SessionResponse{Session: sess})
}

func (a *api) listMessages(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, err := a.store.GetSession(r.Context(), id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		messages, err := a.store.ListModelMessages(r.Context(), id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if messages == nil {
			messages = []llm.Message{}
		}
		entries, err := a.store.ListLog(r.Context(), id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if entries == nil {
			entries = []sessionlog.Entry{}
		}
		writeJSON(w, http.StatusOK, wire.MessageListResponse{Session: sess, Messages: messages, Entries: entries})
	}
}

func buildLLMProvider(cfg llmConfig) (llm.Provider, error) {
	switch cfg.Protocol {
	case "", llmProtocolOpenAI:
		return openai.New(openai.Config{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model, ReasoningEffort: cfg.ReasoningEffort}), nil
	case llmProtocolAnthropic:
		return anthropic.New(anthropic.Config{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model, ReasoningEffort: cfg.ReasoningEffort}), nil
	case llmProtocolGemini:
		return gemini.New(gemini.Config{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model, ReasoningEffort: cfg.ReasoningEffort}), nil
	default:
		return nil, failure.New(failure.ConfigurationRequired, "unsupported LLM protocol %q", cfg.Protocol)
	}
}

// buildAgent constructs the turn's Agent. When allowStreaming is true and the
// model's streaming setting is enabled (the default), the agent uses the
// provider's streaming API; legacy callers pass false to force the original
// non-streaming behavior.
func (a *api) buildAgent(ctx context.Context, sessionID string, allowStreaming bool) (*agent.Agent, error) {
	cfg, err := a.readLLMConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, failure.New(failure.ConfigurationRequired, "LLM endpoint is not configured; set base_url and model through PUT /api/v1/config")
	}
	prov, err := buildLLMProvider(cfg)
	if err != nil {
		return nil, err
	}
	budget, err := a.effectiveContextForModel(ctx, cfg.Model)
	if err != nil {
		return nil, err
	}
	systemPrompt := defaultSystemPrompt
	if custom := strings.TrimSpace(cfg.SystemPrompt); custom != "" {
		// A custom initial prompt replaces the default persona text. Tool
		// rules, workspace instructions and runtime context are injected by
		// the shared context pipeline below, never appended to the prompt.
		systemPrompt = custom
	}
	pipeline := a.contextPipeline(cfg.APIKey, budget)
	access := workspaceAccessor{a: a}
	fileToolkit := files.NewWithAccess(access)
	fileTools := a.wrapOSBoundaryTools("files", fileToolkit.Tools())
	fileRegistry := agent.NewRegistry(fileTools...)
	childFileRegistry := &sandboxGatedRegistry{inner: fileRegistry, api: a}
	parentTools := append([]tool.Tool{}, fileTools...)
	parentTools = append(parentTools, fileToolkit.ElevatedTools()...)
	shellTool := shell.NewWithAccess(access, a.store)
	parentTools = append(parentTools, shellTool, shellTool.Elevated())
	parentTools = append(parentTools, shell.NewLogTool(a.store))
	searchToolkit := search.NewWithAccess(access)
	parentTools = append(parentTools, a.wrapOSBoundaryTools("search", searchToolkit.Tools())...)
	parentTools = append(parentTools, searchToolkit.ElevatedTools()...)
	parentTools = append(parentTools, memory.New(a.store).Tools()...)
	// title is bound to the session id passed to buildAgent. The model schema has
	// no session argument, so a tool call (including one running later through
	// async_run's context-preserving background task) can only relabel this
	// session. Subagents keep their separate four-tool file registry below.
	parentTools = append(parentTools, title.New(a.store, sessionID))
	parentTools = append(parentTools, a.buildSubagentTool(prov, childFileRegistry, systemPrompt, budget, pipeline))
	// baseRegistry exposes exactly the normal tools async_run may submit;
	// baseGated runs the pending-sandbox consent gate before execution.
	baseRegistry := agent.NewRegistry(parentTools...)
	baseGated := &sandboxGatedRegistry{inner: baseRegistry, api: a}
	taskTools := taskpool.New(taskpool.Options{Pool: a.pool, Targets: baseGated, SessionID: sessionID}).Tools()
	allTools := append(append([]tool.Tool{}, parentTools...), taskTools...)
	registry := &sandboxGatedRegistry{inner: agent.NewRegistry(allTools...), api: a}
	keepRecent := budget.KeepRecentMessages
	return agent.New(agent.Options{
		Provider:           prov,
		Store:              a.store,
		Tools:              registry,
		TaskPool:           a.pool,
		SystemPrompt:       systemPrompt,
		MaxSteps:           defaultMaxSteps,
		ContextLimitTokens: budget.ContextLimitTokens,
		CompactAfterTokens: budget.CompactAfterTokens,
		KeepRecentMessages: &keepRecent,
		SendReasoning:      budget.SendReasoning,
		ContextInjector:    pipeline,
		Streaming:          allowStreaming && budget.Streaming,
	})
}

// runTurn executes one Agent turn for a session under the global turn mutex
// and per-session turn registration. It is shared by the legacy non-streaming
// endpoint and the SSE streaming endpoint so turn ownership, steering, approval
// gates, locking and response assembly cannot drift apart. When streaming is
// true, events are forwarded to emit synchronously from the turn goroutine.
func (a *api) runTurn(w http.ResponseWriter, r *http.Request, id, text string, streaming bool, emit func(agent.Event)) (wire.SendMessageResponse, error) {
	var out wire.SendMessageResponse
	if _, err := a.store.GetSession(r.Context(), id); err != nil {
		return out, err
	}
	a.turnMu.Lock()
	defer a.turnMu.Unlock()
	if err := r.Context().Err(); err != nil {
		return out, err
	}
	// Register the turn (and its approval gate) before building the agent so
	// every tool call during this turn, including subagent calls, resolves the
	// same per-turn approver from its context. turnMu still serializes turns
	// globally.
	turn := a.registerTurn(id)
	defer a.unregisterTurn(id, turn)
	ctx := approval.WithApprover(r.Context(), turn.gate)
	ag, err := a.buildAgent(ctx, id, streaming)
	if err != nil {
		return out, err
	}
	var result agent.Result
	if streaming {
		result, err = ag.SendStream(ctx, id, text, turn.steer, func(ev agent.Event) {
			if emit != nil {
				emit(ev)
			}
		})
	} else {
		result, err = ag.SendWithSteer(ctx, id, text, turn.steer)
	}
	if err != nil {
		return out, err
	}
	messages, err := a.store.ListModelMessages(ctx, id)
	if err != nil {
		return out, err
	}
	if messages == nil {
		messages = []llm.Message{}
	}
	entries, err := a.store.ListLog(ctx, id)
	if err != nil {
		return out, err
	}
	if entries == nil {
		entries = []sessionlog.Entry{}
	}
	return wire.SendMessageResponse{
		Content:     result.Content,
		Steps:       result.Steps,
		ToolCalls:   result.ToolCalls,
		Compactions: result.Compactions,
		Usage:       result.Usage,
		Messages:    messages,
		Entries:     entries,
	}, nil
}

// sendMessage is the legacy non-streaming endpoint. It keeps its complete JSON
// response contract and always runs the original non-streaming provider path,
// even when the model's streaming setting is enabled. Clients that want live
// output use POST /api/v1/sessions/{id}/messages/stream.
func (a *api) sendMessage(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in wire.SendMessageRequest
		if err := decodeJSON(r, &in); err != nil {
			writeFailure(w, err)
			return
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
			return
		}
		resp, err := a.runTurn(w, r, id, text, false, nil)
		if err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return failure.Wrap(failure.BadRequest, err, "invalid JSON request body")
	}
	return nil
}

func writeFailure(w http.ResponseWriter, err error) {
	writeError(w, statusForFailure(err), err)
}

func statusForFailure(err error) int {
	switch failure.CodeOf(err) {
	case failure.BadRequest, failure.Usage, failure.ConfigurationRequired:
		return http.StatusBadRequest
	case failure.NotFound:
		return http.StatusNotFound
	case failure.Unauthorized:
		return http.StatusUnauthorized
	case failure.Conflict:
		return http.StatusConflict
	case failure.Locked:
		return http.StatusLocked
	}
	return http.StatusInternalServerError
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, err)
}
