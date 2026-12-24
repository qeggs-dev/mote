package wire

import "github.com/qeggs-dev/mote/internal/failure"

// SSE event type names used by the streaming message endpoint. Each SSE
// `event:` name equals the JSON `type` field of its data payload.
const (
	StreamEventStepStarted       = "step_started"
	StreamEventStepCompleted     = "step_completed"
	StreamEventTextDelta         = "text_delta"
	StreamEventReasoningDelta    = "reasoning_delta"
	StreamEventToolCallStarted   = "tool_call_started"
	StreamEventToolCallDelta     = "tool_call_delta"
	StreamEventToolCallCompleted = "tool_call_completed"
	StreamEventToolResult        = "tool_result"
	StreamEventCompaction        = "compaction"
	StreamEventDone              = "done"
	StreamEventError             = "error"
)

// StreamEvent is the JSON payload of one Server-Sent Event emitted by
// POST /api/v1/sessions/{id}/messages/stream (and the WebUI proxy). The Type
// equals the SSE event name. A done event carries the complete
// SendMessageResponse in Response; an error event carries Error. Tool result
// Content and Arguments may be large but are bounded by the existing tool
// output limits.
type StreamEvent struct {
	Type         string               `json:"type"`
	Step         int                  `json:"step,omitempty"`
	Index        int                  `json:"index,omitempty"`
	Delta        string               `json:"delta,omitempty"`
	CallID       string               `json:"call_id,omitempty"`
	Name         string               `json:"name,omitempty"`
	Arguments    string               `json:"arguments,omitempty"`
	Content      string               `json:"content,omitempty"`
	IsError      bool                 `json:"is_error,omitempty"`
	FinishReason string               `json:"finish_reason,omitempty"`
	Response     *SendMessageResponse `json:"response,omitempty"`
	Error        *failure.Error       `json:"error,omitempty"`
}
