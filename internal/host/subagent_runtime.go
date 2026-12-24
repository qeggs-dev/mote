package host

import (
	"context"
	"fmt"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/tools/subagent"
)

const subagentRolePrompt = "You are a delegated subagent working in the same workspace. You have a fresh context and only the file tools. You cannot ask the user questions and cannot delegate to another agent. Complete the task described in the prompt, then finish with a concise report of what you did and found."

// buildSubagentTool captures the same provider, store, file-tool registry,
// system prompt and context budget as the parent turn. Each invocation creates
// an ordinary session and runs a normal child Agent synchronously from a fresh
// context. The child registry intentionally has no subagent tool (one level).
func (a *api) buildSubagentTool(provider llm.Provider, fileTools tool.Registry, systemPrompt string, budget contextBudget, injector agent.ContextInjector) *subagent.Tool {
	childSystemPrompt := systemPrompt + "\n\n" + subagentRolePrompt
	return subagent.New(func(ctx context.Context, req subagent.Request) (subagent.Result, error) {
		childSess, err := a.store.CreateSession(ctx, subagent.TitleFor(req.Name, req.Prompt))
		if err != nil {
			return subagent.Result{}, fmt.Errorf("create subagent session: %w", err)
		}
		keepRecent := budget.KeepRecentMessages
		child, err := agent.New(agent.Options{
			Provider:           provider,
			Store:              a.store,
			Tools:              fileTools,
			TaskPool:           a.pool,
			SystemPrompt:       childSystemPrompt,
			MaxSteps:           defaultMaxSteps,
			ContextLimitTokens: budget.ContextLimitTokens,
			CompactAfterTokens: budget.CompactAfterTokens,
			KeepRecentMessages: &keepRecent,
			SendReasoning:      budget.SendReasoning,
			ContextInjector:    injector,
			Streaming:          budget.Streaming,
		})
		if err != nil {
			return subagent.Result{SessionID: childSess.ID}, fmt.Errorf("construct subagent: %w", err)
		}
		result, err := child.Send(ctx, childSess.ID, req.Prompt)
		if err != nil {
			return subagent.Result{SessionID: childSess.ID}, err
		}
		return subagent.Result{SessionID: childSess.ID, Content: result.Content}, nil
	})
}
