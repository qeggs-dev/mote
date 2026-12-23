package store

// Session is one persisted conversation.
type Session struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Session settings keys used by the Host (plain text by design, like all mote data).
const (
	SettingLLMBaseURL = "llm.base_url"
	SettingLLMModel   = "llm.model"
	SettingLLMAPIKey  = "llm.api_key"
)
