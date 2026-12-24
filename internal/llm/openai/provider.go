// Package openai implements a non-streaming OpenAI-compatible chat
// completions provider.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

const (
	maxErrorBody  = 2048
	minimalSchema = `{"type":"object","properties":{}}`
)

// Config configures a Provider.
type Config struct {
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
	HTTPClient      *http.Client
}

// Provider calls an OpenAI-compatible /chat/completions endpoint.
type Provider struct {
	cfg    Config
	client *http.Client
}

var _ llm.Provider = (*Provider)(nil)

// New constructs a Provider. A nil HTTPClient uses http.DefaultClient.
func New(cfg Config) *Provider {
	client := cfg.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	return &Provider{cfg: cfg, client: client}
}

type wireMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
	Name             string         `json:"name,omitempty"`
}

type wireToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function wireFunctionCall `json:"function"`
}

type wireFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string           `json:"type"`
	Function wireToolFunction `json:"function"`
}

type wireToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type chatRequest struct {
	Model           string         `json:"model"`
	Messages        []wireMessage  `json:"messages"`
	Tools           []wireTool     `json:"tools,omitempty"`
	Stream          bool           `json:"stream"`
	StreamOptions   *streamOptions `json:"stream_options,omitempty"`
	MaxTokens       int            `json:"max_tokens,omitempty"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
}

// streamOptions asks OpenAI-compatible servers to include the final usage
// chunk. Servers that reject the field are retried once without it.
type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type promptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

// apiUsage captures usage fields from both DeepSeek (prompt_cache_hit_tokens)
// and OpenAI (prompt_tokens_details.cached_tokens) compatible providers.
type apiUsage struct {
	PromptTokens         int                  `json:"prompt_tokens"`
	CompletionTokens     int                  `json:"completion_tokens"`
	TotalTokens          int                  `json:"total_tokens"`
	PromptCacheHitTokens int                  `json:"prompt_cache_hit_tokens"`
	PromptTokensDetails  *promptTokensDetails `json:"prompt_tokens_details"`
}

func (u apiUsage) llmUsage() llm.Usage {
	out := llm.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
	out.CacheHitTokens = u.PromptCacheHitTokens
	if out.CacheHitTokens == 0 && u.PromptTokensDetails != nil {
		out.CacheHitTokens = u.PromptTokensDetails.CachedTokens
	}
	return out
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage apiUsage `json:"usage"`
}

// Chat sends one non-streaming chat completion request.
func (p *Provider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("openai: %w", err)
	}
	baseURL := strings.TrimSpace(p.cfg.BaseURL)
	if baseURL == "" {
		return llm.Response{}, fmt.Errorf("openai: base URL is required")
	}
	model := req.Model
	if model == "" {
		model = p.cfg.Model
	}
	if model == "" {
		return llm.Response{}, fmt.Errorf("openai: model is required")
	}

	payload := p.buildChatRequest(model, req, false)
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("openai: encode request: %w", err)
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("openai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}

	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("openai: request failed: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return llm.Response{}, p.statusError(httpResp)
	}

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("openai: read response: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("openai: %w", err)
	}
	var decoded chatResponse
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return llm.Response{}, fmt.Errorf("openai: decode response: %w", err)
	}
	if len(decoded.Choices) == 0 {
		return llm.Response{}, fmt.Errorf("openai: response has no choices")
	}
	chosen := decoded.Choices[0]
	msg := llm.Message{
		Role:      llm.RoleAssistant,
		Content:   chosen.Message.Content,
		Reasoning: chosen.Message.ReasoningContent,
	}
	if msg.Reasoning == "" {
		msg.Reasoning = chosen.Message.Reasoning
	}
	if len(chosen.Message.ToolCalls) > 0 {
		msg.ToolCalls = make([]llm.ToolCall, 0, len(chosen.Message.ToolCalls))
		for _, tc := range chosen.Message.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
		}
	}
	return llm.Response{
		Message:      msg,
		FinishReason: chosen.FinishReason,
		Usage:        decoded.Usage.llmUsage(),
	}, nil
}

// statusError formats a non-2xx response without ever exposing the API key.
func (p *Provider) statusError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody+1))
	truncated := len(body) > maxErrorBody
	if truncated {
		body = body[:maxErrorBody]
	}
	msg := strings.TrimSpace(strings.ToValidUTF8(string(body), ""))
	if p.cfg.APIKey != "" {
		msg = strings.ReplaceAll(msg, p.cfg.APIKey, "[REDACTED]")
	}
	if truncated {
		msg += "... (truncated)"
	}
	if msg == "" {
		s := http.StatusText(resp.StatusCode)
		if s != "" {
			msg = s
		} else {
			msg = "empty response body"
		}
	}
	return fmt.Errorf("openai: HTTP %d: %s", resp.StatusCode, msg)
}

// buildChatRequest converts a provider-neutral request into the OpenAI chat
// completions wire shape. The streaming path uses the same conversion with
// stream=true so non-streaming behavior is unchanged.
func (p *Provider) buildChatRequest(model string, req llm.Request, stream bool) chatRequest {
	payload := chatRequest{
		Model:           model,
		Messages:        make([]wireMessage, 0, len(req.Messages)),
		Stream:          stream,
		MaxTokens:       req.MaxOutputTokens,
		ReasoningEffort: strings.TrimSpace(p.cfg.ReasoningEffort),
	}
	for _, m := range req.Messages {
		wm := wireMessage{
			Role:       string(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			Name:       m.Name,
		}
		if req.SendReasoning && m.Role == llm.RoleAssistant && m.Reasoning != "" {
			wm.ReasoningContent = m.Reasoning
		}
		if len(m.ToolCalls) > 0 {
			wm.ToolCalls = make([]wireToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: wireFunctionCall{
						Name:      tc.Name,
						Arguments: tc.Arguments,
					},
				})
			}
		}
		payload.Messages = append(payload.Messages, wm)
	}
	if len(req.Tools) > 0 {
		payload.Tools = make([]wireTool, 0, len(req.Tools))
		for _, tool := range req.Tools {
			params := tool.Parameters
			if len(bytes.TrimSpace(params)) == 0 || string(bytes.TrimSpace(params)) == "null" {
				params = json.RawMessage(minimalSchema)
			}
			payload.Tools = append(payload.Tools, wireTool{
				Type: "function",
				Function: wireToolFunction{
					Name:        tool.Name,
					Description: tool.Description,
					Parameters:  params,
				},
			})
		}
	}

	return payload
}
