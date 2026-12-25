// Package contextinject builds the request-scoped context that mote adds to
// model calls. The design is inspired by DeepSeek Harness's context injection
// kinds (agent instructions, runtime, time, skill catalog, system reminders):
//
//   - a Provider produces semantic Blocks (kind, source, title, text, priority,
//     lifetime, trust, metadata) from an immutable Env snapshot;
//   - a Registry owns the registered providers and rejects duplicate IDs;
//   - a Pipeline evaluates every provider safely, then sanitizes, redacts,
//     sorts, deduplicates, budgets and renders the retained blocks into one
//     system-role message placed after the top-level system prompt.
//
// All built-in blocks are ephemeral: they are rebuilt for every main provider
// request and are never written to the session log, so old sessions can never
// replay stale time or instruction text. Compaction remains a separate,
// persisted handshake (see internal/sessionlog and internal/agent).
package contextinject

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"
)

// Kind names the semantic category of an injected block. Custom kinds are
// allowed; the built-in kinds are listed below.
type Kind string

const (
	KindAgentInstructions Kind = "agent-instructions"
	KindRuntimeContext    Kind = "runtime-context"
	KindTimeContext       Kind = "time-context"
	KindToolGuidance      Kind = "tool-guidance"
	KindMemoryGuidance    Kind = "memory-guidance"
	KindSystemReminder    Kind = "system-reminder"
	KindSkillCatalog      Kind = "skill-catalog"
)

// Built-in provider IDs (and Registry keys). A provider ID is stable and must
// be unique inside one Registry.
const (
	ProviderAgentInstructions = "agent-instructions"
	ProviderRuntimeContext    = "runtime-context"
	ProviderTimeContext       = "time-context"
	ProviderToolGuidance      = "tool-guidance"
	ProviderMemoryGuidance    = "memory-guidance"
	ProviderSystemReminder    = "system-reminder"
	ProviderSkillCatalog      = "skill-catalog"
)

// Lifetime says whether a block is request-scoped or durable.
//
// Only LifetimeEphemeral (the zero value) is supported by the Pipeline in this
// release: ephemeral blocks exist for exactly one provider request and are
// never written to the session log. A provider that requests a durable block is
// rejected with a diagnostic (fail closed) instead of being silently persisted
// or silently dropped; durable context has to be modeled as a sessionlog event
// by the owner of the session (the compaction boundary is the existing
// example).
type Lifetime string

const (
	LifetimeEphemeral Lifetime = "ephemeral"
	LifetimeDurable   Lifetime = "durable"
)

// Trust classifies the origin of a block's text.
type Trust string

const (
	// TrustHost is the zero value: text authored or assembled by the Host.
	TrustHost Trust = "host"
	// TrustWorkspace marks text derived from workspace files (AGENTS.md,
	// workspace skills, ...). It is wrapped with an explicit untrusted-data
	// boundary and lower-than-system precedence.
	TrustWorkspace Trust = "workspace"
)

// Block is one context block produced by a Provider.
type Block struct {
	// Kind is the semantic category (required; rendered as an attribute).
	Kind Kind
	// Source identifies where the content came from, e.g. "builtin:runtime-context"
	// or "workspace:AGENTS.md". Empty defaults to the provider ID.
	Source string
	// Title is an optional short human-readable label.
	Title string
	// Text is the block body. Control characters are stripped, secrets are
	// redacted and the length is budgeted by the Pipeline before rendering.
	Text string
	// Priority orders blocks and decides which survive the total budget.
	// Higher values are more important and are emitted first. Ties are broken
	// deterministically by Kind, Source, Title and Text.
	Priority int
	// Lifetime defaults to LifetimeEphemeral.
	Lifetime Lifetime
	// Trust defaults to TrustHost.
	Trust Trust
	// Metadata carries optional non-rendered attributes for providers, tests
	// and diagnostics (for example a workspace path or truncation flag).
	Metadata map[string]string
}

// Env is the immutable per-request environment handed to every provider.
// The Host supplies host-owned fields through Pipeline Options.Environment;
// the Pipeline fills Time (from its injectable Clock), SessionID and Tools
// (from the Request) on every collection pass.
type Env struct {
	SessionID string
	// Time is the instant of this request, captured once per collection pass.
	Time time.Time
	OS   string
	Arch string
	// Workspace is the approved sandbox root; empty unless SandboxMode is
	// "workspace" (pending/no-sandbox hosts have no agreed root).
	Workspace string
	// Cwd is the working directory used for relative tool paths.
	Cwd string
	// Shell describes the shell used by the shell tool.
	Shell string
	// SandboxMode is "workspace", "pending", "none" (or empty when unknown).
	SandboxMode string
	// SandboxNote is an optional host explanation (for example why a
	// previously approved workspace is not accessible).
	SandboxNote string
	// Tools lists the tool names offered on this provider request. A nil slice
	// means "not specified" and makes guidance providers include every
	// section; a non-nil empty slice means no tools are offered.
	Tools []string
}

// EnvFromOS builds the process-level baseline of an Env. Host-owned fields
// (Workspace, SandboxMode, Cwd, Shell) are filled by the caller when needed.
// It reads no environment variables and no credentials.
func EnvFromOS() Env {
	wd, _ := os.Getwd()
	return Env{OS: runtime.GOOS, Arch: runtime.GOARCH, Cwd: wd, Shell: DefaultShell(runtime.GOOS)}
}

// DefaultShell describes the shell the shell tool uses on goos. Windows uses
// the built-in Windows PowerShell 5.1 executable with an encoded wrapper
// script; Unix keeps /bin/sh -c.
func DefaultShell(goos string) string {
	if goos == "windows" {
		return "powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE script>"
	}
	return "/bin/sh -c"
}

// Request identifies one main provider call being prepared.
type Request struct {
	SessionID string
	// Tools is the tool-name list offered on this call (nil = unspecified).
	Tools []string
}

// Provider contributes context blocks for one provider request. Collect must
// be safe for concurrent use and must not keep Env beyond the call. Errors and
// panics are isolated by the Pipeline: the remaining providers still run and a
// Diagnostic is recorded instead of failing the request.
type Provider interface {
	ID() string
	Collect(ctx context.Context, env Env) ([]Block, error)
}

// ProviderFunc adapts a function to the Provider interface. It is the
// recommended way to add a small custom provider:
//
//	reg.Register(contextinject.ProviderFunc{
//	    ProviderID: "team-reminder",
//	    Func: func(_ context.Context, env contextinject.Env) ([]contextinject.Block, error) {
//	        return []contextinject.Block{{Kind: contextinject.KindSystemReminder, Title: "Team reminder", Text: "...", Priority: 80}}, nil
//	    },
//	})
type ProviderFunc struct {
	ProviderID string
	Func       func(ctx context.Context, env Env) ([]Block, error)
}

// ID returns the provider identifier.
func (f ProviderFunc) ID() string { return f.ProviderID }

// Collect runs the adapted function. A nil Func is treated as an error.
func (f ProviderFunc) Collect(ctx context.Context, env Env) ([]Block, error) {
	if f.Func == nil {
		return nil, fmt.Errorf("provider %q has no Collect function", f.ProviderID)
	}
	return f.Func(ctx, env)
}
