package host

import (
	"context"
	"time"

	"github.com/qeggs-dev/mote/internal/contextinject"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// The context injection budget is capped at 10% of the configured context
// limit (at the agent's fallback estimate of about three ASCII characters per
// token) and at contextinject.DefaultMaxTotalChars, so a tight context window
// never gets crowded out by injected context.
const (
	contextInjectionCharsPerToken = 3
	contextInjectionBudgetPercent = 10
)

// contextPipeline builds the per-turn context injection pipeline shared by
// the parent Agent and every SubAgent it spawns. The registry is constructed
// once per Host (see newAPIWithWorkdir); the environment, clock and secrets
// are resolved per call, so runtime/time blocks refresh on every provider
// request and a sandbox consent change is visible on the next one.
func (a *api) contextPipeline(apiKey string, budget contextBudget) *contextinject.Pipeline {
	registry := a.contextRegistry
	clock := a.contextClock
	if clock == nil {
		clock = time.Now
	}
	maxChars := budget.ContextLimitTokens * contextInjectionCharsPerToken / contextInjectionBudgetPercent
	if maxChars > contextinject.DefaultMaxTotalChars {
		maxChars = contextinject.DefaultMaxTotalChars
	}
	if maxChars < 1 {
		maxChars = 1
	}
	secrets := []string{a.token, apiKey}
	// Requests hold stateMu.RLock for their whole lifetime, so reading the
	// in-memory password here cannot race a lock/password update.
	if a.password != "" {
		secrets = append(secrets, a.password)
	}
	return contextinject.NewPipeline(registry, contextinject.Options{
		MaxTotalChars: maxChars,
		Clock:         clock,
		Environment:   a.contextEnvironment,
		Secrets:       secrets,
		OnDiagnostic:  a.contextDiagnostic,
	})
}

// contextEnvironment snapshots the Host-owned runtime state for one
// collection pass. The sandbox fields are read under sandboxMu, so a
// pending -> workspace/none transition made by a consent approval is
// reflected by the next request. No secret or environment variable is read
// here; EnvFromOS only exposes OS/architecture and the process cwd (which is
// replaced by the Host working directory below).
func (a *api) contextEnvironment(_ context.Context) contextinject.Env {
	a.sandboxMu.RLock()
	mode := a.sandboxMode
	workdir := a.workdir
	candidate := a.sandboxCandidate
	note := a.sandboxNote
	a.sandboxMu.RUnlock()
	env := contextinject.EnvFromOS()
	env.Shell = contextinject.DefaultShell(env.OS)
	env.Cwd = workdir
	if mode == workspace.ModePending && candidate != "" {
		env.Cwd = candidate
	}
	if mode == workspace.ModeWorkspace {
		env.Workspace = workdir
	}
	env.SandboxMode = string(mode)
	env.SandboxNote = note
	return env
}
