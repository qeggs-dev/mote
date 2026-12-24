package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// Synthetic approval request identity for the one-time workspace sandbox
// consent. The existing approval request shape carries all display fields, so
// both the CLI and WebUI approval cards render it without protocol changes.
const (
	workspaceSandboxTool   = "workspace"
	workspaceSandboxAction = "sandbox"
)

// isWorkspaceScopedTool reports whether a model tool reads or writes the
// filesystem through the workspace boundary and must therefore resolve a
// pending sandbox consent before it runs. memory_* and read_shell_log do not
// touch the filesystem and are not gated.
func isWorkspaceScopedTool(name string) bool {
	switch name {
	case "list_dir", "read_file", "write_file", "edit_file", "glob", "grep", "shell",
		"list_dir_elevated", "read_file_elevated", "write_file_elevated", "edit_file_elevated",
		"glob_elevated", "grep_elevated", "shell_elevated":
		return true
	}
	return false
}

// sandboxStartup is the workspace input resolved from --workspace before any
// persisted choice or consent is applied.
type sandboxStartup struct {
	Explicit  bool
	Candidate string // absolute path proposed as the sandbox root
	Root      string // canonical root when an explicit path is valid
	Note      string // why an explicit candidate is not usable yet
}

// resolveSandboxStartup interprets the --workspace flag.
//
//   - empty flag: pending, candidate = process cwd (a persisted choice may be
//     restored later from the database settings);
//   - explicit path that canonicalizes: workspace mode is active immediately;
//   - explicit path that is missing/invalid: pending with that path as the
//     candidate (no usage error). Approval may create the directory, rejection
//     switches to no-sandbox mode.
func resolveSandboxStartup(workspaceFlag string) (sandboxStartup, error) {
	flag := strings.TrimSpace(workspaceFlag)
	if flag != "" {
		abs, err := filepath.Abs(flag)
		if err != nil {
			return sandboxStartup{Explicit: true, Candidate: flag, Note: err.Error()}, nil
		}
		if canon, cerr := workspace.Canonical(flag); cerr == nil {
			return sandboxStartup{Explicit: true, Candidate: canon, Root: canon}, nil
		} else {
			return sandboxStartup{Explicit: true, Candidate: abs, Note: cerr.Error()}, nil
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return sandboxStartup{}, fmt.Errorf("resolve working directory: %w", err)
	}
	candidate := wd
	if canon, cerr := workspace.Canonical(wd); cerr == nil {
		candidate = canon
	}
	return sandboxStartup{Candidate: candidate}, nil
}

// initSandbox applies the startup workspace input to the api sandbox state.
func (a *api) initSandbox(start sandboxStartup) {
	a.sandboxMu.Lock()
	defer a.sandboxMu.Unlock()
	a.sandboxExplicit = start.Explicit
	a.sandboxCandidate = start.Candidate
	a.sandboxNote = start.Note
	if start.Explicit && start.Root != "" {
		a.sandboxMode = workspace.ModeWorkspace
		a.workdir = start.Root
		return
	}
	a.sandboxMode = workspace.ModePending
	a.workdir = start.Candidate
}

// persistedWorkspaceChoice is the JSON stored in the workspace.sandbox
// settings row: the user's last consent decision survives Host restarts.
type persistedWorkspaceChoice struct {
	Mode string `json:"mode"`
	Root string `json:"root,omitempty"`
}

// workspaceAccessor adapts api sandbox state to workspace.Accessor so tools
// observe a pending -> workspace/none transition made during consent.
type workspaceAccessor struct{ a *api }

func (w workspaceAccessor) Current() workspace.Access {
	w.a.sandboxMu.RLock()
	defer w.a.sandboxMu.RUnlock()
	return workspace.Access{Mode: w.a.sandboxMode, Root: w.a.workdir}
}

func (a *api) sandboxState() (mode workspace.Mode, candidate, note string) {
	a.sandboxMu.RLock()
	defer a.sandboxMu.RUnlock()
	return a.sandboxMode, a.sandboxCandidate, a.sandboxNote
}

func (a *api) sandboxStatus() (mode string, workspacePath string) {
	a.sandboxMu.RLock()
	defer a.sandboxMu.RUnlock()
	mode = string(a.sandboxMode)
	if mode == "" {
		mode = string(workspace.ModeWorkspace)
	}
	return mode, a.workdir
}

// noSandboxBaseLocked chooses the working directory for no-sandbox mode: the
// candidate when it is an existing directory, otherwise the Host process cwd.
// The caller must hold sandboxMu.
func (a *api) noSandboxBaseLocked() string {
	if base := strings.TrimSpace(a.workdir); base != "" {
		if info, err := os.Stat(base); err == nil && info.IsDir() {
			return base
		}
	}
	if a.hostCwd != "" {
		if canon, err := workspace.Canonical(a.hostCwd); err == nil {
			return canon
		}
		return a.hostCwd
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}

// persistWorkspaceChoice stores the consent decision in the settings table.
// Persistence is best-effort: the decision already applies for the lifetime
// of this Host even when the write fails.
func (a *api) persistWorkspaceChoice(mode workspace.Mode, root string) {
	if a == nil || a.store == nil {
		return
	}
	payload, err := json.Marshal(persistedWorkspaceChoice{Mode: string(mode), Root: root})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = a.store.SetSetting(ctx, store.SettingWorkspaceSandbox, string(payload))
}

// restoreWorkspaceChoice loads a persisted decision after the store becomes
// available (Host start or unlock) unless --workspace was given explicitly.
// It reports whether a persisted choice was applied.
func (a *api) restoreWorkspaceChoice(ctx context.Context) bool {
	if a == nil || a.store == nil {
		return false
	}
	a.sandboxMu.RLock()
	explicit := a.sandboxExplicit
	a.sandboxMu.RUnlock()
	if explicit {
		return false
	}
	raw, ok, err := a.store.GetSetting(ctx, store.SettingWorkspaceSandbox)
	if err != nil || !ok {
		return false
	}
	var choice persistedWorkspaceChoice
	if json.Unmarshal([]byte(raw), &choice) != nil {
		return false
	}
	switch workspace.Mode(choice.Mode) {
	case workspace.ModeWorkspace:
		if strings.TrimSpace(choice.Root) == "" {
			return false
		}
		canon, cerr := workspace.Canonical(choice.Root)
		if cerr != nil {
			a.sandboxMu.Lock()
			a.sandboxMode = workspace.ModePending
			a.workdir = choice.Root
			a.sandboxCandidate = choice.Root
			a.sandboxNote = "the previously approved workspace is not accessible: " + cerr.Error()
			a.sandboxMu.Unlock()
			return false
		}
		a.sandboxMu.Lock()
		a.sandboxMode = workspace.ModeWorkspace
		a.workdir = canon
		a.sandboxCandidate = canon
		a.sandboxNote = ""
		a.sandboxMu.Unlock()
		return true
	case workspace.ModeNone:
		a.sandboxMu.Lock()
		a.sandboxMode = workspace.ModeNone
		a.workdir = a.noSandboxBaseLocked()
		a.sandboxNote = ""
		a.sandboxMu.Unlock()
		return true
	}
	return false
}

// applyWorkspaceOnStoreOpen runs after a store becomes available (Host start
// or unlock): it restores a persisted choice when no explicit --workspace was
// given, or records an explicit valid workspace choice for the next start.
func (a *api) applyWorkspaceOnStoreOpen(ctx context.Context) {
	a.sandboxMu.RLock()
	explicit := a.sandboxExplicit
	mode := a.sandboxMode
	root := a.workdir
	a.sandboxMu.RUnlock()
	if explicit {
		if mode == workspace.ModeWorkspace {
			a.persistWorkspaceChoice(workspace.ModeWorkspace, root)
		}
		return
	}
	a.restoreWorkspaceChoice(ctx)
}

// sandboxConsentRequest builds the user-facing approval request for the
// one-time workspace sandbox consent.
func sandboxConsentRequest(candidate, note, toolName, description string) approval.Request {
	descriptionText := fmt.Sprintf("Create a workspace sandbox at %s? Approve: confine ordinary file and shell tools to this directory (outside access is denied to them; the *_elevated tools ask for approval before running unsandboxed). Reject: run in NO-SANDBOX mode with unrestricted file and shell access and no path approval.", candidate)
	reason := "No workspace path is configured for this Host."
	if strings.TrimSpace(note) != "" {
		reason = "The configured workspace path is not usable: " + note
	}
	reason += fmt.Sprintf(" The first workspace-scoped call triggered this consent: %s (%s).", toolName, description)
	return approval.Request{
		Tool:        workspaceSandboxTool,
		Action:      workspaceSandboxAction,
		Target:      candidate,
		Workspace:   candidate,
		Description: descriptionText,
		Reason:      reason,
	}
}

// ensureWorkspaceConsent resolves a pending sandbox state before a
// workspace-scoped tool runs. In pending mode it blocks on the turn's approval
// gate (the existing /approval protocol) exactly once:
//
//   - approved: create/normalize the candidate directory and enable workspace mode;
//   - rejected: switch to no-sandbox mode and let the call proceed;
//   - unavailable/closed/canceled: fail closed and stay pending.
//
// It is a no-op when the mode is already workspace or none.
func (a *api) ensureWorkspaceConsent(ctx context.Context, toolName, description string) error {
	mode, candidate, note := a.sandboxState()
	if mode != workspace.ModePending {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req := sandboxConsentRequest(candidate, note, toolName, description)
	err := approval.Ask(ctx, req)
	if err == nil {
		return a.approveWorkspaceSandbox()
	}
	var denied *approval.DeniedError
	if errors.As(err, &denied) {
		a.declineWorkspaceSandbox()
		return nil
	}
	return err
}

// approveWorkspaceSandbox creates the candidate directory if needed and
// enables workspace mode. The user already approved this exact path.
func (a *api) approveWorkspaceSandbox() error {
	mode, candidate, _ := a.sandboxState()
	if mode != workspace.ModePending {
		return nil
	}
	if err := os.MkdirAll(candidate, 0o755); err != nil {
		return fmt.Errorf("cannot create workspace sandbox directory %q: %w", candidate, err)
	}
	root, err := workspace.Canonical(candidate)
	if err != nil {
		return fmt.Errorf("cannot establish workspace sandbox at %q: %w", candidate, err)
	}
	a.sandboxMu.Lock()
	if a.sandboxMode == workspace.ModePending {
		a.sandboxMode = workspace.ModeWorkspace
		a.workdir = root
		a.sandboxCandidate = root
		a.sandboxNote = ""
	}
	a.sandboxMu.Unlock()
	a.persistWorkspaceChoice(workspace.ModeWorkspace, root)
	return nil
}

// declineWorkspaceSandbox switches to no-sandbox mode: file and shell tools
// become unrestricted and no longer ask for path approval.
func (a *api) declineWorkspaceSandbox() {
	a.sandboxMu.Lock()
	if a.sandboxMode == workspace.ModePending {
		a.sandboxMode = workspace.ModeNone
		a.workdir = a.noSandboxBaseLocked()
		a.sandboxNote = ""
	}
	a.sandboxMu.Unlock()
	a.persistWorkspaceChoice(workspace.ModeNone, "")
}

// sandboxGatedRegistry runs the pending-sandbox consent gate before any
// workspace-scoped tool call. It wraps both the parent registry and the child
// subagent file registry so every tool execution path is covered.
type sandboxGatedRegistry struct {
	inner tool.Registry
	api   *api
}

func (g *sandboxGatedRegistry) Definitions() []llm.ToolSpec { return g.inner.Definitions() }

func (g *sandboxGatedRegistry) Execute(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if isWorkspaceScopedTool(name) {
		if desc := tool.Purpose(args); desc != "" {
			if err := g.api.ensureWorkspaceConsent(ctx, name, desc); err != nil {
				return "", err
			}
		}
	}
	return g.inner.Execute(ctx, name, args)
}
