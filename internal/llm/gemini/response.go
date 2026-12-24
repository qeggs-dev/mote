package gemini

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

type generateContentResponse struct {
	Candidates    []responseCandidate `json:"candidates"`
	UsageMetadata apiUsageMetadata    `json:"usageMetadata"`
}

type responseCandidate struct {
	Content      *responseContent `json:"content"`
	FinishReason string           `json:"finishReason"`
}

type responseContent struct {
	Role  string         `json:"role"`
	Parts []responsePart `json:"parts"`
}

type responsePart struct {
	Text         string                `json:"text"`
	Thought      bool                  `json:"thought"`
	FunctionCall *responseFunctionCall `json:"functionCall"`
}

type responseFunctionCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

func (r generateContentResponse) llmResponse() (llm.Response, error) {
	if len(r.Candidates) == 0 {
		return llm.Response{}, errors.New("gemini: response has no candidates")
	}
	candidate := r.Candidates[0]
	if candidate.Content == nil || len(candidate.Content.Parts) == 0 {
		return llm.Response{}, errors.New("gemini: response candidate has no content")
	}

	var content, reasoning strings.Builder
	var calls []llm.ToolCall
	for _, part := range candidate.Content.Parts {
		if part.Text != "" {
			if part.Thought {
				reasoning.WriteString(part.Text)
			} else {
				content.WriteString(part.Text)
			}
		}
		if part.FunctionCall != nil {
			args, err := normalizeJSONObject(part.FunctionCall.Args)
			if err != nil {
				return llm.Response{}, fmt.Errorf("gemini: functionCall %q has invalid args: %w", part.FunctionCall.Name, err)
			}
			calls = append(calls, llm.ToolCall{
				ID:        fmt.Sprintf("gemini_call_%d", len(calls)+1),
				Name:      part.FunctionCall.Name,
				Arguments: string(args),
			})
		}
	}

	return llm.Response{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Content:   content.String(),
			Reasoning: reasoning.String(),
			ToolCalls: calls,
		},
		FinishReason: candidate.FinishReason,
		Usage:        r.UsageMetadata.llmUsage(),
	}, nil
}
