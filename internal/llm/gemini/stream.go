package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sse"
)

type streamEnvelope struct {
	Candidates     []responseCandidate `json:"candidates"`
	UsageMetadata  *apiUsageMetadata   `json:"usageMetadata"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// ChatStream calls streamGenerateContent?alt=sse and reports reasoning, text
// and function-call deltas. Gemini function calls arrive as complete JSON args
// within one chunk; they are emitted as a single tool_call_delta per call. The
// returned Response matches the non-streaming shape.
func (p *Provider) ChatStream(ctx context.Context, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", err)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(p.cfg.BaseURL), "/")
	if baseURL == "" {
		return llm.Response{}, errors.New("gemini: base URL is required")
	}
	model := req.Model
	if model == "" {
		model = p.cfg.Model
	}
	if model == "" {
		return llm.Response{}, errors.New("gemini: model is required")
	}
	payload, err := buildGenerateContentRequest(p.cfg.ReasoningEffort, req)
	if err != nil {
		return llm.Response{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("gemini: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, streamGenerateContentEndpoint(baseURL, model), bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("gemini: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	// The API key travels only in the header, never in the URL.
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("x-goog-api-key", p.cfg.APIKey)
	}
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("gemini: request failed: %s", redactSecret(err.Error(), p.cfg.APIKey))
	}
	defer httpResp.Body.Close()
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", err)
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return llm.Response{}, p.statusError(httpResp)
	}

	emitEvent := func(ev llm.StreamEvent) error {
		if emit == nil {
			return nil
		}
		return emit(ev)
	}
	var content, reasoning strings.Builder
	var calls []llm.ToolCall
	finishReason := ""
	var usage apiUsageMetadata
	sawCandidate := false
	reader := sse.NewReader(httpResp.Body)
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
		}
		ev, readErr := reader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
			}
			return llm.Response{}, fmt.Errorf("gemini: read stream: %w", readErr)
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var frame streamEnvelope
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			return llm.Response{}, fmt.Errorf("gemini: decode stream chunk: %w", err)
		}
		if frame.Error != nil {
			msg := strings.TrimSpace(frame.Error.Message)
			if msg == "" {
				msg = fmt.Sprintf("status %d", frame.Error.Code)
			}
			return llm.Response{}, fmt.Errorf("gemini: stream error: %s", redactSecret(msg, p.cfg.APIKey))
		}
		if frame.UsageMetadata != nil {
			mergeUsageMetadata(&usage, frame.UsageMetadata)
		}
		if len(frame.Candidates) == 0 {
			if frame.PromptFeedback != nil && frame.PromptFeedback.BlockReason != "" {
				return llm.Response{}, fmt.Errorf("gemini: prompt blocked: %s", frame.PromptFeedback.BlockReason)
			}
			continue
		}
		candidate := frame.Candidates[0]
		if candidate.FinishReason != "" {
			finishReason = candidate.FinishReason
		}
		if candidate.Content == nil {
			continue
		}
		sawCandidate = true
		for _, part := range candidate.Content.Parts {
			if part.Text != "" {
				if part.Thought {
					reasoning.WriteString(part.Text)
					if err := emitEvent(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: part.Text}); err != nil {
						return llm.Response{}, fmt.Errorf("gemini: emit stream event: %w", err)
					}
				} else {
					content.WriteString(part.Text)
					if err := emitEvent(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: part.Text}); err != nil {
						return llm.Response{}, fmt.Errorf("gemini: emit stream event: %w", err)
					}
				}
			}
			if part.FunctionCall != nil {
				args, err := normalizeJSONObject(part.FunctionCall.Args)
				if err != nil {
					return llm.Response{}, fmt.Errorf("gemini: functionCall %q has invalid args: %w", part.FunctionCall.Name, err)
				}
				idx := len(calls)
				call := llm.ToolCall{
					ID:        fmt.Sprintf("gemini_call_%d", idx+1),
					Name:      part.FunctionCall.Name,
					Arguments: string(args),
				}
				calls = append(calls, call)
				if err := emitEvent(llm.StreamEvent{Type: llm.StreamToolCallDelta, Index: idx, ID: call.ID, Name: call.Name, Delta: call.Arguments}); err != nil {
					return llm.Response{}, fmt.Errorf("gemini: emit stream event: %w", err)
				}
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
	}
	if !sawCandidate {
		return llm.Response{}, errors.New("gemini: response has no candidates")
	}
	if finishReason == "" {
		return llm.Response{}, errors.New("gemini: stream ended unexpectedly before finishReason")
	}
	return llm.Response{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Content:   content.String(),
			Reasoning: reasoning.String(),
			ToolCalls: calls,
		},
		FinishReason: finishReason,
		Usage:        usage.llmUsage(),
	}, nil
}

func mergeUsageMetadata(dst, src *apiUsageMetadata) {
	if src.PromptTokenCount != 0 {
		dst.PromptTokenCount = src.PromptTokenCount
	}
	if src.CandidatesTokenCount != 0 {
		dst.CandidatesTokenCount = src.CandidatesTokenCount
	}
	if src.TotalTokenCount != 0 {
		dst.TotalTokenCount = src.TotalTokenCount
	}
	if src.CachedContentTokenCount != 0 {
		dst.CachedContentTokenCount = src.CachedContentTokenCount
	}
}
