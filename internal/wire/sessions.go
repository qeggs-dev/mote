package wire

import (
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
)

// ConfigResponse is the redacted GET /api/v1/config body.
type ConfigResponse struct {
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	APIKeySet bool   `json:"api_key_set"`
}

// ConfigUpdateRequest is the PUT /api/v1/config body. An empty APIKey keeps
// the existing key so callers can change the endpoint or model without
// resending a secret.
type ConfigUpdateRequest struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"api_key,omitempty"`
}

// SessionListResponse is the GET /api/v1/sessions body.
type SessionListResponse struct {
	Sessions []store.Session `json:"sessions"`
}

// CreateSessionRequest is the optional POST /api/v1/sessions body.
type CreateSessionRequest struct {
	Title string `json:"title,omitempty"`
}

// SessionResponse is returned when a session is created.
type SessionResponse struct {
	Session store.Session `json:"session"`
}

// MessageListResponse is the GET /api/v1/sessions/{id}/messages body.
type MessageListResponse struct {
	Session store.Session `json:"session"`
	// Messages is the model-visible context projection of the log: only
	// user, assistant (without reasoning) and tool messages.
	Messages []llm.Message `json:"messages"`
	// Entries is the complete append-only session log (including reasoning,
	// tool/call audit lines, and tool results) for UI/history display.
	Entries []sessionlog.Entry `json:"entries"`
}

// SendMessageRequest is the POST /api/v1/sessions/{id}/messages body.
type SendMessageRequest struct {
	Text string `json:"text"`
}

// SendMessageResponse is returned after an agent turn completes. Messages is
// the model-visible context; Entries is the full append-only session log for
// UI redraw.
type SendMessageResponse struct {
	Content   string             `json:"content"`
	Steps     int                `json:"steps"`
	ToolCalls int                `json:"tool_calls"`
	Usage     llm.Usage          `json:"usage"`
	Messages  []llm.Message      `json:"messages"`
	Entries   []sessionlog.Entry `json:"entries"`
}
