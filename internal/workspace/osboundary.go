package workspace

// OS-level workspace boundary integration.
//
// The path and symlink checks in this package remain useful for precise
// diagnostics and for error messages, but they are NOT a security boundary.
// The real boundary is delegated to the operating system:
//
//   - Windows: a WRITE_RESTRICTED restricted token with a per-workspace write
//     capability SID, Low integrity and a Low no-write-up label on the workspace
//     tree, combined with the existing Job Object process-tree containment.
//     This enforces writes/deletes only; reads outside remain guarded by the
//     path checks above (Windows has no OS read isolation in this backend).
//   - Linux: Landlock (unprivileged filesystem access rules) applied inside
//     the sandboxed helper process before any tool code or shell runs.
//
// Workspace mode is fail-closed: if the OS boundary cannot be established,
// ordinary workspace tools return a clear capability error instead of silently
// falling back to path checks. The user can still explicitly pick no-sandbox
// mode (workspace consent rejected) or use the *_elevated tools (approved
// unsandboxed access).
//
// Unit tests run under a deterministic in-process simulation when Go's test
// binary is detected (OS_SANDBOX_TEST_MOCK=1); real OS tests must set
// OS_SANDBOX_REAL=1. Production binaries never enable the simulation.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// OSBoundaryMockEnv explicitly enables the test-only simulated boundary.
	OSBoundaryMockEnv = "OS_SANDBOX_TEST_MOCK"
	// OSBoundaryRealEnv disables the automatic test simulation and requires
	// the real platform primitive. Smoke tests are run with this set to "1".
	// Test-only override names deliberately avoid the MOTE_ prefix so
	// childenv.Sanitized can carry them into e2e child processes.
	OSBoundaryRealEnv = "OS_SANDBOX_REAL"

	osHelperEnv     = "MOTE_OS_SANDBOX_HELPER"
	osHelperRootEnv = "MOTE_OS_SANDBOX_HELPER_ROOT"
	osHelperToolEnv = "MOTE_OS_SANDBOX_HELPER_TOOL"
	osShellSpecEnv  = "MOTE_OS_SANDBOX_SHELL_SPEC"
)

// ErrOSBoundaryUnavailable is wrapped by capability errors returned when the
// OS-level workspace boundary cannot be established.
var ErrOSBoundaryUnavailable = errors.New("OS workspace boundary unavailable")

// OSBoundaryError describes why the OS-level boundary could not be enabled.
type OSBoundaryError struct {
	Mechanism string
	Reason    string
}

func (e *OSBoundaryError) Error() string {
	if e == nil {
		return "OS workspace boundary unavailable"
	}
	mech := e.Mechanism
	if mech == "" {
		mech = "OS sandbox"
	}
	if e.Reason == "" {
		return mech + ": unavailable"
	}
	return mech + ": " + e.Reason
}

func (e *OSBoundaryError) Unwrap() error { return ErrOSBoundaryUnavailable }

// newOSBoundaryError builds a capability error for the platform implementation.
func newOSBoundaryError(mechanism, format string, args ...any) error {
	return &OSBoundaryError{Mechanism: mechanism, Reason: fmt.Sprintf(format, args...)}
}

// SandboxUnavailableError wraps an OS boundary capability failure in the
// model-visible explanation used by ordinary workspace tools. The message
// deliberately tells the model and user how to explicitly choose a different
// route instead of silently weakening the boundary.
func SandboxUnavailableError(tool string, err error) error {
	elevated := tool + "_elevated"
	return fmt.Errorf("sandbox unavailable: OS-level workspace isolation could not be enabled for %s (%v). Ordinary workspace tools fail closed and will NOT fall back to path checks or a static scan. To proceed explicitly, reject/disable the workspace sandbox to use no-sandbox mode, or call %s to request user approval for an unsandboxed operation.", tool, err, elevated)
}

// OSBoundary is an initialized OS-enforced workspace boundary for one root.
type OSBoundary struct {
	root      string
	simulated bool
	state     *osBoundaryState
}

// Root returns the canonical workspace root this boundary confines access to.
func (b *OSBoundary) Root() string {
	if b == nil {
		return ""
	}
	return b.root
}

// Mechanism returns a short human-readable description of the OS primitive.
func (b *OSBoundary) Mechanism() string {
	if b == nil {
		return ""
	}
	if b.simulated {
		return "simulated test boundary (test-only)"
	}
	if b.state == nil {
		return "OS sandbox"
	}
	return b.state.mechanism()
}

// Simulated reports whether this is the test-only in-process simulation.
func (b *OSBoundary) Simulated() bool { return b != nil && b.simulated }

// Close releases OS resources held by this boundary. It is safe to call on a
// simulated boundary or more than once.
func (b *OSBoundary) Close() {
	if b == nil || b.state == nil {
		return
	}
	b.state.close()
}

// OSBoundaryCache returns the process-wide cached boundary for root.
var osBoundaryCache = struct {
	sync.Mutex
	entries map[string]osBoundaryEntry
}{entries: map[string]osBoundaryEntry{}}

type osBoundaryEntry struct {
	b   *OSBoundary
	err error
}

func isGoTestBinary() bool {
	base := strings.ToLower(filepath.Base(os.Args[0]))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// useSimulatedOSBoundary reports whether the test-only simulation applies.
// Production binaries (not *.test) never simulate, even if the env var is
// present accidentally; setting OS_SANDBOX_REAL=1 opts a test binary out.
func useSimulatedOSBoundary() bool {
	if os.Getenv(OSBoundaryRealEnv) == "1" {
		return false
	}
	// Explicit test override (set by init below for go test binaries and
	// inherited by e2e child processes). Production never sets this.
	if os.Getenv(OSBoundaryMockEnv) == "1" {
		return true
	}
	if !isGoTestBinary() {
		return false
	}
	return os.Getenv(OSBoundaryMockEnv) != "0"
}

func init() {
	// Make go test (including e2e tests that spawn a built mote binary from a
	// test binary) deterministic in environments where the OS primitive cannot
	// be exercised. Real smoke tests set OS_SANDBOX_REAL=1.
	if isGoTestBinary() && os.Getenv(OSBoundaryRealEnv) != "1" && os.Getenv(OSBoundaryMockEnv) == "" {
		_ = os.Setenv(OSBoundaryMockEnv, "1")
	}
	// A sandboxed shell wrapper re-execs this binary with this marker. It must
	// be handled before any package main/test logic runs.
	if os.Getenv(osHelperEnv) == "shell" {
		runShellHelperAndExit()
	}
}

// NewOSBoundary creates a fresh boundary for root (not cached). In test
// binaries without OS_SANDBOX_REAL=1 it returns the simulated boundary.
func NewOSBoundary(root string) (*OSBoundary, error) {
	canon, err := Canonical(root)
	if err != nil {
		return nil, err
	}
	if useSimulatedOSBoundary() {
		return &OSBoundary{root: canon, simulated: true}, nil
	}
	state, err := newPlatformOSBoundary(canon)
	if err != nil {
		return nil, err
	}
	return &OSBoundary{root: canon, state: state}, nil
}

// GetOSBoundary returns the cached boundary for root, initializing the real OS
// primitive (or the test simulation) on first use. Capability errors are cached
// per root so repeated tool calls fail fast with the same clear explanation.
func GetOSBoundary(root string) (*OSBoundary, error) {
	canon, err := Canonical(root)
	if err != nil {
		return nil, err
	}
	osBoundaryCache.Lock()
	defer osBoundaryCache.Unlock()
	if ent, ok := osBoundaryCache.entries[canon]; ok {
		return ent.b, ent.err
	}
	b, err := NewOSBoundary(canon)
	osBoundaryCache.entries[canon] = osBoundaryEntry{b: b, err: err}
	return b, err
}

// CloseOSBoundaries closes and clears all cached boundaries. Host shutdown and
// tests can call it to release OS boundary tokens deterministically.
func CloseOSBoundaries() {
	osBoundaryCache.Lock()
	defer osBoundaryCache.Unlock()
	for _, ent := range osBoundaryCache.entries {
		if ent.b != nil {
			ent.b.Close()
		}
	}
	osBoundaryCache.entries = map[string]osBoundaryEntry{}
}

// ResetOSBoundaryCache clears the cache without closing boundaries. It is
// mainly useful for tests that change the simulated/real mode.
func ResetOSBoundaryCache() {
	osBoundaryCache.Lock()
	defer osBoundaryCache.Unlock()
	osBoundaryCache.entries = map[string]osBoundaryEntry{}
}

// ---- sandboxed helper process protocol ----

type osHelperHandler func(ctx context.Context, root, tool string, args json.RawMessage) (string, error)

var osHelperRegistry = struct {
	sync.Mutex
	handlers map[string]osHelperHandler
}{handlers: map[string]osHelperHandler{}}

// RegisterOSHelperHandler registers the in-sandbox tool executor for an owner
// ("files" or "search"). Tool packages call this from init and then invoke
// HelperMainIfRequested so a helper re-exec of the same binary can serve the
// request inside the OS boundary.
func RegisterOSHelperHandler(owner string, fn osHelperHandler) {
	osHelperRegistry.Lock()
	defer osHelperRegistry.Unlock()
	osHelperRegistry.handlers[owner] = fn
}

func lookupOSHelperHandler(owner string) osHelperHandler {
	osHelperRegistry.Lock()
	defer osHelperRegistry.Unlock()
	return osHelperRegistry.handlers[owner]
}

type osHelperResponse struct {
	Content string `json:"content,omitempty"`
	Error   string `json:"error,omitempty"`
}

// HelperMainIfRequested implements the files/search helper re-exec entrypoint.
// When the process was launched by OSBoundary.ExecuteTool for owner, it applies
// the self-boundary (Linux Landlock), runs the registered handler, writes one
// JSON response on stdout and exits. Otherwise it returns immediately.
func HelperMainIfRequested(owner string) {
	if os.Getenv(osHelperEnv) != owner {
		return
	}
	respond := func(resp osHelperResponse) {
		data, _ := json.Marshal(resp)
		_, _ = os.Stdout.Write(append(data, '\n'))
	}
	root := os.Getenv(osHelperRootEnv)
	if err := applySelfOSBoundary(root); err != nil {
		respond(osHelperResponse{Error: "OS sandbox helper: " + err.Error()})
		os.Exit(1)
	}
	fn := lookupOSHelperHandler(owner)
	if fn == nil {
		respond(osHelperResponse{Error: "OS sandbox helper: no handler registered for " + owner})
		os.Exit(1)
	}
	toolName := os.Getenv(osHelperToolEnv)
	args, err := io.ReadAll(io.LimitReader(os.Stdin, 64<<20))
	if err != nil {
		respond(osHelperResponse{Error: "OS sandbox helper: read request: " + err.Error()})
		os.Exit(1)
	}
	content, err := fn(context.Background(), root, toolName, json.RawMessage(args))
	if err != nil {
		respond(osHelperResponse{Error: err.Error()})
		os.Exit(0)
	}
	respond(osHelperResponse{Content: content})
	os.Exit(0)
}

// ExecuteTool runs one ordinary files/search tool inside the OS boundary via a
// re-exec of the current executable. The helper process is sandboxed before it
// reads tool arguments or touches the filesystem. In the test simulation the
// registered handler runs in-process (test-only; never in production).
func (b *OSBoundary) ExecuteTool(ctx context.Context, owner, toolName string, args json.RawMessage) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if b == nil {
		return "", errors.New("os sandbox: boundary is nil")
	}
	if b.simulated {
		fn := lookupOSHelperHandler(owner)
		if fn == nil {
			return "", fmt.Errorf("os sandbox simulation: no handler registered for %s", owner)
		}
		return fn(ctx, b.root, toolName, args)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("os sandbox helper executable: %w", err)
	}
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(),
		osHelperEnv+"="+owner,
		osHelperRootEnv+"="+b.root,
		osHelperToolEnv+"="+toolName,
	)
	cmd.Stdin = bytes.NewReader(args)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := b.state.prepareHelperCommand(cmd); err != nil {
		return "", fmt.Errorf("os sandbox helper: %w", err)
	}
	runErr := cmd.Run()
	var resp osHelperResponse
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &resp); err != nil {
		if runErr != nil {
			return "", fmt.Errorf("os sandbox helper failed: %w: %s", runErr, strings.TrimSpace(stderr.String()))
		}
		return "", fmt.Errorf("os sandbox helper returned an invalid response: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if resp.Error != "" {
		return "", errors.New(resp.Error)
	}
	if runErr != nil {
		return "", fmt.Errorf("os sandbox helper failed: %w: %s", runErr, strings.TrimSpace(stderr.String()))
	}
	return resp.Content, nil
}

// WrapShellCommand returns a command that runs original inside the OS boundary.
// Windows sets the restricted token on the existing command (preserving the
// PowerShell wrapper, Job Object creation flags and pipes); Linux replaces the
// command with a re-exec of the current binary that applies Landlock and then
// syscall.Exec's the original shell command. The simulated test boundary leaves
// the command untouched (test-only).
func (b *OSBoundary) WrapShellCommand(original *exec.Cmd) (*exec.Cmd, error) {
	if original == nil {
		return nil, errors.New("os sandbox: nil shell command")
	}
	if b == nil || b.simulated {
		return original, nil
	}
	return b.state.wrapShellCommand(original)
}
