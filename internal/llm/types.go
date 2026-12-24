// Package llm defines the provider-neutral chat model used by mote agents.
package llm

import (
	"context"
	"encoding/json"
)

// Role is a chat message role.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall is one function call requested by the model. Arguments stays as
// the JSON text emitted by the provider so callers can validate it.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

// Message is one provider-neutral chat message. Reasoning carries a model's
// chain-of-thought response text; it is persisted in the session log but never
// projected into the next model-visible context.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content,omitempty"`
	Reasoning  string     `json:"reasoning,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolSpec describes a function the model may call. Parameters is a JSON
// Schema object, for example {"type":"object","properties":{}}.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// Usage reports token counts for one provider call.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	// CacheHitTokens is the part of PromptTokens served from the provider's prompt cache.
	// It is omitted by providers that do not report cache accounting.
	CacheHitTokens int `json:"cache_hit_tokens,omitempty"`
}

// Request is one chat completion request.
type Request struct {
	Model           string     `json:"model,omitempty"`
	Messages        []Message  `json:"messages"`
	Tools           []ToolSpec `json:"tools,omitempty"`
	MaxOutputTokens int        `json:"max_output_tokens,omitempty"`
	// SendReasoning opts in to replaying prior assistant Reasoning in the
	// provider-native form. The zero value (false) keeps reasoning out of
	// outbound requests for every provider.
	SendReasoning bool `json:"-"`
}

// Response is the assistant message produced by one provider call.
type Response struct {
	Message      Message `json:"message"`
	FinishReason string  `json:"finish_reason,omitempty"`
	Usage        Usage   `json:"usage"`
}

// Provider is a non-streaming chat completion backend.
type Provider interface {
	Chat(ctx context.Context, req Request) (Response, error)
}

// HasToolCalls reports whether the message requests one or more tools.
func (m Message) HasToolCalls() bool { return len(m.ToolCalls) > 0 }
