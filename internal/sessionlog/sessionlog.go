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

// CompactionStrategySummary is the strategy recorded on compaction summaries
// produced by the built-in context compactor.
const CompactionStrategySummary = "summary"

// CompactionContinueMessage is the system-filled user message appended after
// the model acknowledges a compaction summary. It is part of the persisted
// boundary projection, not an ordinary user-typed message.
const CompactionContinueMessage = "Continue the task."

// SystemMessageData is the payload for a system/message entry.
//
// A legacy system note (and every system note migrated from schema v2) has
// Compaction=false and remains an ordinary message. Compaction=true marks a
// context boundary written by the agent's automatic compactor: ModelMessages
// drops everything before that entry and rebuilds its projection from the
// summary, the optionally retained recent messages, and everything after the
// boundary. The remaining fields are audit metadata for that boundary.
type SystemMessageData struct {
	Text       string `json:"text"`
	Compaction bool   `json:"compaction,omitempty"`
	// OriginalMessages is the number of older model-visible messages that were
	// summarized at this boundary (the kept tail is not included).
	OriginalMessages int `json:"original_messages,omitempty"`
	// OriginalTokens is the estimated model-visible context size that triggered
	// the compaction (provider-reported prompt tokens when available).
	OriginalTokens int `json:"original_tokens,omitempty"`
	// TriggerTokens is the configured compaction threshold that was crossed.
	TriggerTokens int `json:"trigger_tokens,omitempty"`
	// Strategy names the compaction strategy (currently always "summary").
	Strategy string `json:"strategy,omitempty"`
	// Usage is the token usage of the summarization provider call, when known.
	Usage *llm.Usage `json:"usage,omitempty"`
	// KeptMessages is the recent model-visible tail retained verbatim after the
	// summary. It is persisted inside the boundary event so reloading projects
	// exactly [summary, kept tail, later messages]. Old compaction events without
	// this field remain valid and project the summary alone.
	KeptMessages []llm.Message `json:"kept_messages,omitempty"`
	// CompactionPrompt is the exact user-role message used for the summary
	// handshake: it contains the summary and tells the model to reply with
	// "Got It" if it understands. When set, ModelMessages projects the new
	// user-summary / assistant-ack / continue-user sequence. Older boundaries
	// without it keep the legacy system-summary projection for compatibility.
	CompactionPrompt string `json:"compaction_prompt,omitempty"`
	// Ack is the assistant's actual reply to the acknowledgment provider call.
	Ack string `json:"ack,omitempty"`
	// AckReasoning is the acknowledgment assistant message's reasoning, if any.
	// It is replayed only when the caller asks for reasoning-inclusive projection.
	AckReasoning string `json:"ack_reasoning,omitempty"`
	// ContinueMessage is the system-filled user message following the ack. New
	// boundaries always persist "Continue the task."; an omitted value defaults
	// to CompactionContinueMessage when replaying a handshake boundary.
	ContinueMessage string `json:"continue_message,omitempty"`
	// AckUsage is the token usage of the real acknowledgment provider call.
	AckUsage *llm.Usage `json:"ack_usage,omitempty"`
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
//
// A system/message carrying Compaction=true is a context boundary: everything
// projected before it is discarded and the new context starts from the
// boundary. New handshake boundaries (CompactionPrompt set) project:
//
//	[user summary+Got It instruction, assistant ack, user Continue the task.]
//
// followed by KeptMessages and all later visible events. Legacy compaction
// boundaries without CompactionPrompt keep projecting their summary as a
// system message (plus any KeptMessages tail). If several boundaries exist, the
// latest one wins. Ordinary system/messages (including legacy and v2-migrated
// notes) never reset the projection.
func ModelMessages(entries []Entry) ([]llm.Message, error) {
	return ModelMessagesWithReasoning(entries, false)
}

// ModelMessagesWithReasoning is ModelMessages with an explicit opt-in for
// previously persisted assistant reasoning. With includeReasoning false it is
// identical to ModelMessages. With true, reasoning from assistant/message rows,
// the compaction acknowledgment, and KeptMessages is included in the returned
// messages; callers that send it to a provider must set Request.SendReasoning.
func ModelMessagesWithReasoning(entries []Entry, includeReasoning bool) ([]llm.Message, error) {
	out := make([]llm.Message, 0, len(entries))
	for _, e := range entries {
		switch e.Type {
		case TypeSystem:
			var d SystemMessageData
			if err := DecodeData(e, &d); err != nil {
				return nil, err
			}
			if d.Compaction && d.CompactionPrompt != "" {
				out = make([]llm.Message, 0, len(entries))
				out = append(out, llm.Message{Role: llm.RoleUser, Content: d.CompactionPrompt})
				if d.Ack != "" {
					ack := llm.Message{Role: llm.RoleAssistant, Content: d.Ack}
					if includeReasoning {
						ack.Reasoning = d.AckReasoning
					}
					out = append(out, ack)
				}
				continueMessage := d.ContinueMessage
				if continueMessage == "" {
					continueMessage = CompactionContinueMessage
				}
				out = append(out, llm.Message{Role: llm.RoleUser, Content: continueMessage})
				out = append(out, cloneKeptMessages(d.KeptMessages, includeReasoning)...)
				continue
			}
			if d.Compaction {
				out = make([]llm.Message, 0, len(entries))
			}
			out = append(out, llm.Message{Role: llm.RoleSystem, Content: d.Text})
			out = append(out, cloneKeptMessages(d.KeptMessages, includeReasoning)...)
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
			// Reasoning stays in the log for display/audit and is omitted from the
			// default projection. Only an explicit includeReasoning opt-in copies
			// it for an Agent whose SendReasoning setting is enabled.
			m := llm.Message{Role: llm.RoleAssistant, Content: d.Content}
			if includeReasoning {
				m.Reasoning = d.Reasoning
			}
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

func cloneKeptMessages(kept []llm.Message, includeReasoning bool) []llm.Message {
	if len(kept) == 0 {
		return nil
	}
	out := make([]llm.Message, 0, len(kept))
	for _, keptMessage := range kept {
		m := keptMessage
		if !includeReasoning {
			m.Reasoning = ""
		}
		if len(keptMessage.ToolCalls) > 0 {
			m.ToolCalls = append([]llm.ToolCall(nil), keptMessage.ToolCalls...)
		}
		out = append(out, m)
	}
	return out
}
