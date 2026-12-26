package wire

// LLMProvider is the redacted view of one configured provider profile.
// API keys are never serialized back; APIKeySet only reports whether one exists.
type LLMProvider struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKeySet       bool   `json:"api_key_set"`
	ReasoningEffort string `json:"reasoning_effort"`
	Active          bool   `json:"active"`
}

// ProviderRequest is the create/update payload for a provider profile. On
// update an empty APIKey preserves the stored key unless ClearAPIKey is true.
// Activate asks the Host to make the created provider active; it is ignored
// on update (use the activate endpoint).
type ProviderRequest struct {
	Name            string `json:"name"`
	Protocol        string `json:"protocol"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	APIKey          string `json:"api_key,omitempty"`
	ClearAPIKey     bool   `json:"clear_api_key,omitempty"`
	ReasoningEffort string `json:"reasoning_effort"`
	Activate        bool   `json:"activate,omitempty"`
}

// ProviderListResponse is returned by GET /api/v1/providers and provider deletion.
type ProviderListResponse struct {
	Providers        []LLMProvider `json:"providers"`
	ActiveProviderID string        `json:"active_provider_id"`
}

// ProviderResponse is returned by create/update/activate provider endpoints.
type ProviderResponse struct {
	Provider         LLMProvider   `json:"provider"`
	Providers        []LLMProvider `json:"providers"`
	ActiveProviderID string        `json:"active_provider_id"`
}
