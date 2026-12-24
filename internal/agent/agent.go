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
	return &Agent{
		provider:           opts.Provider,
		store:              opts.Store,
		tools:              opts.Tools,
		systemPrompt:       opts.SystemPrompt,
		maxSteps:           maxSteps,
		contextLimitTokens: limit,
		compactAfterTokens: compactAfter,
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
	history, err := a.store.ListModelMessages(ctx, sessionID)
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
		// through the estimate. One summary replaces the entire visible history
		// at the append-only Compaction boundary.
		currentEstimate := a.estimateContextTokens(history, definitions)
		effectiveTokens := calibratedPromptTokens(currentEstimate, lastPromptTokens, lastEstimatedTokens)
		compactedThisStep := false
		if allowCompaction && compactionsLeft > 0 && effectiveTokens >= a.compactAfterTokens {
			summary, usage, err := a.compactSession(ctx, sessionID, history, effectiveTokens)
			if err != nil {
				return result, err
			}
			result.Compactions++
			addUsage(&result.Usage, usage)
			compactionsLeft--
			history = []llm.Message{{Role: llm.RoleSystem, Content: summary}}
			lastPromptTokens = 0
			lastEstimatedTokens = 0
			allowCompaction = false
			compactedThisStep = true
			currentEstimate = a.estimateContextTokens(history, definitions)
			effectiveTokens = currentEstimate
			if effectiveTokens >= a.contextLimitTokens {
				return result, fmt.Errorf("agent: context limit exceeded after compaction: estimated %d prompt tokens, limit %d", effectiveTokens, a.contextLimitTokens)
			}
		}
		if !compactedThisStep && effectiveTokens >= a.contextLimitTokens {
			return result, fmt.Errorf("agent: context limit exceeded: estimated %d prompt tokens, limit %d", effectiveTokens, a.contextLimitTokens)
		}

		messages := make([]llm.Message, 0, len(history)+1)
		if a.systemPrompt != "" {
			messages = append(messages, llm.Message{Role: llm.RoleSystem, Content: a.systemPrompt})
		}
		messages = append(messages, history...)

		req := llm.Request{Messages: messages}
		if len(definitions) > 0 {
			req.Tools = append([]llm.ToolSpec(nil), definitions...)
		}

		chatStarted := time.Now()
		resp, err := a.provider.Chat(ctx, req)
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
		visible := llm.Message{Role: llm.RoleAssistant, Content: assistant.Content}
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

		for _, call := range assistant.ToolCalls {
			if err := ctx.Err(); err != nil {
				return result, fmt.Errorf("agent: tool %q: %w", call.Name, err)
			}
			result.ToolCalls++
			if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: call.ID, Name: call.Name, Arguments: call.Arguments}); err != nil {
				return result, fmt.Errorf("agent: append tool call: %w", err)
			}
			content, isErr, err := a.executeTool(ctx, call)
			if err != nil {
				return result, fmt.Errorf("agent: tool %q: %w", call.Name, err)
			}
			if _, err := a.store.AppendLog(ctx, sessionID, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: call.ID, Name: call.Name, Content: content, IsError: isErr}); err != nil {
				return result, fmt.Errorf("agent: append tool result: %w", err)
			}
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
// returned as an error.
func (a *Agent) executeTool(ctx context.Context, call llm.ToolCall) (content string, isErr bool, err error) {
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

// withPurpose prefixes the model-visible tool result with the compliance
// Purpose line required for every tool call that carries a valid description.
func withPurpose(purpose, content string) string {
	if purpose == "" {
		return content
	}
	return "Purpose: " + purpose + "\n" + content
}

func addUsage(dst *llm.Usage, add llm.Usage) {
	dst.PromptTokens += add.PromptTokens
	dst.CompletionTokens += add.CompletionTokens
	dst.TotalTokens += add.TotalTokens
	dst.CacheHitTokens += add.CacheHitTokens
}
