// Package shell provides the built-in workspace shell tool.
//
// Commands run with the workspace root (or an approved cwd) as their working
// directory and never receive the host bearer token: childenv.Sanitized drops
// every inherited MOTE_* variable. Workspace-internal commands run
// immediately. A cwd outside the workspace or a command that statically
// references an outside path (absolute path, parent traversal, home or
// environment-variable expansion) pauses for the turn's approval gate before
// anything is executed. That scanner is a path-level heuristic, not an OS
// sandbox: deliberately obfuscated shell expressions can evade it.
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/childenv"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// ToolName is the model-visible tool name.
const ToolName = "shell"

const (
	// DefaultTimeout is used when timeout_seconds is omitted.
	DefaultTimeout = 30 * time.Second
	// MaxTimeout is the largest accepted timeout_seconds value.
	MaxTimeout = 300 * time.Second
	// DefaultMaxOutputBytes is the per-stream capture limit.
	DefaultMaxOutputBytes = 64 * 1024
)

// Tool implements tool.Tool for shell execution.
type Tool struct {
	root           string
	defaultTimeout time.Duration
	maxTimeout     time.Duration
	maxOutputBytes int
}

// New returns a shell tool whose workspace root is root. Commands default to
// running with root as their working directory.
func New(root string) *Tool { return &Tool{root: root} }

func (t *Tool) effectiveDefaultTimeout() time.Duration {
	if t.defaultTimeout > 0 {
		return t.defaultTimeout
	}
	return DefaultTimeout
}

func (t *Tool) effectiveMaxTimeout() time.Duration {
	if t.maxTimeout > 0 {
		return t.maxTimeout
	}
	return MaxTimeout
}

func (t *Tool) effectiveMaxOutput() int {
	if t.maxOutputBytes > 0 {
		return t.maxOutputBytes
	}
	return DefaultMaxOutputBytes
}

// Definition exposes the shell function schema. description is required and
// every argument description is in English.
func (t *Tool) Definition() llm.ToolSpec {
	return llm.ToolSpec{
		Name:        ToolName,
		Description: "Run a shell command in the workspace and return its exit code, stdout and stderr. Normal workspace commands run immediately. A cwd outside the workspace, or a command that explicitly references a path outside it (absolute path, .. traversal, ~ or an environment variable), asks the user for approval before running. The command runs via cmd.exe /d /s /c on Windows and /bin/sh -c elsewhere. Output is truncated and the command is killed after timeout_seconds. The external-path check is a heuristic, not an OS sandbox.",
		Parameters:  json.RawMessage(shellSchema),
	}
}

type shellArgs struct {
	Description    string `json:"description"`
	Command        string `json:"command"`
	Cwd            string `json:"cwd"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
}

// Execute validates args, asks for approval when the operation reaches outside
// the workspace, runs the command and returns readable exit/output text. A
// non-zero exit is a normal result; only cancellation and gate failures are
// Go errors.
func (t *Tool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	description, err := tool.RequireDescription(args)
	if err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	var in shellArgs
	if err := json.Unmarshal(trimmed, &in); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	command := strings.TrimSpace(in.Command)
	if command == "" {
		return "", errors.New("command is required and must not be empty")
	}
	if strings.IndexByte(command, 0) >= 0 {
		return "", errors.New("command contains a NUL byte")
	}

	root, err := workspace.Canonical(t.root)
	if err != nil {
		return "", err
	}
	cwd := root
	if raw := strings.TrimSpace(in.Cwd); raw != "" {
		resolved, rerr := workspace.Resolve(root, raw)
		if rerr != nil {
			return "", fmt.Errorf("cannot resolve cwd %q: %w", raw, rerr)
		}
		info, serr := os.Stat(resolved)
		if serr != nil {
			return "", fmt.Errorf("cwd %q is not accessible: %w", raw, serr)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("cwd %q is not a directory", raw)
		}
		cwd = resolved
	}

	timeout := t.effectiveDefaultTimeout()
	maxSeconds := int(t.effectiveMaxTimeout() / time.Second)
	if in.TimeoutSeconds != nil {
		if *in.TimeoutSeconds < 1 || *in.TimeoutSeconds > maxSeconds {
			return "", fmt.Errorf("timeout_seconds must be between 1 and %d", maxSeconds)
		}
		timeout = time.Duration(*in.TimeoutSeconds) * time.Second
	}

	cwdOutside := !workspace.Within(root, cwd)
	if cwdOutside {
		req := approval.Request{
			Tool: ToolName, Description: description, Action: "shell",
			Target: command, Reason: "cwd is outside the workspace: " + cwd, Workspace: root,
		}
		if err := approval.Ask(ctx, req); err != nil {
			return "", err
		}
	} else if findings := analyzeCommand(root, cwd, command, runtime.GOOS); len(findings) > 0 {
		req := approval.Request{
			Tool: ToolName, Description: description, Action: "shell",
			Target: command, Reason: summarizeFindings(findings), Workspace: root,
		}
		if err := approval.Ask(ctx, req); err != nil {
			return "", err
		}
	}
	return t.run(ctx, cwd, command, timeout)
}

// summarizeFindings caps the displayed reason so a token-heavy command does
// not produce an unbounded approval card.
func summarizeFindings(findings []string) string {
	const maxShown = 3
	shown := findings
	if len(shown) > maxShown {
		shown = shown[:maxShown]
	}
	reason := strings.Join(shown, "; ")
	if len(findings) > maxShown {
		reason += fmt.Sprintf(" (+%d more)", len(findings)-maxShown)
	}
	if len(reason) > 800 {
		reason = reason[:800] + "…"
	}
	return reason
}

// limitedBuffer keeps the first limit bytes of a stream, counts the rest and
// signals overflow once. It always reports the full write so the child's pipe
// keeps draining.
type limitedBuffer struct {
	mu         sync.Mutex
	buf        bytes.Buffer
	limit      int
	total      int64
	truncated  bool
	overflowed bool
	onOverflow func()
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	b.total += int64(len(p))
	if room := b.limit - b.buf.Len(); room > 0 {
		n := len(p)
		if n > room {
			n = room
		}
		_, _ = b.buf.Write(p[:n])
	}
	fire := false
	if b.total > int64(b.limit) {
		b.truncated = true
		if !b.overflowed {
			b.overflowed = true
			fire = true
		}
	}
	cb := b.onOverflow
	b.mu.Unlock()
	if fire && cb != nil {
		cb()
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

// run executes one command and renders a model-readable result.
func (t *Tool) run(ctx context.Context, cwd, command string, timeout time.Duration) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout := &limitedBuffer{limit: t.effectiveMaxOutput()}
	stderr := &limitedBuffer{limit: t.effectiveMaxOutput()}
	var cut atomic.Bool
	overflow := func() {
		cut.Store(true)
		cancel()
	}
	stdout.onOverflow = overflow
	stderr.onOverflow = overflow

	cmd := newShellCommand(command)
	cmd.Dir = cwd
	cmd.Env = childenv.Sanitized(os.Environ(), nil)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = nil
	cmd.WaitDelay = 2 * time.Second

	started := time.Now()
	pt, err := startProcessTree(cmd)
	if err != nil {
		return "", fmt.Errorf("cannot start shell: %w", err)
	}
	// Kill the whole process tree (not just the direct shell) when runCtx ends.
	stop := make(chan struct{})
	killDone := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			pt.Kill()
			close(killDone)
		case <-stop:
		}
	}()
	waitErr := cmd.Wait()
	if runCtx.Err() != nil {
		select {
		case <-killDone:
		case <-time.After(2 * time.Second):
		}
	} else {
		close(stop)
	}
	pt.Close()
	duration := time.Since(started)

	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Give the tree-killer a brief moment to finish after Wait returned.
	killedByTimeout := errors.Is(runCtx.Err(), context.DeadlineExceeded)
	overflowed := cut.Load()

	exitCode := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = -1
		}
		if killedByTimeout || overflowed {
			exitCode = -1
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "exit_code: %d\n", exitCode)
	fmt.Fprintf(&b, "duration_ms: %d\n", duration.Milliseconds())
	switch {
	case overflowed:
		fmt.Fprintf(&b, "timed_out: false\nnote: command output exceeded the %d-byte per-stream limit; the command was terminated and output was truncated\n", t.effectiveMaxOutput())
	case killedByTimeout:
		fmt.Fprintf(&b, "timed_out: true\nnote: command timed out after %s and was terminated\n", timeout)
	default:
		b.WriteString("timed_out: false\n")
	}
	b.WriteString("stdout:\n")
	if s := stdout.String(); s != "" {
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	} else {
		b.WriteString("(empty)\n")
	}
	if stdout.Truncated() {
		fmt.Fprintf(&b, "[stdout truncated at %d bytes]\n", t.effectiveMaxOutput())
	}
	b.WriteString("stderr:\n")
	if s := stderr.String(); s != "" {
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	} else {
		b.WriteString("(empty)\n")
	}
	if stderr.Truncated() {
		fmt.Fprintf(&b, "[stderr truncated at %d bytes]\n", t.effectiveMaxOutput())
	}
	_ = waitErr
	return b.String(), nil
}

const shellSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this shell call is needed (its purpose), used for audit and shown to the user. Non-empty, max 500 characters, no control characters."
    },
    "command": {
      "type": "string",
      "description": "Required. Command line to run (cmd.exe /d /s /c on Windows, /bin/sh -c elsewhere). It runs with the workspace root as cwd unless cwd is given. Commands that explicitly reference paths outside the workspace require user approval first."
    },
    "cwd": {
      "type": "string",
      "description": "Optional working directory, relative to the workspace root or an absolute path inside it. Defaults to the workspace root. A directory outside the workspace requires user approval."
    },
    "timeout_seconds": {
      "type": "integer",
      "description": "Optional timeout in seconds, 1 to 300. Defaults to 30. On timeout the process tree is killed and partial output is returned."
    }
  },
  "required": ["description", "command"],
  "additionalProperties": false
}`
