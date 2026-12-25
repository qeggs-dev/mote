package anthropic

import "testing"

func TestModelsEndpointSharesMessagesBaseURLRules(t *testing.T) {
	for _, tc := range []struct {
		base         string
		wantMessages string
		wantModels   string
	}{
		{"https://api.example.test", "https://api.example.test/v1/messages", "https://api.example.test/v1/models"},
		{"https://api.example.test/v1", "https://api.example.test/v1/messages", "https://api.example.test/v1/models"},
		{"https://api.example.test/v1/messages", "https://api.example.test/v1/messages", "https://api.example.test/v1/models"},
		{"https://api.example.test/v1/models", "https://api.example.test/v1/messages", "https://api.example.test/v1/models"},
		{"http://proxy.local:8080/anthropic", "http://proxy.local:8080/anthropic/v1/messages", "http://proxy.local:8080/anthropic/v1/models"},
	} {
		if got := messagesEndpoint(tc.base); got != tc.wantMessages {
			t.Errorf("messagesEndpoint(%q) = %q, want %q", tc.base, got, tc.wantMessages)
		}
		if got := modelsEndpoint(tc.base); got != tc.wantModels {
			t.Errorf("modelsEndpoint(%q) = %q, want %q", tc.base, got, tc.wantModels)
		}
	}
}
