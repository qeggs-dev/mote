package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

type messagesResponse struct {
	Content      []responseContent `json:"content"`
	StopReason   string            `json:"stop_reason"`
	FinishReason string            `json:"finish_reason"`
	Usage        apiUsage          `json:"usage"`
}

type responseContent struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

func (r messagesResponse) llmResponse() (llm.Response, error) {
	if len(r.Content) == 0 {
		return llm.Response{}, errors.New("anthropic: response has no content")
	}
	var content, reasoning strings.Builder
	var calls []llm.ToolCall
	for _, block := range r.Content {
		switch block.Type {
		case "text":
			content.WriteString(block.Text)
		case "thinking", "reasoning":
			if block.Thinking != "" {
				reasoning.WriteString(block.Thinking)
			} else {
				reasoning.WriteString(block.Text)
			}
		case "tool_use":
			input, err := normalizeJSONObject(block.Input)
			if err != nil {
				return llm.Response{}, fmt.Errorf("anthropic: tool_use %q has invalid input: %w", block.Name, err)
			}
			calls = append(calls, llm.ToolCall{
				ID:        block.ID,
				Name:      block.Name,
				Arguments: string(input),
			})
		}
	}
	finish := r.StopReason
	if finish == "" {
		finish = r.FinishReason
	}
	return llm.Response{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Content:   content.String(),
			Reasoning: reasoning.String(),
			ToolCalls: calls,
		},
		FinishReason: finish,
		Usage:        r.Usage.llmUsage(),
	}, nil
}
