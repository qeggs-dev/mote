package clientweb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// Browser API (all same-origin, cookie-authenticated, JSON):
//
//	GET  /api/ui/status                       -> statusAPIResponse
//	GET  /api/ui/config                       -> wire.ConfigResponse (never includes the key)
//	PUT  /api/ui/config                       -> wire.ConfigResponse
//	POST /api/ui/config/models                -> wire.ModelListResponse (model discovery; key never returned)
//	GET  /api/ui/sessions                     -> {"sessions":[store.Session]}
//	POST /api/ui/sessions                     -> {"session":store.Session} (201)
//	GET  /api/ui/sessions/{id}/messages       -> wire.MessageListResponse
//	POST /api/ui/sessions/{id}/messages       -> wire.SendMessageResponse
//	POST /api/ui/sessions/{id}/messages/stream -> text/event-stream (wire.StreamEvent)
//	POST /api/ui/sessions/{id}/steer          -> wire.SteerResponse (202)
//	GET  /api/ui/sessions/{id}/approval       -> wire.ApprovalResponse
//	POST /api/ui/sessions/{id}/approval       -> wire.ApprovalDecisionResponse
//	GET  /api/ui/sessions/{id}/export         -> wire.SessionExport
//	PUT  /api/ui/security/password           -> wire.PasswordResponse
//	POST /api/ui/lock                         -> wire.LockResponse
//	POST /api/ui/unlock                       -> wire.UnlockResponse
//
// Every write (POST/PUT) must carry the custom header X-Mote-Web: 1. When the
// browser sends Origin or Sec-Fetch-Site they must also describe a same-origin
// request. All Host calls run server-side through the Host bearer token.
const (
	apiPrefix      = "/api/ui/"
	webWriteHeader = "X-Mote-Web"

	codeForbidden failure.Code = "FORBIDDEN"
)

type statusAPIResponse struct {
	Status        string `json:"status"`
	PID           int    `json:"pid"`
	StartedAt     string `json:"started_at"`
	Version       string `json:"version"`
	Protocol      string `json:"protocol"`
	SchemaVersion int    `json:"schema_version"`
	WebVersion    string `json:"web_version"`
	Locked        bool   `json:"locked"`
	Workspace     string `json:"workspace"`
	SandboxMode   string `json:"sandbox_mode"`
}

type sessionsAPIResponse struct {
	Sessions []store.Session `json:"sessions"`
}

type sessionAPIResponse struct {
	Session store.Session `json:"session"`
}

type createSessionAPIRequest struct {
	Title string `json:"title"`
}

type updateConfigAPIRequest struct {
	BaseURL            string  `json:"base_url"`
	Model              string  `json:"model"`
	APIKey             string  `json:"api_key"`
	Protocol           string  `json:"protocol"`
	ReasoningEffort    *string `json:"reasoning_effort"`
	SystemPrompt       *string `json:"system_prompt"`
	ContextLimitTokens *int    `json:"context_limit_tokens"`
	CompactAfterTokens *int    `json:"compact_after_tokens"`
	KeepRecentMessages *int    `json:"keep_recent_messages"`
	SendReasoning      *bool   `json:"send_reasoning"`
	Streaming          *bool   `json:"streaming"`
	CLILanguage        *string `json:"cli_language"`
	// ProviderName renames the active provider when set (multi-provider parity).
	ProviderName *string `json:"provider_name"`
}

type sendMessageAPIRequest struct {
	Text string `json:"text"`
}

func (h *webHandler) serveAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.EscapedPath(), apiPrefix)
	switch {
	case rest == "status":
		if r.Method != http.MethodGet {
			methodNotAllowedAPI(w, "GET")
			return
		}
		h.handleStatus(w, r)
	case rest == "config":
		switch r.Method {
		case http.MethodGet:
			h.handleGetConfig(w, r)
		case http.MethodPut:
			if !h.requireSameOriginWrite(w, r) {
				return
			}
			h.handleUpdateConfig(w, r)
		default:
			methodNotAllowedAPI(w, "GET, PUT")
		}
	case rest == "config/models":
		if r.Method != http.MethodPost {
			methodNotAllowedAPI(w, "POST")
			return
		}
		if !h.requireSameOriginWrite(w, r) {
			return
		}
		h.handleListModels(w, r)
	case rest == "providers":
		switch r.Method {
		case http.MethodGet:
			h.handleListProviders(w, r)
		case http.MethodPost:
			if !h.requireSameOriginWrite(w, r) {
				return
			}
			h.handleCreateProvider(w, r)
		default:
			methodNotAllowedAPI(w, "GET, POST")
		}
	case rest == "sessions":
		switch r.Method {
		case http.MethodGet:
			h.handleListSessions(w, r)
		case http.MethodPost:
			if !h.requireSameOriginWrite(w, r) {
				return
			}
			h.handleCreateSession(w, r)
		default:
			methodNotAllowedAPI(w, "GET, POST")
		}
	case rest == "security/password":
		if r.Method != http.MethodPut {
			methodNotAllowedAPI(w, "PUT")
			return
		}
		if !h.requireSameOriginWrite(w, r) {
			return
		}
		h.handleUpdatePassword(w, r)
	case rest == "lock":
		if r.Method != http.MethodPost {
			methodNotAllowedAPI(w, "POST")
			return
		}
		if !h.requireSameOriginWrite(w, r) {
			return
		}
		h.handleLock(w, r)
	case rest == "unlock":
		if r.Method != http.MethodPost {
			methodNotAllowedAPI(w, "POST")
			return
		}
		if !h.requireSameOriginWrite(w, r) {
			return
		}
		h.handleUnlock(w, r)
	default:
		if id, action, ok := providerResource(rest); ok {
			switch action {
			case "":
				switch r.Method {
				case http.MethodPut:
					if !h.requireSameOriginWrite(w, r) {
						return
					}
					h.handleUpdateProvider(w, r, id)
				case http.MethodDelete:
					if !h.requireSameOriginWrite(w, r) {
						return
					}
					h.handleDeleteProvider(w, r, id)
				default:
					methodNotAllowedAPI(w, "PUT, DELETE")
				}
			case "activate":
				if r.Method != http.MethodPost {
					methodNotAllowedAPI(w, "POST")
					return
				}
				if !h.requireSameOriginWrite(w, r) {
					return
				}
				h.handleActivateProvider(w, r, id)
			}
			return
		}
		if id, action, ok := sessionResource(rest); ok {
			switch action {
			case "messages":
				switch r.Method {
				case http.MethodGet:
					h.handleListMessages(w, r, id)
				case http.MethodPost:
					if !h.requireSameOriginWrite(w, r) {
						return
					}
					h.handleSendMessage(w, r, id)
				default:
					methodNotAllowedAPI(w, "GET, POST")
				}
				return
			case "messages/stream":
				if r.Method != http.MethodPost {
					methodNotAllowedAPI(w, "POST")
					return
				}
				if !h.requireSameOriginWrite(w, r) {
					return
				}
				h.handleSendMessageStream(w, r, id)
				return
			case "steer":
				if r.Method != http.MethodPost {
					methodNotAllowedAPI(w, "POST")
					return
				}
				if !h.requireSameOriginWrite(w, r) {
					return
				}
				h.handleSteerMessage(w, r, id)
				return
			case "approval":
				switch r.Method {
				case http.MethodGet:
					h.handleGetApproval(w, r, id)
				case http.MethodPost:
					if !h.requireSameOriginWrite(w, r) {
						return
					}
					h.handleDecideApproval(w, r, id)
				default:
					methodNotAllowedAPI(w, "GET, POST")
				}
				return
			case "export":
				if r.Method != http.MethodGet {
					methodNotAllowedAPI(w, "GET")
					return
				}
				h.handleExportSession(w, r, id)
				return
			}
		}
		writeAPIError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such WebUI API endpoint"))
	}
}

// sessionResource parses the escaped path segment after /api/ui/ as
// sessions/{id}/{action} and returns the decoded session id and action.
func sessionResource(escaped string) (string, string, bool) {
	rest, found := strings.CutPrefix(escaped, "sessions/")
	if !found {
		return "", "", false
	}
	idPart, tail, hasTail := strings.Cut(rest, "/")
	if idPart == "" || !hasTail || tail == "" {
		return "", "", false
	}
	// The streaming action is the only two-segment action.
	if strings.Contains(tail, "/") && tail != "messages/stream" {
		return "", "", false
	}
	id, err := url.PathUnescape(idPart)
	if err != nil || id == "" {
		return "", "", false
	}
	return id, tail, true
}

// requireSameOriginWrite enforces the CSRF boundary for browser writes. The
// SameSite=Strict cookie alone is not trusted: a custom header is mandatory and
// browser-supplied origin metadata must agree when present.
func (h *webHandler) requireSameOriginWrite(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(webWriteHeader) != "1" {
		writeAPIError(w, http.StatusForbidden, failure.New(codeForbidden, "write request must carry %s: 1", webWriteHeader))
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, requestScheme(r)) || !strings.EqualFold(u.Host, r.Host) {
			writeAPIError(w, http.StatusForbidden, failure.New(codeForbidden, "cross-origin write rejected"))
			return false
		}
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeAPIError(w, http.StatusForbidden, failure.New(codeForbidden, "cross-site write rejected"))
		return false
	}
	return true
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func methodNotAllowedAPI(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeAPIError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed; use %s", allow))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, err)
}

// safeError strips Host bearer material from errors relayed to the browser.
func (h *webHandler) safeError(err error) *failure.Error {
	e := failure.As(err)
	return &failure.Error{Code: e.Code, Message: h.redact(e.Message)}
}

func (h *webHandler) writeHostError(w http.ResponseWriter, err error) {
	writeAPIError(w, statusForHostError(err), h.safeError(err))
}

func statusForHostError(err error) int {
	switch failure.CodeOf(err) {
	case failure.BadRequest, failure.Usage, failure.ConfigurationRequired:
		return http.StatusBadRequest
	case failure.Unauthorized:
		return http.StatusUnauthorized
	case failure.NotFound:
		return http.StatusNotFound
	case failure.MethodNotAllowed:
		return http.StatusMethodNotAllowed
	case failure.Conflict:
		return http.StatusConflict
	case failure.Locked:
		return http.StatusLocked
	case codeModelListTimeout:
		return http.StatusGatewayTimeout
	case codeModelListFailed, codeModelListEmpty:
		return http.StatusBadGateway
	default:
		return http.StatusBadGateway
	}
}

// decodeAPIBody reads one JSON document into dst. An empty body is accepted and
// leaves dst untouched; malformed or oversized bodies become a 400 response.
func decodeAPIBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
		return false
	}
	return true
}

func (h *webHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	st, err := h.api.Status(ctx)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, statusAPIResponse{
		Status:        st.Status,
		PID:           st.PID,
		StartedAt:     st.StartedAt,
		Version:       st.Version,
		Protocol:      st.Protocol.String(),
		SchemaVersion: st.SchemaVersion,
		WebVersion:    version.App,
		Locked:        st.Locked,
		Workspace:     st.Workspace,
		SandboxMode:   st.SandboxMode,
	})
}

func (h *webHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cfg, err := h.api.GetConfig(ctx)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *webHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var in updateConfigAPIRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cfg, err := h.api.UpdateConfig(ctx, wire.ConfigUpdateRequest{
		BaseURL:            in.BaseURL,
		Model:              in.Model,
		APIKey:             in.APIKey,
		Protocol:           in.Protocol,
		ReasoningEffort:    in.ReasoningEffort,
		SystemPrompt:       in.SystemPrompt,
		ContextLimitTokens: in.ContextLimitTokens,
		CompactAfterTokens: in.CompactAfterTokens,
		KeepRecentMessages: in.KeepRecentMessages,
		SendReasoning:      in.SendReasoning,
		Streaming:          in.Streaming,
		CLILanguage:        in.CLILanguage,
		ProviderName:       in.ProviderName,
	})
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *webHandler) handleListSessions(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	sessions, err := h.api.ListSessions(ctx)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if sessions == nil {
		sessions = []store.Session{}
	}
	writeJSON(w, http.StatusOK, sessionsAPIResponse{Sessions: sessions})
}

func (h *webHandler) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var in createSessionAPIRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	sess, err := h.api.CreateSession(ctx, strings.TrimSpace(in.Title))
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sessionAPIResponse{Session: sess})
}

func (h *webHandler) handleListMessages(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	resp, err := h.api.ListMessages(ctx, id)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if resp.Messages == nil {
		resp.Messages = []llm.Message{}
	}
	if resp.Entries == nil {
		resp.Entries = []sessionlog.Entry{}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *webHandler) handleSendMessage(w http.ResponseWriter, r *http.Request, id string) {
	var in sendMessageAPIRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
		return
	}
	// A turn may run many model/tool steps; the browser fetch waits for it.
	resp, err := h.api.SendMessage(r.Context(), id, text)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if resp.Messages == nil {
		resp.Messages = []llm.Message{}
	}
	if resp.Entries == nil {
		resp.Entries = []sessionlog.Entry{}
	}
	writeJSON(w, http.StatusOK, resp)
}
