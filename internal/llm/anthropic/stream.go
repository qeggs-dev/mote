package anthropic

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

type streamFrame struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message *struct {
		Usage *apiUsage `json:"usage"`
	} `json:"message"`
	ContentBlock *struct {
		Type     string `json:"type"`
		ID       string `json:"id"`
		Name     string `json:"name"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	} `json:"content_block"`
	Delta *struct {
		Type         string `json:"type"`
		Text         string `json:"text"`
		Thinking     string `json:"thinking"`
		PartialJSON  string `json:"partial_json"`
		StopReason   string `json:"stop_reason"`
		StopSequence string `json:"stop_sequence"`
	} `json:"delta"`
	Usage *apiUsage `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type streamBlock struct {
	kind     string
	id       string
	name     string
	toolIdx  int
	args     strings.Builder
	text     strings.Builder
	thinking strings.Builder
}

func mergeUsage(dst *apiUsage, src *apiUsage) {
	if src == nil {
		return
	}
	if src.InputTokens != 0 {
		dst.InputTokens = src.InputTokens
	}
	if src.OutputTokens != 0 {
		dst.OutputTokens = src.OutputTokens
	}
	if src.CacheReadInputTokens != 0 {
		dst.CacheReadInputTokens = src.CacheReadInputTokens
	}
	if src.CacheCreationInputTokens != 0 {
		dst.CacheCreationInputTokens = src.CacheCreationInputTokens
	}
	if src.CacheCreation != nil {
		dst.CacheCreation = src.CacheCreation
	}
	if src.PromptTokens != 0 {
		dst.PromptTokens = src.PromptTokens
	}
	if src.CompletionTokens != 0 {
		dst.CompletionTokens = src.CompletionTokens
	}
	if src.TotalTokens != 0 {
		dst.TotalTokens = src.TotalTokens
	}
	if src.PromptCacheHitTokens != 0 {
		dst.PromptCacheHitTokens = src.PromptCacheHitTokens
	}
	if src.PromptTokensDetails != nil {
		dst.PromptTokensDetails = src.PromptTokensDetails
	}
}

// ChatStream sends a streaming Messages API request and reports reasoning,
// text and tool_use input_json deltas. The final Response matches the
// non-streaming shape: concatenated text, thinking, tool_use blocks and merged
// usage from message_start/message_delta.
func (p *Provider) ChatStream(ctx context.Context, req llm.Request, emit func(llm.StreamEvent) error) (llm.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", err)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(p.cfg.BaseURL), "/")
	if baseURL == "" {
		return llm.Response{}, errors.New("anthropic: base URL is required")
	}
	model := req.Model
	if model == "" {
		model = p.cfg.Model
	}
	if model == "" {
		return llm.Response{}, errors.New("anthropic: model is required")
	}
	payload, err := buildMessagesRequest(model, p.cfg.ReasoningEffort, req)
	if err != nil {
		return llm.Response{}, err
	}
	payload.Stream = true
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: encode request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, messagesEndpoint(baseURL), bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("x-api-key", p.cfg.APIKey)
	}
	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("anthropic: request failed: %s", redactSecret(err.Error(), p.cfg.APIKey))
	}
	defer httpResp.Body.Close()
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", err)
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
	blocks := map[int]*streamBlock{}
	nextTool := 0
	stopReason := ""
	var usage apiUsage
	sawStop := false

	reader := sse.NewReader(httpResp.Body)
	for {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
		}
		ev, readErr := reader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
			}
			return llm.Response{}, fmt.Errorf("anthropic: read stream: %w", readErr)
		}
		if ev.Name == "ping" {
			continue
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" {
			continue
		}
		var frame streamFrame
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			return llm.Response{}, fmt.Errorf("anthropic: decode stream event: %w", err)
		}
		frameType := frame.Type
		if frameType == "" {
			frameType = ev.Name
		}
		switch frameType {
		case "message_start":
			if frame.Message != nil {
				mergeUsage(&usage, frame.Message.Usage)
			}
		case "content_block_start":
			if frame.ContentBlock == nil {
				continue
			}
			blk := &streamBlock{kind: frame.ContentBlock.Type, id: frame.ContentBlock.ID, name: frame.ContentBlock.Name}
			blocks[frame.Index] = blk
			switch blk.kind {
			case "tool_use":
				blk.toolIdx = nextTool
				nextTool++
				if err := emitEvent(llm.StreamEvent{Type: llm.StreamToolCallDelta, Index: blk.toolIdx, ID: blk.id, Name: blk.name}); err != nil {
					return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
				}
			case "text":
				if frame.ContentBlock.Text != "" {
					blk.text.WriteString(frame.ContentBlock.Text)
					content.WriteString(frame.ContentBlock.Text)
					if err := emitEvent(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: frame.ContentBlock.Text}); err != nil {
						return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
					}
				}
			case "thinking", "reasoning":
				if frame.ContentBlock.Thinking != "" {
					blk.thinking.WriteString(frame.ContentBlock.Thinking)
					reasoning.WriteString(frame.ContentBlock.Thinking)
					if err := emitEvent(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: frame.ContentBlock.Thinking}); err != nil {
						return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
					}
				}
			}
		case "content_block_delta":
			blk := blocks[frame.Index]
			if blk == nil || frame.Delta == nil {
				continue
			}
			switch frame.Delta.Type {
			case "text_delta":
				blk.text.WriteString(frame.Delta.Text)
				content.WriteString(frame.Delta.Text)
				if err := emitEvent(llm.StreamEvent{Type: llm.StreamTextDelta, Delta: frame.Delta.Text}); err != nil {
					return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
				}
			case "thinking_delta":
				blk.thinking.WriteString(frame.Delta.Thinking)
				reasoning.WriteString(frame.Delta.Thinking)
				if err := emitEvent(llm.StreamEvent{Type: llm.StreamReasoningDelta, Delta: frame.Delta.Thinking}); err != nil {
					return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
				}
			case "input_json_delta":
				blk.args.WriteString(frame.Delta.PartialJSON)
				if err := emitEvent(llm.StreamEvent{Type: llm.StreamToolCallDelta, Index: blk.toolIdx, ID: blk.id, Name: blk.name, Delta: frame.Delta.PartialJSON}); err != nil {
					return llm.Response{}, fmt.Errorf("anthropic: emit stream event: %w", err)
				}
			}
		case "content_block_stop":
			// The accumulated block is finalized after the stream ends.
		case "message_delta":
			if frame.Delta != nil && frame.Delta.StopReason != "" {
				stopReason = frame.Delta.StopReason
			}
			mergeUsage(&usage, frame.Usage)
		case "message_stop":
			sawStop = true
		case "error":
			msg := "provider returned an error event"
			if frame.Error != nil {
				if frame.Error.Message != "" {
					msg = frame.Error.Message
				} else if frame.Error.Type != "" {
					msg = frame.Error.Type
				}
			}
			return llm.Response{}, fmt.Errorf("anthropic: stream error: %s", redactSecret(msg, p.cfg.APIKey))
		case "ping":
			// keep-alive
		default:
			if ev.Name == "error" {
				return llm.Response{}, fmt.Errorf("anthropic: stream error: %s", redactSecret(data, p.cfg.APIKey))
			}
		}
		if sawStop {
			break
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
	}
	if !sawStop && stopReason == "" {
		return llm.Response{}, errors.New("anthropic: stream ended unexpectedly before message_stop")
	}
	if len(blocks) == 0 {
		return llm.Response{}, errors.New("anthropic: response has no content")
	}
	indexes := make([]int, 0, len(blocks))
	for idx := range blocks {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	var calls []llm.ToolCall
	for _, idx := range indexes {
		blk := blocks[idx]
		if blk.kind != "tool_use" {
			continue
		}
		input, err := normalizeJSONObject([]byte(blk.args.String()))
		if err != nil {
			return llm.Response{}, fmt.Errorf("anthropic: tool_use %q has invalid input: %w", blk.name, err)
		}
		calls = append(calls, llm.ToolCall{ID: blk.id, Name: blk.name, Arguments: string(input)})
	}
	return llm.Response{
		Message: llm.Message{
			Role:      llm.RoleAssistant,
			Content:   content.String(),
			Reasoning: reasoning.String(),
			ToolCalls: calls,
		},
		FinishReason: stopReason,
		Usage:        usage.llmUsage(),
	}, nil
}
