package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

const (
	defaultMaxTokens = 8192
	thinkingHeadroom = 4096
	minimalSchema    = `{"type":"object","properties":{}}`
)

type messagesRequest struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	System    string          `json:"system,omitempty"`
	Messages  []wireMessage   `json:"messages"`
	Tools     []wireTool      `json:"tools,omitempty"`
	Thinking  *thinkingConfig `json:"thinking,omitempty"`
	// Stream asks the Messages API for an SSE event stream. It is omitted for
	// non-streaming requests so the existing request body is unchanged.
	Stream bool `json:"stream,omitempty"`
}

type wireMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

type wireTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type wireToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type wireToolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
}

type wireTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type thinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

func buildMessagesRequest(model, effort string, req llm.Request) (messagesRequest, error) {
	out := messagesRequest{
		Model:     model,
		MaxTokens: req.MaxOutputTokens,
		Messages:  make([]wireMessage, 0, len(req.Messages)),
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = defaultMaxTokens
	}
	if budget := thinkingBudget(effort); budget > 0 {
		out.Thinking = &thinkingConfig{Type: "enabled", BudgetTokens: budget}
		if minimum := budget + thinkingHeadroom; out.MaxTokens < minimum {
			out.MaxTokens = minimum
		}
	}

	var systemTexts []string
	for _, message := range req.Messages {
		switch message.Role {
		case llm.RoleSystem:
			if message.Content != "" {
				systemTexts = append(systemTexts, message.Content)
			}
		case llm.RoleUser:
			if message.Content != "" {
				appendContent(&out.Messages, "user", wireTextBlock{Type: "text", Text: message.Content})
			}
		case llm.RoleAssistant:
			// Anthropic extended-thinking blocks require their original signature
			// for replay; mote does not persist signatures. When reasoning replay
			// is explicitly enabled, send the prior reasoning as a plain assistant
			// text block so the Messages API remains valid everywhere.
			if req.SendReasoning && message.Reasoning != "" {
				appendContent(&out.Messages, "assistant", wireTextBlock{Type: "text", Text: message.Reasoning})
			}
			if message.Content != "" {
				appendContent(&out.Messages, "assistant", wireTextBlock{Type: "text", Text: message.Content})
			}
			for _, call := range message.ToolCalls {
				input, err := normalizeArguments(call.Arguments)
				if err != nil {
					return messagesRequest{}, fmt.Errorf("anthropic: tool call %q: %w", call.Name, err)
				}
				appendContent(&out.Messages, "assistant", wireToolUseBlock{
					Type:  "tool_use",
					ID:    call.ID,
					Name:  call.Name,
					Input: input,
				})
			}
		case llm.RoleTool:
			appendContent(&out.Messages, "user", wireToolResultBlock{
				Type:      "tool_result",
				ToolUseID: message.ToolCallID,
				Content:   message.Content,
			})
		default:
			return messagesRequest{}, fmt.Errorf("anthropic: unsupported message role %q", message.Role)
		}
	}
	out.System = strings.Join(systemTexts, "\n\n")

	if len(req.Tools) > 0 {
		out.Tools = make([]wireTool, 0, len(req.Tools))
		for _, spec := range req.Tools {
			out.Tools = append(out.Tools, wireTool{
				Name:        spec.Name,
				Description: spec.Description,
				InputSchema: normalizeSchema(spec.Parameters),
			})
		}
	}
	return out, nil
}

// appendContent adds blocks to the trailing message when the role matches,
// merging consecutive same-role messages as required by the Messages API.
func appendContent(messages *[]wireMessage, role string, blocks ...any) {
	if len(blocks) == 0 {
		return
	}
	ms := *messages
	if n := len(ms); n > 0 && ms[n-1].Role == role {
		ms[n-1].Content = append(ms[n-1].Content, blocks...)
		return
	}
	*messages = append(ms, wireMessage{Role: role, Content: blocks})
}

func normalizeSchema(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(minimalSchema)
	}
	return trimmed
}

func normalizeArguments(arguments string) (json.RawMessage, error) {
	return normalizeJSONObject([]byte(arguments))
}

// normalizeJSONObject accepts empty or null arguments as an empty object and
// returns compact JSON for real objects. Arrays and scalars are rejected.
func normalizeJSONObject(raw []byte) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage("{}"), nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return nil, fmt.Errorf("must be a JSON object: %w", err)
	}
	if object == nil {
		return json.RawMessage("{}"), nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, fmt.Errorf("invalid JSON object: %w", err)
	}
	return json.RawMessage(compact.Bytes()), nil
}

func thinkingBudget(effort string) int {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		return 1024
	case "medium":
		return 4096
	case "high":
		return 8192
	default:
		return 0
	}
}
