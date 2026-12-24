package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sse"
)

// streamChunk is one parsed `data:` JSON frame of an OpenAI-compatible SSE
// chat completion stream. FinishReason is a pointer so null and an absent field
// are both distinguishable from a real finish reason.
type streamChunk struct {
	Choices []struct {
		Delta struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *apiUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

type streamCallAccumulator struct {
	id   string
	name string
	args strings.Builder
}

// ChatStream sends a streaming chat completion request and reports reasoning,
// text and tool-call argument deltas. The returned Response is assembled from
// the same fields as Chat, including usage from the final usage chunk.
func (p *Provider) ChatStream(ctx context.Context, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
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
	payload := p.buildChatRequest(model, req, true)
	payload.StreamOptions = &streamOptions{IncludeUsage: true}
	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"

	httpResp, err := p.doStreamRequest(ctx, endpoint, payload)
	if err != nil {
		return llm.Response{}, err
	}
	// Some OpenAI-compatible servers reject the optional stream_options field.
	// Retry once without it only when the server's error names that field.
	if httpResp.StatusCode == http.StatusBadRequest && payload.StreamOptions != nil {
		body, _ := io.ReadAll(io.LimitReader(httpResp.Body, maxErrorBody+1))
		_ = httpResp.Body.Close()
		if strings.Contains(strings.ToLower(string(body)), "stream_options") {
			payload.StreamOptions = nil
			httpResp, err = p.doStreamRequest(ctx, endpoint, payload)
			if err != nil {
				return llm.Response{}, err
			}
		} else {
			return llm.Response{}, streamStatusError(httpResp.StatusCode, body, p.cfg.APIKey)
		}
	}
	defer httpResp.Body.Close()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return llm.Response{}, p.statusError(httpResp)
	}

	// Some OpenAI-compatible servers ignore \"stream\": true and answer with a
	// single application/json chat completion. Handle that response shape too
	// so streaming degrades safely instead of failing SSE parsing.
	if strings.Contains(strings.ToLower(httpResp.Header.Get("Content-Type")), "json") {
		body, readErr := io.ReadAll(httpResp.Body)
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
			}
			return llm.Response{}, fmt.Errorf("openai: read response: %w", readErr)
		}
		var decoded chatResponse
		if err := json.Unmarshal(body, &decoded); err != nil {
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
		for _, tc := range chosen.Message.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments})
		}
		return llm.Response{Message: msg, FinishReason: chosen.FinishReason, Usage: decoded.Usage.llmUsage()}, nil
	}

	reader := sse.NewReader(httpResp.Body)
	var content, reasoning strings.Builder
	calls := map[int]*streamCallAccumulator{}
	finishReason := ""
	var usage llm.Usage
	sawDone := false
	sawData := false

	emitEvent := func(ev llm.StreamEvent) error {
		if emit == nil {
			return nil
		}
		return emit(ev)
	}

	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
		}
		ev, readErr := reader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
			}
			return llm.Response{}, fmt.Errorf("openai: read stream: %w", readErr)
		}
		if ev.Name == "error" {
			return llm.Response{}, fmt.Errorf("openai: stream error: %s", redactOpenAI(strings.TrimSpace(ev.Data), p.cfg.APIKey))
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			sawDone = true
			break
		}
		sawData = true
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return llm.Response{}, fmt.Errorf("openai: decode stream chunk: %w", err)
		}
		if chunk.Error != nil {
			msg := strings.TrimSpace(chunk.Error.Message)
			if msg == "" {
				msg = "provider returned an error frame"
			}
			return llm.Response{}, fmt.Errorf("openai: stream error: %s", redactOpenAI(msg, p.cfg.APIKey))
		}
		if chunk.Usage != nil {
			usage = chunk.Usage.llmUsage()
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if choice.FinishReason != nil && strings.TrimSpace(*choice.FinishReason) != "" {
			finishReason = strings.TrimSpace(*choice.FinishReason)
		}
		delta := choice.Delta
		if delta.ReasoningContent != "" || delta.Reasoning != "" {
			fragment := delta.ReasoningContent
			if fragment == "" {
				fragment = delta.Reasoning
			}
			reasoning.WriteString(fragment)
			if err := emitEvent(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: fragment}); err != nil {
				return llm.Response{}, fmt.Errorf("openai: emit stream event: %w", err)
			}
		}
		if delta.Content != "" {
			content.WriteString(delta.Content)
			if err := emitEvent(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: delta.Content}); err != nil {
				return llm.Response{}, fmt.Errorf("openai: emit stream event: %w", err)
			}
		}
		for _, tc := range delta.ToolCalls {
			acc := calls[tc.Index]
			if acc == nil {
				acc = &streamCallAccumulator{}
				calls[tc.Index] = acc
			}
			if tc.ID != "" && acc.id == "" {
				acc.id = tc.ID
			}
			if tc.Function.Name != "" && acc.name == "" {
				acc.name = tc.Function.Name
			}
			acc.args.WriteString(tc.Function.Arguments)
			if err := emitEvent(llm.StreamEvent{
				Type:  llm.StreamToolCallDelta,
				Index: tc.Index,
				ID:    tc.ID,
				Name:  tc.Function.Name,
				Delta: tc.Function.Arguments,
			}); err != nil {
				return llm.Response{}, fmt.Errorf("openai: emit stream event: %w", err)
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return llm.Response{}, fmt.Errorf("openai: %w", ctxErr)
	}
	if !sawDone && finishReason == "" {
		if !sawData {
			return llm.Response{}, errors.New("openai: stream ended without any completion data")
		}
		return llm.Response{}, errors.New("openai: stream ended unexpectedly before completion")
	}

	msg := llm.Message{
		Role:      llm.RoleAssistant,
		Content:   content.String(),
		Reasoning: reasoning.String(),
	}
	if len(calls) > 0 {
		indexes := make([]int, 0, len(calls))
		for idx := range calls {
			indexes = append(indexes, idx)
		}
		sort.Ints(indexes)
		msg.ToolCalls = make([]llm.ToolCall, 0, len(indexes))
		for _, idx := range indexes {
			acc := calls[idx]
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{
				ID:        acc.id,
				Name:      acc.name,
				Arguments: acc.args.String(),
			})
		}
	}
	return llm.Response{Message: msg, FinishReason: finishReason, Usage: usage}, nil
}

func (p *Provider) doStreamRequest(ctx context.Context, endpoint string, payload chatRequest) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("openai: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("openai: %w", ctxErr)
		}
		return nil, fmt.Errorf("openai: request failed: %w", err)
	}
	return httpResp, nil
}

func streamStatusError(status int, body []byte, secret string) error {
	truncated := len(body) > maxErrorBody
	if truncated {
		body = body[:maxErrorBody]
	}
	msg := strings.TrimSpace(strings.ToValidUTF8(string(body), ""))
	msg = redactOpenAI(msg, secret)
	if truncated {
		msg += "... (truncated)"
	}
	if msg == "" {
		if s := http.StatusText(status); s != "" {
			msg = s
		} else {
			msg = "empty response body"
		}
	}
	return fmt.Errorf("openai: HTTP %d: %s", status, msg)
}

func redactOpenAI(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}
