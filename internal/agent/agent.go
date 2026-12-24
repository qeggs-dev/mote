// Package agent implements mote's bounded tool-calling loop and tool registry.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tasks"
	"github.com/qeggs-dev/mote/internal/tool"
)

// Store is the subset of the session store the agent loop needs. The log is
// append-only; ListModelMessages performs the SQL-level projection that keeps
// reasoning and other audit lines out of the provider request.
type Store interface {
	GetSession(ctx context.Context, id string) (store.Session, error)
	AppendLog(ctx context.Context, sessionID string, typ sessionlog.Type, data any) (sessionlog.Entry, error)
	ListModelMessages(ctx context.Context, sessionID string) ([]llm.Message, error)
}

// Options configures an Agent.
type Options struct {
	Provider     llm.Provider
	Store        Store
	Tools        tool.Registry
	SystemPrompt string
	MaxSteps     int

	// ContextLimitTokens is the prompt budget the agent tries to stay within
	// (system prompt + tool schemas + visible history). <=0 uses
	// DefaultContextLimitTokens (128000).
	ContextLimitTokens int
	// CompactAfterTokens is the prompt-token threshold at which history is
	// summarized before the next provider call. <=0 defaults to 75% of the
	// context limit (96000 for the default 128000 budget).
	CompactAfterTokens int
	// KeepRecentMessages is how many of the newest model-visible messages the
	// compactor keeps verbatim after the summary. nil defaults to
	// DefaultKeepRecentMessages (100); a pointer to 0 explicitly keeps none. Valid
	// values are 0..MaxKeepRecentMessages (1000).
	KeepRecentMessages *int
	// SendReasoning replays previous assistant reasoning on subsequent provider
	// requests when true. The zero value false preserves the default behavior.
	SendReasoning bool

	// TaskPool, when non-nil, routes every non-control tool call through the
	// Host's shared TaskPool: the call becomes a task and the agent implicitly
	// waits for it, returning the same result/error as a direct call. The
	// task-control tools (async_run, wait_task, task_status, task_list,
	// cancel_task) always execute inline through Tools so they can never
	// recurse into or deadlock the pool. nil preserves direct execution.
	TaskPool *tasks.Pool

	// ContextInjector, when non-nil, contributes request-scoped context
	// messages to every main provider call. They are placed immediately after
	// the top-level system prompt and before the conversation history. The
	// built-in implementation is *contextinject.Pipeline. Injected messages are
	// never appended to the session log, are excluded from compaction summaries,
	// and are counted in the context-budget estimate. Only plain system-role
	// text messages are accepted (see ContextInjector).
	ContextInjector ContextInjector

	// Streaming enables incremental model output when the configured provider
	// implements llm.StreamingProvider. Chat-only providers transparently use
	// the non-streaming Chat method. The zero value preserves non-streaming
	// behavior for existing embedders and tests.
	Streaming bool
	// OnEvent, when non-nil, receives incremental turn events for every Send
	// (step, text, reasoning, tool and compaction events). SendStream can supply
	// a per-call callback instead.
	OnEvent func(Event)
}

// ContextInjector contributes request-scoped context messages for one main
// provider call. Implementations must return plain system-role text messages
// without tool-call fields (the built-in contextinject.Pipeline returns one
// system message or none). Returning an error aborts Send; provider failures
// inside a pipeline are isolated as diagnostics instead of errors.
type ContextInjector interface {
	ContextMessages(ctx context.Context, sessionID string, tools []string) ([]llm.Message, error)
}

// Result summarises one completed Send.
type Result struct {
	Content     string
	Steps       int
	ToolCalls   int
	Compactions int
	Usage       llm.Usage
}

const defaultMaxSteps = 8

// Agent runs a bounded provider/tool conversation loop over a session.
type Agent struct {
	provider           llm.Provider
	store              Store
	tools              tool.Registry
	systemPrompt       string
	maxSteps           int
	contextLimitTokens int
	compactAfterTokens int
	keepRecentMessages int
	sendReasoning      bool
	taskPool           *tasks.Pool
	contextInjector    ContextInjector
	streaming          bool
	onEvent            func(Event)
}

// New validates opts and returns an Agent. MaxSteps <= 0 defaults to 8. The
// context budget defaults to DefaultContextLimitTokens and its compaction
// threshold to 75% of the limit; explicit CompactAfterTokens cannot exceed an
// explicit ContextLimitTokens.
func New(opts Options) (*Agent, error) {
	if opts.Provider == nil {
		return nil, fmt.Errorf("agent: provider is required")
	}
	if opts.Store == nil {
		return nil, fmt.Errorf("agent: store is required")
	}
	maxSteps := opts.MaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultMaxSteps
	}
	limit, compactAfter, err := resolveContextBudget(opts.ContextLimitTokens, opts.CompactAfterTokens)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	keepRecent, err := resolveKeepRecentMessages(opts.KeepRecentMessages)
	if err != nil {
		return nil, fmt.Errorf("agent: %w", err)
	}
	return &Agent{
		provider:           opts.Provider,
		store:              opts.Store,
		tools:              opts.Tools,
		systemPrompt:       opts.SystemPrompt,
		maxSteps:           maxSteps,
		contextLimitTokens: limit,
		compactAfterTokens: compactAfter,
		keepRecentMessages: keepRecent,
		sendReasoning:      opts.SendReasoning,
		taskPool:           opts.TaskPool,
		contextInjector:    opts.ContextInjector,
		streaming:          opts.Streaming,
		onEvent:            opts.OnEvent,
	}, nil
}

// Send records the user message in the append-only session log, then drives
// the provider/tool loop until the model returns a message without tool calls
// or MaxSteps is hit. Each assistant step, reasoning block and tool call/result
// is appended as its own log entry; only the model-visible projection is ever
// loaded into llm.Request messages.
func (a *Agent) Send(ctx context.Context, sessionID, userText string) (Result, error) {
	return a.SendWithSteer(ctx, sessionID, userText, nil)
}

// SendWithSteer is Send with an optional steering queue. Messages received
// while a turn is running are appended as user/message log entries at the next
// step boundary (before the next provider call, or before finishing after a
// would-be final answer) and become part of the visible history.
func (a *Agent) SendWithSteer(ctx context.Context, sessionID, userText string, steer <-chan string) (Result, error) {
	return a.send(ctx, sessionID, userText, steer, a.onEvent)
}

// SendStream is SendWithSteer with a per-call event callback. Events are
// delivered synchronously from the turn goroutine; a nil callback is allowed.
// Callers should pass a non-nil ctx and cancel it to stop streaming promptly.
func (a *Agent) SendStream(ctx context.Context, sessionID, userText string, steer <-chan string, onEvent func(Event)) (Result, error) {
	return a.send(ctx, sessionID, userText, steer, onEvent)
}

func (a *Agent) send(ctx context.Context, sessionID, userText string, steer <-chan string, onEvent func(Event)) (Result, error) {
	var result Result
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return result, fmt.Errorf("agent: send: %w", err)
	}
	if _, err := a.store.GetSession(ctx, sessionID); err != nil {
		return result, fmt.Errorf("agent: get session: %w", err)
	}
	if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: userText}); err != nil {
		return result, fmt.Errorf("agent: append user message: %w", err)
	}
	history, err := a.loadModelMessages(ctx, sessionID)
	if err != nil {
		return result, fmt.Errorf("agent: list model messages: %w", err)
	}
	history = append([]llm.Message(nil), history...)

	// drainSteer appends queued steer messages as soon as the current step is
	// complete. Appending here (not when the HTTP steer request arrives) keeps
	// the session log order aligned with the model conversation.
	drainSteer := func() (bool, error) {
		if steer == nil {
			return false, nil
		}
		added := false
		for {
			select {
			case text := <-steer:
				text = strings.TrimSpace(text)
				if text == "" {
					continue
				}
				if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: text}); err != nil {
					return false, fmt.Errorf("agent: append steer message: %w", err)
				}
				history = append(history, llm.Message{Role: llm.RoleUser, Content: text})
				added = true
			default:
				return added, nil
			}
		}
	}

	var definitions []llm.ToolSpec
	if a.tools != nil {
		definitions = a.tools.Definitions()
	}
	lastPromptTokens := 0
	lastEstimatedTokens := 0
	compactionsLeft := maxCompactionsPerSend
	allowCompaction := true

	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	for step := 0; step < a.maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return result, fmt.Errorf("agent: step %d: %w", step+1, err)
		}
		if _, err := drainSteer(); err != nil {
			return result, err
		}

		// The budget check happens before each main provider call. Provider-
		// reported prompt usage calibrates the fallback estimate from the
		// previous call; new tool results/steer messages since then are added
		// through the estimate. A compaction summarizes the older prefix and
		// persists the kept recent tail with the summary at the append-only
		// boundary, so the in-memory history matches a later reload.
		injected, err := a.contextMessages(ctx, sessionID, definitions)
		if err != nil {
			return result, err
		}
		requestHistory := a.historyForProvider(history)
		currentEstimate := a.estimateContextTokens(requestHistory, definitions, injected)
		effectiveTokens := calibratedPromptTokens(currentEstimate, lastPromptTokens, lastEstimatedTokens)
		compactedThisStep := false
		if allowCompaction && compactionsLeft > 0 && effectiveTokens >= a.compactAfterTokens {
			// There is nothing older than the retained tail when the visible
			// history is no longer than keep_recent_messages. In that case there
			// is nothing useful to summarize; continue (or fail the hard limit
			// check below) without writing a duplicate boundary.
			toSummarize, kept, ok := splitMessagesForCompaction(history, a.keepRecentMessages)
			if ok {
				emit(Event{Type: EventCompaction, Step: result.Steps + 1})
				outcome, err := a.compactSession(ctx, sessionID, toSummarize, kept, effectiveTokens)
				if err != nil {
					return result, err
				}
				result.Compactions++
				addUsage(&result.Usage, outcome.summaryUsage)
				addUsage(&result.Usage, outcome.ackUsage)
				compactionsLeft--
				history = make([]llm.Message, 0, 3+len(kept))
				history = append(history,
					llm.Message{Role: llm.RoleUser, Content: outcome.prompt},
					llm.Message{Role: llm.RoleAssistant, Content: outcome.ack, Reasoning: outcome.ackReasoning},
					llm.Message{Role: llm.RoleUser, Content: sessionlog.CompactionContinueMessage},
				)
				history = append(history, cloneMessages(kept)...)
				lastPromptTokens = 0
				lastEstimatedTokens = 0
				allowCompaction = false
				compactedThisStep = true
				requestHistory = a.historyForProvider(history)
				currentEstimate = a.estimateContextTokens(requestHistory, definitions, injected)
				effectiveTokens = currentEstimate
				if effectiveTokens >= a.contextLimitTokens {
					return result, fmt.Errorf("agent: context limit exceeded after compaction: estimated %d prompt tokens, limit %d (kept %d recent messages)", effectiveTokens, a.contextLimitTokens, len(kept))
				}
			}
		}
		if !compactedThisStep && effectiveTokens >= a.contextLimitTokens {
			return result, fmt.Errorf("agent: context limit exceeded: estimated %d prompt tokens, limit %d", effectiveTokens, a.contextLimitTokens)
		}

		messages := a.requestMessages(injected, requestHistory)

		req := llm.Request{Messages: messages, SendReasoning: a.sendReasoning}
		if len(definitions) > 0 {
			req.Tools = append([]llm.ToolSpec(nil), definitions...)
		}

		stepNumber := result.Steps + 1
		emit(Event{Type: EventStepStarted, Step: stepNumber})
		chatStarted := time.Now()
		startedTools := map[int]bool{}
		resp, err := a.callModel(ctx, req, stepNumber, func(ev llm.StreamEvent) {
			mapped := streamEventToAgentEvent(ev, stepNumber)
			if ev.Type == llm.StreamToolCallDelta {
				if !startedTools[ev.Index] {
					startedTools[ev.Index] = true
					emit(Event{Type: EventToolCallStarted, Step: stepNumber, Index: ev.Index, CallID: ev.ID, Name: ev.Name})
				}
				// An id/name-only chunk announces the call; there is no argument
				// fragment to forward as a delta event.
				if ev.Delta == "" {
					return
				}
				emit(mapped)
				return
			}
			if ev.Delta == "" {
				return
			}
			emit(mapped)
		})
		chatDuration := time.Since(chatStarted)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return result, fmt.Errorf("agent: provider chat: %w", ctxErr)
			}
			return result, fmt.Errorf("agent: provider chat: %w", err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return result, fmt.Errorf("agent: provider chat: %w", ctxErr)
		}

		result.Steps++
		emit(Event{Type: EventStepCompleted, Step: stepNumber, FinishReason: resp.FinishReason})
		for i, call := range resp.Message.ToolCalls {
			if !startedTools[i] {
				emit(Event{Type: EventToolCallStarted, Step: stepNumber, Index: i, CallID: call.ID, Name: call.Name})
			}
			emit(Event{Type: EventToolCallCompleted, Step: stepNumber, Index: i, CallID: call.ID, Name: call.Name, Arguments: call.Arguments})
		}
		addUsage(&result.Usage, resp.Usage)
		lastPromptTokens = resp.Usage.PromptTokens
		lastEstimatedTokens = currentEstimate
		allowCompaction = true

		assistant := resp.Message
		assistant.Role = llm.RoleAssistant
		assistant.ToolCalls = append([]llm.ToolCall(nil), assistant.ToolCalls...)
		usage := resp.Usage
		durationMs := chatDuration.Milliseconds()
		if durationMs < 1 {
			durationMs = 1
		}
		assistantEntry := sessionlog.AssistantMessageData{
			Content:      assistant.Content,
			Reasoning:    assistant.Reasoning,
			ToolCalls:    append([]llm.ToolCall(nil), assistant.ToolCalls...),
			FinishReason: resp.FinishReason,
			Usage:        &usage,
			DurationMs:   durationMs,
		}
		if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeAssistant, assistantEntry); err != nil {
			return result, fmt.Errorf("agent: append assistant message: %w", err)
		}
		visible := llm.Message{Role: llm.RoleAssistant, Content: assistant.Content, Reasoning: assistant.Reasoning}
		if len(assistant.ToolCalls) > 0 {
			visible.ToolCalls = append([]llm.ToolCall(nil), assistant.ToolCalls...)
		}
		history = append(history, visible)

		if len(assistant.ToolCalls) == 0 {
			// A steer that arrived during the provider call must not be lost just
			// because this response had no tool calls. Re-run the loop instead.
			added, err := drainSteer()
			if err != nil {
				return result, err
			}
			if !added {
				result.Content = assistant.Content
				return result, nil
			}
			continue
		}

		for callIndex, call := range assistant.ToolCalls {
			if err := ctx.Err(); err != nil {
				return result, fmt.Errorf("agent: tool %q: %w", call.Name, err)
			}
			result.ToolCalls++
			if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: call.ID, Name: call.Name, Arguments: call.Arguments}); err != nil {
				return result, fmt.Errorf("agent: append tool call: %w", err)
			}
			content, isErr, err := a.executeTool(ctx, sessionID, call)
			if err != nil {
				return result, fmt.Errorf("agent: tool %q: %w", call.Name, err)
			}
			if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: call.ID, Name: call.Name, Content: content, IsError: isErr}); err != nil {
				return result, fmt.Errorf("agent: append tool result: %w", err)
			}
			emit(Event{Type: EventToolResult, Step: stepNumber, Index: callIndex, CallID: call.ID, Name: call.Name, Content: content, IsError: isErr})
			toolMsg := llm.Message{
				Role:       llm.RoleTool,
				Content:    content,
				ToolCallID: call.ID,
				Name:       call.Name,
			}
			history = append(history, toolMsg)
		}
	}

	if err := ctx.Err(); err != nil {
		return result, fmt.Errorf("agent: %w", err)
	}
	return result, fmt.Errorf("agent: exceeded maximum steps (%d)", a.maxSteps)
}

// executeTool runs one tool call. Invalid arguments and tool failures become
// model-visible error text and isErr=true; only context cancellation is
// returned as an error. When a TaskPool is configured, every non-control tool
// call is submitted to it as a foreground task and awaited implicitly.
func (a *Agent) executeTool(ctx context.Context, sessionID string, call llm.ToolCall) (content string, isErr bool, err error) {
	argsText := strings.TrimSpace(call.Arguments)
	if argsText == "" {
		argsText = "{}"
	}
	args := json.RawMessage(argsText)
	var probe any
	if err := json.Unmarshal(args, &probe); err != nil {
		return fmt.Sprintf("error: invalid arguments JSON for tool %q: %v", call.Name, err), true, nil
	}
	purpose := tool.Purpose(args)
	if a.tools == nil {
		return withPurpose(purpose, fmt.Sprintf("error: unknown tool %q", call.Name)), true, nil
	}
	if a.taskPool != nil && !tasks.IsControlTool(call.Name) {
		return a.executePooledTool(ctx, sessionID, call.Name, args, purpose)
	}
	out, err := a.tools.Execute(ctx, call.Name, args)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		return withPurpose(purpose, "error: "+err.Error()), true, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", false, ctxErr
	}
	return withPurpose(purpose, out), false, nil
}

// executePooledTool submits one foreground task to the Host TaskPool and waits
// for it. The task's result (or error) is rendered exactly like a direct tool
// call: errors become model-visible error text with the call's Purpose line.
func (a *Agent) executePooledTool(ctx context.Context, sessionID, name string, args json.RawMessage, purpose string) (string, bool, error) {
	snap, err := a.taskPool.Submit(ctx, tasks.Request{
		Tool:        name,
		Description: purpose,
		SessionID:   sessionID,
		Run: func(taskCtx context.Context) (string, error) {
			return a.tools.Execute(taskCtx, name, args)
		},
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		return withPurpose(purpose, "error: "+err.Error()), true, nil
	}
	res, err := a.taskPool.Wait(ctx, snap.ID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		return withPurpose(purpose, "error: "+err.Error()), true, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", false, ctxErr
	}
	switch res.Status {
	case tasks.StatusSucceeded:
		return withPurpose(purpose, res.Content), false, nil
	case tasks.StatusCancelled:
		return withPurpose(purpose, fmt.Sprintf("error: task %s (%s) was cancelled", res.ID, res.Tool)), true, nil
	default:
		return withPurpose(purpose, "error: "+res.Error), true, nil
	}
}

// withPurpose prefixes the model-visible tool result with the compliance
// Purpose line required for every tool call that carries a valid description.
func withPurpose(purpose, content string) string {
	return tool.WithPurpose(purpose, content)
}

func addUsage(dst *llm.Usage, add llm.Usage) {
	dst.PromptTokens += add.PromptTokens
	dst.CompletionTokens += add.CompletionTokens
	dst.TotalTokens += add.TotalTokens
	dst.CacheHitTokens += add.CacheHitTokens
}

// contextMessages collects the request-scoped context messages for one main
// provider call and validates that they are plain system-role text blocks.
// The tool-name list is passed to the injector so guidance providers can
// describe only the tools actually offered on this call.
func (a *Agent) contextMessages(ctx context.Context, sessionID string, definitions []llm.ToolSpec) ([]llm.Message, error) {
	if a.contextInjector == nil {
		return nil, nil
	}
	names := make([]string, 0, len(definitions))
	for _, d := range definitions {
		names = append(names, d.Name)
	}
	msgs, err := a.contextInjector.ContextMessages(ctx, sessionID, names)
	if err != nil {
		return nil, fmt.Errorf("agent: context injection: %w", err)
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	out := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != llm.RoleSystem || m.Content == "" || len(m.ToolCalls) > 0 || m.ToolCallID != "" || m.Name != "" || m.Reasoning != "" {
			return nil, fmt.Errorf("agent: context injection: invalid message: only plain system-role text messages are allowed")
		}
		out = append(out, llm.Message{Role: llm.RoleSystem, Content: m.Content})
	}
	return out, nil
}

// requestMessages places the optional top-level system prompt first, then the
// request-scoped context injection blocks, then the model-visible history.
// Injected messages are never part of history or of the session log.
func (a *Agent) requestMessages(injected, history []llm.Message) []llm.Message {
	messages := make([]llm.Message, 0, len(history)+len(injected)+1)
	if a.systemPrompt != "" {
		messages = append(messages, llm.Message{Role: llm.RoleSystem, Content: a.systemPrompt})
	}
	messages = append(messages, injected...)
	messages = append(messages, history...)
	return messages
}

// historyForProvider returns a copy of history suitable for one provider
// request. When SendReasoning is false (the default), every Reasoning field is
// stripped; the provider receives no chain-of-thought and existing tests keep
// observing reasoning-free requests.
func (a *Agent) historyForProvider(history []llm.Message) []llm.Message {
	out := cloneMessages(history)
	if !a.sendReasoning {
		for i := range out {
			out[i].Reasoning = ""
		}
	}
	return out
}

// loadModelMessages always asks the store for the reasoning-inclusive
// projection when it supports it. Keeping reasoning in the in-memory history
// lets a later compaction save it in KeptMessages and lets SendReasoning toggle
// replay independently of storage. Requests only carry it when sendReasoning.
func (a *Agent) loadModelMessages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	if rs, ok := a.store.(interface {
		ListModelMessagesWithReasoning(context.Context, string) ([]llm.Message, error)
	}); ok {
		return rs.ListModelMessagesWithReasoning(ctx, sessionID)
	}
	if a.sendReasoning {
		return nil, fmt.Errorf("agent: SendReasoning requires a store with reasoning-inclusive model projection")
	}
	return a.store.ListModelMessages(ctx, sessionID)
}

// callModel performs one model call. When streaming is enabled and the provider
// implements llm.StreamingProvider it uses ChatStream and forwards provider
// events to onProviderEvent (which may be nil to stay silent, e.g. for internal
// compaction calls). Otherwise it uses the non-streaming Chat method.
func (a *Agent) callModel(ctx context.Context, req llm.Request, step int, onProviderEvent func(llm.StreamEvent)) (llm.Response, error) {
	if a.streaming {
		if sp, ok := a.provider.(llm.StreamingProvider); ok {
			return sp.ChatStream(ctx, req, func(ev llm.StreamEvent) error {
				if onProviderEvent != nil {
					onProviderEvent(ev)
				}
				return nil
			})
		}
	}
	return a.provider.Chat(ctx, req)
}
