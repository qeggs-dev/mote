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
	"github.com/qeggs-dev/mote/internal/auth"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/llm/openai"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tools/files"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const defaultMaxSteps = 16

const defaultSystemPrompt = "You are mote, a small local coding agent running in a workspace directory. Use the provided tools to inspect and edit files inside that workspace. Read before editing, keep changes focused, and briefly report what you changed. Every tool call must include a non-empty, single-line `description` parameter stating the purpose of that call (max 500 characters); tool results begin with a Purpose line. Paths outside the workspace are not accessible."

type api struct {
	token        string
	store        *store.Store
	startedAt    time.Time
	shutdownCh   chan struct{}
	shutdownOnce sync.Once
	turnMu       sync.Mutex
	workdir      string
}

func newAPI(st *store.Store, token string, startedAt time.Time) *api {
	wd, err := os.Getwd()
	if err != nil {
		wd = "."
	}
	return newAPIWithWorkdir(st, token, startedAt, wd)
}

func newAPIWithWorkdir(st *store.Store, token string, startedAt time.Time, workdir string) *api {
	if abs, err := filepath.Abs(workdir); err == nil {
		workdir = abs
	}
	return &api{
		token:      token,
		store:      st,
		startedAt:  startedAt,
		shutdownCh: make(chan struct{}),
		workdir:    workdir,
	}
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
			if id, sub, ok := sessionPath(path); ok {
				a.routeSession(w, r, id, sub)
				return
			}
			writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", path))
		}
	})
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
	if sub != "messages" {
		writeError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", r.URL.Path))
		return
	}
	switch r.Method {
	case http.MethodGet:
		a.protect(a.listMessages(id)).ServeHTTP(w, r)
	case http.MethodPost:
		a.protect(a.sendMessage(id)).ServeHTTP(w, r)
	default:
		methodNotAllowed(w, "GET, POST")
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
		next.ServeHTTP(w, r)
	})
}

func (a *api) handleVersion(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, wire.VersionResponse{Version: version.App, Protocol: version.Current})
}

func (a *api) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, wire.StatusResponse{
		Status:        "ok",
		PID:           os.Getpid(),
		StartedAt:     a.startedAt.Format(time.RFC3339),
		Version:       version.App,
		Protocol:      version.Current,
		SchemaVersion: a.store.SchemaVersion(),
	})
}

func (a *api) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusAccepted, wire.ShutdownResponse{Status: "shutting_down"})
	a.requestShutdown()
}

type llmConfig struct {
	BaseURL string
	Model   string
	APIKey  string
}

func (a *api) readLLMConfig(ctx context.Context) (llmConfig, error) {
	base, _, err := a.store.GetSetting(ctx, store.SettingLLMBaseURL)
	if err != nil {
		return llmConfig{}, err
	}
	model, _, err := a.store.GetSetting(ctx, store.SettingLLMModel)
	if err != nil {
		return llmConfig{}, err
	}
	key, _, err := a.store.GetSetting(ctx, store.SettingLLMAPIKey)
	if err != nil {
		return llmConfig{}, err
	}
	return llmConfig{BaseURL: base, Model: model, APIKey: key}, nil
}

func (a *api) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.readLLMConfig(r.Context())
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wire.ConfigResponse{BaseURL: cfg.BaseURL, Model: cfg.Model, APIKeySet: cfg.APIKey != ""})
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
	if in.BaseURL == "" || in.Model == "" {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url and model are required"))
		return
	}
	if !validLLMBaseURL(in.BaseURL) {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url must be an http(s) URL with a host"))
		return
	}
	ctx := r.Context()
	if err := a.store.SetSetting(ctx, store.SettingLLMBaseURL, in.BaseURL); err != nil {
		writeFailure(w, err)
		return
	}
	if err := a.store.SetSetting(ctx, store.SettingLLMModel, in.Model); err != nil {
		writeFailure(w, err)
		return
	}
	if in.APIKey != "" {
		if err := a.store.SetSetting(ctx, store.SettingLLMAPIKey, in.APIKey); err != nil {
			writeFailure(w, err)
			return
		}
	}
	cfg, err := a.readLLMConfig(ctx)
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wire.ConfigResponse{BaseURL: cfg.BaseURL, Model: cfg.Model, APIKeySet: cfg.APIKey != ""})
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

func (a *api) buildAgent(ctx context.Context) (*agent.Agent, error) {
	cfg, err := a.readLLMConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, failure.New(failure.ConfigurationRequired, "LLM endpoint is not configured; set base_url and model through PUT /api/v1/config")
	}
	prov := openai.New(openai.Config{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model})
	registry := agent.NewRegistry(files.New(a.workdir).Tools()...)
	return agent.New(agent.Options{
		Provider:     prov,
		Store:        a.store,
		Tools:        registry,
		SystemPrompt: defaultSystemPrompt,
		MaxSteps:     defaultMaxSteps,
	})
}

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
		if _, err := a.store.GetSession(r.Context(), id); err != nil {
			writeFailure(w, err)
			return
		}
		a.turnMu.Lock()
		defer a.turnMu.Unlock()
		ctx := r.Context()
		ag, err := a.buildAgent(ctx)
		if err != nil {
			writeFailure(w, err)
			return
		}
		result, err := ag.Send(ctx, id, text)
		if err != nil {
			writeFailure(w, err)
			return
		}
		messages, err := a.store.ListModelMessages(ctx, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if messages == nil {
			messages = []llm.Message{}
		}
		entries, err := a.store.ListLog(ctx, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if entries == nil {
			entries = []sessionlog.Entry{}
		}
		writeJSON(w, http.StatusOK, wire.SendMessageResponse{
			Content:   result.Content,
			Steps:     result.Steps,
			ToolCalls: result.ToolCalls,
			Usage:     result.Usage,
			Messages:  messages,
			Entries:   entries,
		})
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
