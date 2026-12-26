package wire

import (
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
)

// ConfigResponse is the redacted GET /api/v1/config body.
type ConfigResponse struct {
	BaseURL            string `json:"base_url"`
	Model              string `json:"model"`
	APIKeySet          bool   `json:"api_key_set"`
	Protocol           string `json:"protocol"`
	ReasoningEffort    string `json:"reasoning_effort"`
	SystemPrompt       string `json:"system_prompt"`
	ContextLimitTokens int    `json:"context_limit_tokens"`
	CompactAfterTokens int    `json:"compact_after_tokens"`
	KeepRecentMessages int    `json:"keep_recent_messages"`
	SendReasoning      bool   `json:"send_reasoning"`
	Streaming          bool   `json:"streaming"`
	PasswordSet        bool   `json:"password_set"`
	// CLILanguage is the Host-wide default locale for the CLI client (one of
	// zh-CN, zh-TW, en, ja, ko, es, fr, de, it, pt-BR, ru, vi; default en).
	CLILanguage string `json:"cli_language"`
	// Providers is the full redacted provider list and ActiveProviderID names
	// the profile supplying the legacy top-level LLM fields above.
	Providers        []LLMProvider `json:"providers,omitempty"`
	ActiveProviderID string        `json:"active_provider_id,omitempty"`
}

// ConfigUpdateRequest updates model, prompt, reasoning and per-model context
// settings. Pointer fields are optional: omitting one (or sending JSON null)
// preserves the target model's existing value, so older clients cannot clear
// them accidentally.
type ConfigUpdateRequest struct {
	BaseURL            string  `json:"base_url"`
	Model              string  `json:"model"`
	APIKey             string  `json:"api_key,omitempty"`
	Protocol           string  `json:"protocol,omitempty"`
	ReasoningEffort    *string `json:"reasoning_effort,omitempty"`
	SystemPrompt       *string `json:"system_prompt,omitempty"`
	ContextLimitTokens *int    `json:"context_limit_tokens,omitempty"`
	CompactAfterTokens *int    `json:"compact_after_tokens,omitempty"`
	KeepRecentMessages *int    `json:"keep_recent_messages,omitempty"`
	SendReasoning      *bool   `json:"send_reasoning,omitempty"`
	Streaming          *bool   `json:"streaming,omitempty"`
	// CLILanguage is optional: nil/omitted keeps the current global value, so
	// older clients cannot overwrite it. A non-nil value is validated and
	// case-normalized to the canonical locale code.
	CLILanguage *string `json:"cli_language,omitempty"`
	// ProviderName renames the active provider when set.
	ProviderName *string `json:"provider_name,omitempty"`
}

// ModelListRequest is the POST /api/v1/config/models body. The Host fetches the
// provider's model catalog from BaseURL using Protocol and APIKey. An empty
// APIKey asks the Host to reuse the saved key, but only when BaseURL and
// Protocol match the saved configuration; the saved key is never returned.
type ModelListRequest struct {
	BaseURL  string `json:"base_url"`
	Protocol string `json:"protocol,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
}

// ModelListResponse is the GET-able model catalog result: sorted, unique model
// ids only. It never contains an API key or other credential material.
type ModelListResponse struct {
	Models []string `json:"models"`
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
	Content     string             `json:"content"`
	Steps       int                `json:"steps"`
	ToolCalls   int                `json:"tool_calls"`
	Compactions int                `json:"compactions,omitempty"`
	Usage       llm.Usage          `json:"usage"`
	Messages    []llm.Message      `json:"messages"`
	Entries     []sessionlog.Entry `json:"entries"`
}

// SteerRequest injects a user message into an in-flight turn at the next step
// boundary. SteerResponse is returned with 202 Accepted.
type SteerRequest struct {
	Text string `json:"text"`
}

// SteerResponse confirms that a steer message was queued for the active turn.
type SteerResponse struct {
	Accepted bool `json:"accepted"`
}

// SessionExport is the downloadable JSON document for one session log.
type SessionExport struct {
	Format     string             `json:"format"`
	Version    int                `json:"version"`
	ExportedAt string             `json:"exported_at"`
	Session    store.Session      `json:"session"`
	Entries    []sessionlog.Entry `json:"entries"`
}

// LockResponse is returned by POST /api/v1/lock and POST /api/v1/unlock.
type LockResponse struct {
	Locked bool `json:"locked"`
}

// UnlockRequest carries the password that decrypts the locked database.
type UnlockRequest struct {
	Password string `json:"password"`
}

// UnlockResponse is the successful POST /api/v1/unlock body.
type UnlockResponse struct {
	Locked bool `json:"locked"`
}

// PasswordUpdateRequest sets, changes or removes the Host password. A non-empty
// NewPassword enables database encryption for subsequent locks/shutdowns; an
// empty NewPassword removes the password. CurrentPassword is required whenever
// a password is already set.
type PasswordUpdateRequest struct {
	CurrentPassword string `json:"current_password,omitempty"`
	NewPassword     string `json:"new_password"`
}

// PasswordResponse is returned after a password update.
type PasswordResponse struct {
	PasswordSet bool `json:"password_set"`
}
