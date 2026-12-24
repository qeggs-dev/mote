package gemini

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

const minimalSchema = `{"type":"object","properties":{}}`

type generateContentRequest struct {
	Contents          []wireContent          `json:"contents"`
	SystemInstruction *wireSystemInstruction `json:"systemInstruction,omitempty"`
	Tools             []wireTool             `json:"tools,omitempty"`
	GenerationConfig  *wireGenerationConfig  `json:"generationConfig,omitempty"`
}

type wireContent struct {
	Role  string `json:"role"`
	Parts []any  `json:"parts"`
}

type wireTextPart struct {
	Text    string `json:"text"`
	Thought bool   `json:"thought,omitempty"`
}

type wireFunctionCallPart struct {
	FunctionCall wireFunctionCall `json:"functionCall"`
}

type wireFunctionCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

type wireFunctionResponsePart struct {
	FunctionResponse wireFunctionResponse `json:"functionResponse"`
}

type wireFunctionResponse struct {
	Name     string                      `json:"name"`
	Response wireFunctionResponseContent `json:"response"`
}

type wireFunctionResponseContent struct {
	Content string `json:"content"`
}

type wireSystemInstruction struct {
	Parts []wireTextPart `json:"parts"`
}

type wireTool struct {
	FunctionDeclarations []wireFunctionDeclaration `json:"functionDeclarations"`
}

type wireFunctionDeclaration struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type wireGenerationConfig struct {
	MaxOutputTokens int                 `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *wireThinkingConfig `json:"thinkingConfig,omitempty"`
}

type wireThinkingConfig struct {
	ThinkingBudget  int  `json:"thinkingBudget"`
	IncludeThoughts bool `json:"includeThoughts"`
}

func buildGenerateContentRequest(effort string, req llm.Request) (generateContentRequest, error) {
	out := generateContentRequest{
		Contents: make([]wireContent, 0, len(req.Messages)),
	}

	// Consecutive same-role contents are combined by appending parts. This
	// preserves message order while keeping the alternating user/model shape,
	// including multiple parallel function responses in one user turn.
	addParts := func(role string, parts ...any) {
		if len(parts) == 0 {
			return
		}
		if n := len(out.Contents); n > 0 && out.Contents[n-1].Role == role {
			out.Contents[n-1].Parts = append(out.Contents[n-1].Parts, parts...)
			return
		}
		out.Contents = append(out.Contents, wireContent{Role: role, Parts: parts})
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
				addParts("user", wireTextPart{Text: message.Content})
			}
		case llm.RoleAssistant:
			var parts []any
			if req.SendReasoning && message.Reasoning != "" {
				parts = append(parts, wireTextPart{Text: message.Reasoning, Thought: true})
			}
			if message.Content != "" {
				parts = append(parts, wireTextPart{Text: message.Content})
			}
			for _, call := range message.ToolCalls {
				args, err := normalizeArguments(call.Arguments)
				if err != nil {
					return generateContentRequest{}, fmt.Errorf("gemini: tool call %q: %w", call.Name, err)
				}
				parts = append(parts, wireFunctionCallPart{FunctionCall: wireFunctionCall{
					Name: call.Name,
					Args: args,
				}})
			}
			addParts("model", parts...)
		case llm.RoleTool:
			name := message.Name
			if name == "" {
				name = message.ToolCallID
			}
			addParts("user", wireFunctionResponsePart{FunctionResponse: wireFunctionResponse{
				Name: name,
				Response: wireFunctionResponseContent{
					Content: message.Content,
				},
			}})
		default:
			return generateContentRequest{}, fmt.Errorf("gemini: unsupported message role %q", message.Role)
		}
	}

	if len(systemTexts) > 0 {
		out.SystemInstruction = &wireSystemInstruction{
			Parts: []wireTextPart{{Text: strings.Join(systemTexts, "\n\n")}},
		}
	}

	if len(req.Tools) > 0 {
		declarations := make([]wireFunctionDeclaration, 0, len(req.Tools))
		for _, spec := range req.Tools {
			declarations = append(declarations, wireFunctionDeclaration{
				Name:        spec.Name,
				Description: spec.Description,
				Parameters:  normalizeSchema(spec.Parameters),
			})
		}
		out.Tools = []wireTool{{FunctionDeclarations: declarations}}
	}

	var generationConfig wireGenerationConfig
	hasGenerationConfig := false
	if req.MaxOutputTokens > 0 {
		generationConfig.MaxOutputTokens = req.MaxOutputTokens
		hasGenerationConfig = true
	}
	if budget := thinkingBudget(effort); budget > 0 {
		generationConfig.ThinkingConfig = &wireThinkingConfig{
			ThinkingBudget:  budget,
			IncludeThoughts: true,
		}
		hasGenerationConfig = true
	}
	if hasGenerationConfig {
		out.GenerationConfig = &generationConfig
	}
	return out, nil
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
		return 16384
	default:
		return 0
	}
}
