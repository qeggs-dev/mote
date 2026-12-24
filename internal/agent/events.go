package agent

import "github.com/qeggs-dev/mote/internal/llm"

// EventType identifies one stable incremental agent event emitted while a turn
// runs. Host maps these to wire SSE event types consumed by the WebUI and CLI.
type EventType string

const (
	// EventStepStarted is emitted before each main model call.
	EventStepStarted EventType = "step_started"
	// EventStepCompleted is emitted once a main model response was persisted.
	EventStepCompleted EventType = "step_completed"
	// EventTextDelta carries visible assistant text as it streams.
	EventTextDelta EventType = "text_delta"
	// EventReasoningDelta carries reasoning/thinking text as it streams.
	EventReasoningDelta EventType = "reasoning_delta"
	// EventToolCallStarted announces one tool call requested by the model.
	EventToolCallStarted EventType = "tool_call_started"
	// EventToolCallDelta carries a fragment of a tool call's argument JSON.
	EventToolCallDelta EventType = "tool_call_delta"
	// EventToolCallCompleted carries the final tool call with full arguments.
	EventToolCallCompleted EventType = "tool_call_completed"
	// EventToolResult reports the result of executing a tool call.
	EventToolResult EventType = "tool_result"
	// EventCompaction signals that automatic context compaction is starting.
	EventCompaction EventType = "compaction"
)

// Event is one incremental agent event. Only the fields relevant to Type are
// populated. Step is the 1-based main-step number for that turn; Index is the
// zero-based tool-call index within the step. Internal compaction calls never
// emit text or reasoning deltas.
type Event struct {
	Type         EventType
	Step         int
	Index        int
	Delta        string
	CallID       string
	Name         string
	Arguments    string
	Content      string
	IsError      bool
	FinishReason string
}

// streamEventToAgentEvent converts one provider stream event into the
// corresponding agent event. Tool-call start/completion bookkeeping lives in
// the caller because it spans multiple provider chunks.
func streamEventToAgentEvent(ev llm.StreamEvent, step int) Event {
	switch ev.Type {
	case llm.StreamTextDelta:
		return Event{Type: EventTextDelta, Step: step, Delta: ev.Delta}
	case llm.StreamReasoningDelta:
		return Event{Type: EventReasoningDelta, Step: step, Delta: ev.Delta}
	case llm.StreamToolCallDelta:
		return Event{Type: EventToolCallDelta, Step: step, Index: ev.Index, CallID: ev.ID, Name: ev.Name, Delta: ev.Delta}
	default:
		return Event{Type: EventType(string(ev.Type)), Step: step, Delta: ev.Delta}
	}
}
