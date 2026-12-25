// Package shell provides the built-in workspace shell tool and its explicit
// elevated (unsandboxed, approval-gated) counterpart shell_elevated.
//
// Commands run with the workspace root (or an approved cwd) as their working
// directory and never receive the host bearer token: childenv.Sanitized drops
// every inherited MOTE_* variable. Workspace-internal commands run
// immediately without approval. A cwd outside the workspace or a command that
// statically references an outside path (absolute path, parent traversal, home
// or environment-variable expansion) is rejected with a sandbox denied error;
// nothing is executed. The model can instead call shell_elevated, which asks
// the user for approval and then runs the same command unsandboxed without the
// boundary check or static scan. That scanner is a path-level heuristic, not
// an OS sandbox: deliberately obfuscated shell expressions can evade it.
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/childenv"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/tool"
	"github.com/qeggs-dev/mote/internal/workspace"
)

// ToolName is the model-visible tool name.
const ToolName = "shell"

// ElevatedToolName is the model-visible explicit unsandboxed shell tool name.
const ElevatedToolName = "shell_elevated"

const (
	// DefaultTimeout is used when timeout_seconds is omitted.
	DefaultTimeout = 30 * time.Second
	// MaxTimeout is the largest accepted timeout_seconds value.
	MaxTimeout = 300 * time.Second
	// DefaultMaxCaptureBytes is the per-stream hard capture limit. Captured
	// bytes up to this limit are saved in full to shell_logs. Exceeding it
	// terminates the command and records truncated=true.
	DefaultMaxCaptureBytes = 4 << 20
	// DefaultPreviewBytes is how much of each captured stream is echoed in the
	// shell tool result. Bytes beyond the preview stay available through
	// read_shell_log.
	DefaultPreviewBytes = 64 * 1024
	// DefaultLogReadLimit is the default per-stream byte limit of read_shell_log.
	DefaultLogReadLimit = 16 * 1024
	// MaxLogReadLimit is the largest accepted read_shell_log limit.
	MaxLogReadLimit = 64 * 1024
)

// LogSink persists captured shell executions. *store.Store satisfies it.
type LogSink interface {
	SaveShellLog(ctx context.Context, entry store.ShellLog) (int64, error)
}

// Tool implements tool.Tool for shell execution.
type Tool struct {
	root           string
	access         workspace.Accessor
	elevated       bool
	defaultTimeout time.Duration
	maxTimeout     time.Duration
	// maxOutputBytes is the per-stream hard capture limit (0 means
	// DefaultMaxCaptureBytes). The name is kept from the first shell release.
	maxOutputBytes int
	previewBytes   int
	logs           LogSink
}

// New returns a shell tool whose workspace root is root. Commands default to
// running with root as their working directory. This constructor keeps the
// standalone, non-persistent behavior used by unit tests; the Host uses
// NewWithLogStore so every executed command is saved to SQLite.
func New(root string) *Tool { return &Tool{root: root} }

// NewWithLogStore returns a shell tool that saves every executed command's
// captured stdout/stderr to logs before returning.
func NewWithLogStore(root string, logs LogSink) *Tool { return &Tool{root: root, logs: logs} }

// NewWithAccess returns a shell tool whose working directory and boundary
// enforcement follow a dynamic access policy. In no-sandbox mode no boundary
// is enforced and no path approval is requested; in pending mode the Host must
// resolve the workspace sandbox consent before the tool runs.
func NewWithAccess(access workspace.Accessor, logs LogSink) *Tool {
	return &Tool{access: access, logs: logs}
}

// Elevated returns a copy of the tool as shell_elevated: in workspace mode
// each call asks the user for approval and then runs the same implementation
// unsandboxed (any cwd, any command, no static scan). In no-sandbox mode it
// runs directly without approval.
func (t *Tool) Elevated() *Tool {
	if t == nil {
		return &Tool{elevated: true}
	}
	cp := *t
	cp.elevated = true
	return &cp
}

// NewElevated returns a standalone elevated shell tool rooted at root.
func NewElevated(root string) *Tool { return New(root).Elevated() }

// NewElevatedWithAccess returns an elevated shell tool backed by logs and a
// dynamic access policy.
func NewElevatedWithAccess(access workspace.Accessor, logs LogSink) *Tool {
	return NewWithAccess(access, logs).Elevated()
}

func (t *Tool) toolName() string {
	if t != nil && t.elevated {
		return ElevatedToolName
	}
	return ToolName
}

// accessRoot returns the base working directory and whether the workspace
// boundary is enforced for this call.
func (t *Tool) accessRoot() (root string, enforced bool, err error) {
	if t == nil {
		return "", false, errors.New("shell: tool is nil")
	}
	if t.access != nil {
		acc := t.access.Current()
		switch acc.Mode {
		case workspace.ModeWorkspace:
			root, err := workspace.Canonical(acc.Root)
			if err != nil {
				return "", false, err
			}
			return root, true, nil
		case workspace.ModeNone:
			base := strings.TrimSpace(acc.Root)
			if base == "" {
				return "", false, errors.New("shell: working directory is required")
			}
			abs, aerr := filepath.Abs(base)
			if aerr != nil {
				return "", false, fmt.Errorf("invalid working directory %q: %w", base, aerr)
			}
			info, serr := os.Stat(abs)
			if serr != nil {
				return "", false, fmt.Errorf("working directory %q is not accessible: %w", base, serr)
			}
			if !info.IsDir() {
				return "", false, fmt.Errorf("working directory %q is not a directory", base)
			}
			return filepath.Clean(abs), false, nil
		case workspace.ModePending:
			return "", false, errors.New("workspace sandbox consent is pending: the Host must resolve the workspace sandbox before this tool can run")
		default:
			return "", false, fmt.Errorf("unknown workspace sandbox mode %q", acc.Mode)
		}
	}
	root, err = workspace.Canonical(t.root)
	if err != nil {
		return "", false, err
	}
	return root, true, nil
}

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
	return DefaultMaxCaptureBytes
}

func (t *Tool) effectivePreview() int {
	if t.previewBytes > 0 {
		return t.previewBytes
	}
	return DefaultPreviewBytes
}

// Definition exposes the shell function schema. description is required and
// every argument description is in English.
func (t *Tool) Definition() llm.ToolSpec {
	description := "Run a shell command in the workspace and return its exit code, stdout and stderr. Normal workspace commands run immediately without approval. A cwd outside the workspace, or a command that explicitly references a path outside it (absolute path, .. traversal, ~ or an environment variable), is rejected with a sandbox denied error before anything runs; use shell_elevated to request user approval to run the command unsandboxed. On Windows the command runs in Windows PowerShell 5.1 via powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE script>, so use PowerShell syntax (Write-Output, Get-ChildItem, Set-Location, ';' statement separators), not cmd.exe syntax; elsewhere it runs via /bin/sh -c. The optional encoding argument (default utf-8) selects how captured stdout/stderr bytes are decoded to UTF-8: on Windows the wrapper sets the console and PowerShell output encoding before running the command, and Go decodes the captured bytes on every platform. stdin is not encoded or decoded. Logs and result previews are always UTF-8. Captured stdout/stderr (up to 4 MiB per stream) are saved to SQLite; the result includes shell_log_id and read_shell_log(id=..., stream=...) pages through the stored text without dumping huge logs. The command is killed after timeout_seconds (default 30, max 300). The external-path check is a heuristic, not an OS sandbox. In no-sandbox mode (when the workspace sandbox was declined) no boundary is enforced: any cwd and any command run without approval and relative paths resolve against the current working directory."
	if t.elevated {
		description = "Elevated (unsandboxed) shell. In workspace mode each call first asks the user for approval; once approved, the command runs WITHOUT the workspace sandbox, the cwd boundary or the static external-path scan, so it may access any path and use any cwd just like shell in no-sandbox mode. It has the same description/command/cwd/timeout_seconds/encoding arguments and the same stdout/stderr capture, encoding handling, SQLite shell_logs logging, shell_log_id/read_shell_log paging, preview truncation, timeout, process-tree termination, context cancellation and sanitized child environment as shell. A rejected or unavailable approval does not start a process. In no-sandbox mode it runs directly without approval."
	}
	return llm.ToolSpec{
		Name:        t.toolName(),
		Description: description,
		Parameters:  json.RawMessage(shellSchemaFor(t.elevated)),
	}
}

type shellArgs struct {
	Description    string `json:"description"`
	Command        string `json:"command"`
	Cwd            string `json:"cwd"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
	Encoding       string `json:"encoding"`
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
	enc, err := lookupOutputEncoding(in.Encoding)
	if err != nil {
		return "", err
	}
	if err := validateShellCommand(command, enc); err != nil {
		return "", err
	}

	root, enforced, err := t.accessRoot()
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

	// In no-sandbox mode the workspace boundary is not enforced: any cwd and
	// any command run without approval. Relative paths resolve against the
	// base working directory returned by accessRoot.
	if enforced {
		if t.elevated {
			// Every elevated call in workspace mode requests elevation. The
			// user decision is the only gate; after approval the command runs
			// unsandboxed through the shared run path.
			reason := "Elevation requested: this command will run WITHOUT the workspace sandbox (unsandboxed) and may access paths outside the workspace or use any cwd."
			if !workspace.Within(root, cwd) {
				reason += " cwd is outside the workspace: " + cwd
			}
			req := approval.Request{
				Tool: t.toolName(), Description: description, Action: "elevated_shell",
				Target: command, Reason: reason, Workspace: root,
			}
			if err := approval.Ask(ctx, req); err != nil {
				return "", err
			}
		} else if !workspace.Within(root, cwd) {
			return "", fmt.Errorf("sandbox denied: cwd %q resolves to %q, outside workspace %q; ordinary shell commands cannot run there. Use shell_elevated to request user approval to run unsandboxed in an outside directory.", strings.TrimSpace(in.Cwd), cwd, root)
		} else if findings := analyzeCommand(root, cwd, command, runtime.GOOS); len(findings) > 0 {
			return "", fmt.Errorf("sandbox denied: command appears to access paths outside workspace %q (%s); ordinary shell commands cannot run with obvious external access. Use shell_elevated to request user approval to run this command unsandboxed, or rewrite it to stay inside the workspace.", root, summarizeFindings(findings))
		}
	}
	// Ordinary workspace-mode shell is enforced by the OS (Windows
	// WRITE_RESTRICTED token for writes/deletes; Linux Landlock for read/write). If the OS boundary cannot be enabled this
	// is fail-closed: never silently fall back to the static scan that just
	// ran above for precise diagnostics.
	var boundary *workspace.OSBoundary
	if enforced && !t.elevated {
		b, berr := workspace.GetOSBoundary(root)
		if berr != nil {
			return "", workspace.SandboxUnavailableError(ToolName, berr)
		}
		boundary = b
	}
	return t.run(ctx, cwd, command, timeout, enc, boundary)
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

// Bytes returns a copy of the captured prefix of the stream.
func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *limitedBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

// run executes one command and renders a model-readable result. Captured
// stdout and stderr (up to the per-stream hard capture limit) are saved to the
// configured log sink before returning, including non-zero exits, timeouts,
// capture truncation and caller cancellation. A caller cancellation still
// returns ctx.Err().
func (t *Tool) run(ctx context.Context, cwd, command string, timeout time.Duration, enc *outputEncoding, boundary *workspace.OSBoundary) (string, error) {
	if enc == nil {
		enc = defaultOutputEncoding()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	captureLimit := t.effectiveMaxOutput()
	stdout := &limitedBuffer{limit: captureLimit}
	stderr := &limitedBuffer{limit: captureLimit}
	var cut atomic.Bool
	overflow := func() {
		cut.Store(true)
		cancel()
	}
	stdout.onOverflow = overflow
	stderr.onOverflow = overflow

	cmd := newShellCommand(command, enc)
	cmd.Dir = cwd
	cmd.Env = childenv.Sanitized(os.Environ(), nil)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Stdin = nil
	cmd.WaitDelay = 2 * time.Second
	if boundary != nil {
		wrapped, werr := boundary.WrapShellCommand(cmd)
		if werr != nil {
			return "", fmt.Errorf("cannot start OS-sandboxed shell: %w", werr)
		}
		cmd = wrapped
	}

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

	killedByTimeout := errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	overflowed := cut.Load()
	canceled := ctx.Err() != nil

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

	// Decode captured bytes to UTF-8 before persisting or previewing them.
	// The capture limit applies to the raw child-process bytes; invalid or
	// cut-off multi-byte sequences are replaced rather than failing the call.
	stdoutData := decodeCaptured(stdout.Bytes(), enc)
	stderrData := decodeCaptured(stderr.Bytes(), enc)
	captureTruncated := stdout.Truncated() || stderr.Truncated()

	// Persist even when the caller cancelled: WithoutCancel detaches the save
	// from the canceled turn context, and a short timeout bounds the write.
	logID, saveErr := int64(0), error(nil)
	if t.logs != nil {
		saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		logID, saveErr = t.logs.SaveShellLog(saveCtx, store.ShellLog{
			Command: command, Cwd: cwd, ExitCode: exitCode, TimedOut: killedByTimeout,
			Truncated: captureTruncated, Stdout: stdoutData, Stderr: stderrData,
			DurationMs: duration.Milliseconds(),
		})
		cancelSave()
	}

	if canceled {
		return "", ctx.Err()
	}

	var b strings.Builder
	fmt.Fprintf(&b, "exit_code: %d\n", exitCode)
	fmt.Fprintf(&b, "duration_ms: %d\n", duration.Milliseconds())
	switch {
	case overflowed:
		fmt.Fprintf(&b, "timed_out: false\nnote: command output exceeded the %d-byte per-stream capture limit; the command was terminated and the captured output was truncated\n", captureLimit)
	case killedByTimeout:
		fmt.Fprintf(&b, "timed_out: true\nnote: command timed out after %s and was terminated\n", timeout)
	default:
		b.WriteString("timed_out: false\n")
	}
	fmt.Fprintf(&b, "encoding: %s\n", enc.Name)
	if t.elevated {
		b.WriteString("elevated: true\n")
	}
	switch {
	case t.logs == nil:
		// Standalone construction without a log sink keeps the legacy result
		// shape and has no shell_log_id to reference.
	case saveErr != nil:
		fmt.Fprintf(&b, "shell_log_id: unavailable\nshell_log_error: %v\n", saveErr)
	default:
		fmt.Fprintf(&b, "shell_log_id: %d\n", logID)
		fmt.Fprintf(&b, "shell_log_view: use read_shell_log(id=%d, stream=\"stdout\"|\"stderr\"|\"both\", offset=0, limit=%d) to page the stored streams (captured bytes: stdout=%d, stderr=%d)\n", logID, DefaultLogReadLimit, len(stdoutData), len(stderrData))
	}
	preview := t.effectivePreview()
	persisted := t.logs != nil && saveErr == nil
	writeStreamPreview(&b, "stdout", stdoutData, preview, logID, persisted, stdout.Truncated(), captureLimit)
	writeStreamPreview(&b, "stderr", stderrData, preview, logID, persisted, stderr.Truncated(), captureLimit)
	_ = waitErr
	return b.String(), nil
}

// writeStreamPreview writes one stdio section of the shell result: up to
// preview captured bytes, followed by truncation notes that point at the full
// stored log when persistence is available.
func writeStreamPreview(b *strings.Builder, name string, data []byte, preview int, logID int64, persisted bool, captureTruncated bool, captureLimit int) {
	fmt.Fprintf(b, "%s:\n", name)
	if len(data) == 0 {
		b.WriteString("(empty)\n")
	} else {
		shown := data
		if preview > 0 && len(shown) > preview {
			shown = utf8Prefix(shown, preview)
		}
		b.Write(shown)
		if len(shown) == 0 {
			// Preview budget smaller than the first UTF-8 rune: keep the
			// truncation note on its own line.
			b.WriteByte('\n')
		} else if shown[len(shown)-1] != '\n' {
			b.WriteByte('\n')
		}
		if len(shown) < len(data) {
			if persisted {
				fmt.Fprintf(b, "[%s preview truncated: showing first %d of %d captured bytes; use read_shell_log(id=%d, stream=%q, offset=%d) to read more]\n", name, len(shown), len(data), logID, name, len(shown))
			} else {
				fmt.Fprintf(b, "[%s preview truncated: showing first %d of %d captured bytes]\n", name, len(shown), len(data))
			}
		}
		if captureTruncated {
			fmt.Fprintf(b, "[%s truncated at %d bytes: per-stream capture limit reached]\n", name, captureLimit)
		}
	}
}

func shellSchemaFor(elevated bool) string {
	if elevated {
		return shellElevatedSchema
	}
	return shellSchema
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
      "description": "Required. Command line to run. Windows: a Windows PowerShell 5.1 script executed via powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE>; use PowerShell syntax (for example Write-Output, Get-ChildItem, Set-Location, semicolon statement separators), not cmd.exe syntax. Elsewhere: /bin/sh -c. It runs with the workspace root as cwd unless cwd is given. Commands that explicitly reference paths outside the workspace are rejected with a sandbox denied error; use shell_elevated to request approval to run unsandboxed. In no-sandbox mode no boundary is enforced."
    },
    "cwd": {
      "type": "string",
      "description": "Optional working directory, relative to the workspace root or an absolute path inside it. Defaults to the workspace root. A directory outside the workspace is rejected with a sandbox denied error; use shell_elevated to request approval to run unsandboxed in any directory. In no-sandbox mode any directory is allowed without approval."
    },
    "timeout_seconds": {
      "type": "integer",
      "description": "Optional timeout in seconds, 1 to 300. Defaults to 30. On timeout the process tree is killed and partial output is returned."
    },
    "encoding": {
      "type": "string",
      "description": "Optional text encoding for the command's stdout and stderr bytes. Defaults to utf-8. Supported names and aliases include utf-8/utf8, utf-16le/utf16le/unicode, utf-16be, utf-32le, utf-32be, ascii/us-ascii, latin1/iso-8859-1, windows-1252, gbk/gb2312/cp936, gb18030, big5, shift_jis/sjis, euc-jp and euc-kr, plus common ISO-8859 and Windows code pages. On Windows PowerShell sets its console and output encoding before running the command; Go decodes the captured bytes on every platform. stdout/stderr stored in shell_logs and returned previews are always UTF-8. stdin is not encoded or decoded. Unsupported names fail before the command starts."
    }
  },
  "required": ["description", "command"],
  "additionalProperties": false
}`

const shellElevatedSchema = `{
  "type": "object",
  "properties": {
    "description": {
      "type": "string",
      "description": "Required. A one-line description of why this elevated shell call is needed (its purpose), shown to the user with the approval request. Non-empty, max 500 characters, no control characters."
    },
    "command": {
      "type": "string",
      "description": "Required. Command line to run unsandboxed after user approval in workspace mode. Windows: a Windows PowerShell 5.1 script executed via powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE> (PowerShell syntax, not cmd.exe syntax); elsewhere: /bin/sh -c. After approval it runs without the workspace boundary or static external-path scan, so it may access any path and use any cwd. In no-sandbox mode it runs directly without approval."
    },
    "cwd": {
      "type": "string",
      "description": "Optional working directory, relative to the workspace root or any absolute path on the machine. Defaults to the workspace root. In workspace mode every shell_elevated call asks the user for approval before running; in no-sandbox mode any directory is allowed without approval."
    },
    "timeout_seconds": {
      "type": "integer",
      "description": "Optional timeout in seconds, 1 to 300. Defaults to 30. On timeout the process tree is killed and partial output is returned."
    },
    "encoding": {
      "type": "string",
      "description": "Optional text encoding for the command's stdout and stderr bytes. Defaults to utf-8. Supported names and aliases include utf-8/utf8, utf-16le/utf16le/unicode, utf-16be, utf-32le, utf-32be, ascii/us-ascii, latin1/iso-8859-1, windows-1252, gbk/gb2312/cp936, gb18030, big5, shift_jis/sjis, euc-jp and euc-kr, plus common ISO-8859 and Windows code pages. On Windows PowerShell sets its console and output encoding before running the command; Go decodes the captured bytes on every platform. stdout/stderr stored in shell_logs and returned previews are always UTF-8. stdin is not encoded or decoded. Unsupported names fail before the command starts."
    }
  },
  "required": ["description", "command"],
  "additionalProperties": false
}`
