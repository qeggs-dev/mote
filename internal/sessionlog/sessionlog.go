// Package sessionlog defines mote's append-only session log records and the
// projection from those records to the model-visible chat context.
package sessionlog

import (
	"encoding/json"
	"fmt"

	"github.com/qeggs-dev/mote/internal/llm"
)

// Type names one kind of line in a session log. Values intentionally mirror
// the DSH session log vocabulary so exported logs stay easy to compare.
type Type string

const (
	TypeSystem     Type = "system/message"
	TypeUser       Type = "user/message"
	TypeAssistant  Type = "assistant/message"
	TypeToolCall   Type = "tool/call"
	TypeToolResult Type = "tool/result"
)

// Valid reports whether t is a known append-only log event type.
func (t Type) Valid() bool {
	switch t {
	case TypeSystem, TypeUser, TypeAssistant, TypeToolCall, TypeToolResult:
		return true
	}
	return false
}

// Entry is one line of a session log. Seq is a per-session, monotonically
// increasing sequence number; Data holds the type-specific JSON object.
type Entry struct {
	Seq  int64           `json:"seq"`
	Type Type            `json:"type"`
	Time string          `json:"time"`
	Data json.RawMessage `json:"data"`
}

// SystemMessageData is the payload for a system/message entry.
type SystemMessageData struct {
	Text string `json:"text"`
}

// UserMessageData is the payload for a user/message entry.
type UserMessageData struct {
	Text string `json:"text"`
}

// AssistantMessageData is the payload for an assistant/message entry. Content
// is what the model said, Reasoning is its chain of thought, and ToolCalls are
// the calls requested by this assistant step.
type AssistantMessageData struct {
	Content      string         `json:"content,omitempty"`
	Reasoning    string         `json:"reasoning,omitempty"`
	ToolCalls    []llm.ToolCall `json:"tool_calls,omitempty"`
	FinishReason string         `json:"finish_reason,omitempty"`
	Usage        *llm.Usage     `json:"usage,omitempty"`
	// DurationMs is the wall-clock provider-call latency that produced this
	// assistant step. Zero means the log predates timing or was migrated.
	DurationMs int64 `json:"duration_ms,omitempty"`
}

// ToolCallData is the payload for a tool/call entry.
type ToolCallData struct {
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

// ToolResultData is the payload for a tool/result entry.
type ToolResultData struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content,omitempty"`
	IsError bool   `json:"is_error,omitempty"`
}

// DecodeData unmarshals an entry's data object into dst.
func DecodeData(e Entry, dst any) error {
	if err := json.Unmarshal(e.Data, dst); err != nil {
		return fmt.Errorf("session log seq %d (%s): decode data: %w", e.Seq, e.Type, err)
	}
	return nil
}

// ModelMessages projects a session log to the messages the model is allowed
// to see. Reasoning blocks, tool/call audit lines, and unknown future events
// are never part of the projection. The returned slice is a fresh copy.
func ModelMessages(entries []Entry) ([]llm.Message, error) {
	out := make([]llm.Message, 0, len(entries))
	for _, e := range entries {
		switch e.Type {
		case TypeSystem:
			var d SystemMessageData
			if err := DecodeData(e, &d); err != nil {
				return nil, err
			}
			out = append(out, llm.Message{Role: llm.RoleSystem, Content: d.Text})
		case TypeUser:
			var d UserMessageData
			if err := DecodeData(e, &d); err != nil {
				return nil, err
			}
			out = append(out, llm.Message{Role: llm.RoleUser, Content: d.Text})
		case TypeAssistant:
			var d AssistantMessageData
			if err := DecodeData(e, &d); err != nil {
				return nil, err
			}
			// Reasoning is deliberately not copied: it stays in the log for
			// display/audit, while the next model request sees only the
			// assistant's visible content and tool calls.
			m := llm.Message{Role: llm.RoleAssistant, Content: d.Content}
			if len(d.ToolCalls) > 0 {
				m.ToolCalls = append([]llm.ToolCall(nil), d.ToolCalls...)
			}
			out = append(out, m)
		case TypeToolResult:
			var d ToolResultData
			if err := DecodeData(e, &d); err != nil {
				return nil, err
			}
			out = append(out, llm.Message{
				Role:       llm.RoleTool,
				Content:    d.Content,
				ToolCallID: d.CallID,
				Name:       d.Name,
			})
		case TypeToolCall:
			// tool/call is an audit/display line duplicating the call already
			// carried by its assistant/message; it is not sent to the model.
		default:
			// Unknown events are ignored for forward compatibility.
		}
	}
	return out, nil
}
