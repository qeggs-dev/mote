package store

// Session is one persisted conversation.
type Session struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Session settings keys used by the Host. When a Host password is set the
// whole database file is encrypted at rest while locked; otherwise all data is
// plain text by design.
const (
	SettingLLMBaseURL           = "llm.base_url"
	SettingLLMModel             = "llm.model"
	SettingLLMAPIKey            = "llm.api_key"
	SettingLLMProtocol          = "llm.protocol"
	SettingLLMReasoningEffort   = "llm.reasoning_effort"
	SettingSystemPrompt         = "system.prompt"
	SettingModelContextProfiles = "llm.model_context_profiles"
	SettingPasswordSet          = "security.password_set"
	// SettingWorkspaceSandbox stores the persisted workspace sandbox choice
	// (JSON: {"mode":"workspace","root":"..."} or {"mode":"none"}).
	SettingWorkspaceSandbox = "workspace.sandbox"
)
