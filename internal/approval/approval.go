// Package approval implements mote's per-turn human approval gate.
//
// Workspace-internal ordinary tool operations run without asking; ordinary
// tools denied at the workspace boundary never build a Request. Explicit
// elevated (*_elevated) tools that ask to run unsandboxed, and the one-time
// pending workspace sandbox consent, build a Request and call Ask with the
// turn context. The Host binds one Gate to every active turn through
// WithApprover, so elevated file/search/shell tools and tools run by a
// subagent all surface their request on the same session UI. A Gate holds at
// most one pending request at a time and delivers each decision exactly once.
package approval

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Request describes one operation that needs the user's decision. ID is
// assigned by the Gate. Description is mandatory and carries the model's
// required description argument for the tool call.
type Request struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Reason      string `json:"reason,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}

// Approver asks the user to approve or reject an operation. Ask must block
// until the request is decided, canceled with ctx, or the approver is closed.
// A nil return means approved; a *DeniedError means the user rejected it;
// context.Canceled/DeadlineExceeded means the request was canceled.
type Approver interface {
	Ask(ctx context.Context, req Request) error
}

type approverKey struct{}

// WithApprover binds a per-turn Approver to ctx. Tools look it up with
// FromContext (or call Ask) instead of holding a Host reference.
func WithApprover(ctx context.Context, a Approver) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, approverKey{}, a)
}

// FromContext returns the Approver bound to ctx, or nil.
func FromContext(ctx context.Context) Approver {
	if ctx == nil {
		return nil
	}
	a, _ := ctx.Value(approverKey{}).(Approver)
	return a
}

// ErrUnavailable is returned (wrapped in *UnavailableError) when a tool needs
// approval but the context has no Approver bound.
var ErrUnavailable = errors.New("approval unavailable")

// UnavailableError means a tool attempted an outside-workspace operation
// without an approval channel. It is a denial, never an implicit approval.
type UnavailableError struct {
	Request Request
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("approval required for tool %q (%s) but no approver is available: %s; target: %s",
		e.Request.Tool, e.Request.Action, e.Request.Description, e.Request.Target)
}

func (e *UnavailableError) Unwrap() error { return ErrUnavailable }

// ErrDenied is wrapped by *DeniedError.
var ErrDenied = errors.New("approval denied")

// DeniedError is the tool-visible error after the user rejects a request. It
// names the description and target so the model can revise its plan.
type DeniedError struct {
	Request Request
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("approval denied by user: tool %q (%s): %s; target: %s",
		e.Request.Tool, e.Request.Action, e.Request.Description, e.Request.Target)
}

func (e *DeniedError) Unwrap() error { return ErrDenied }

// Ask is the convenience entry point used by tools. It validates that the
// request carries a description and looks the turn Approver up in ctx.
func Ask(ctx context.Context, req Request) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(req.Description) == "" {
		return errors.New("approval: description is required")
	}
	a := FromContext(ctx)
	if a == nil {
		return &UnavailableError{Request: req}
	}
	return a.Ask(ctx, req)
}

// Gate owns the one pending approval of an active turn.
type Gate struct {
	workspace string

	mu      sync.Mutex
	seq     uint64
	pending *waiter
	closed  bool
}

type waiter struct {
	req      Request
	done     chan struct{}
	approved bool
	closed   bool
}

// Gate errors. Host handlers map ErrNoPending and ErrStaleID to HTTP 409.
var (
	ErrNoPending  = errors.New("no pending approval for this session")
	ErrStaleID    = errors.New("approval id is stale or does not match the pending request")
	ErrGateClosed = errors.New("approval gate is closed")
	ErrBusy       = errors.New("another approval is already pending for this turn")
)

// NewGate returns an empty gate. workspace is copied into requests that leave
// Workspace empty so UIs always have the workspace path to display.
func NewGate(workspace string) *Gate { return &Gate{workspace: workspace} }

func newRequestID(seq uint64) string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return fmt.Sprintf("apr-%d-%s", seq, hex.EncodeToString(b[:]))
	}
	return fmt.Sprintf("apr-%d", seq)
}

// Ask publishes req as the turn's pending approval and blocks until it is
// decided, ctx is canceled, or the gate is closed. Only one request can be
// pending per turn; a concurrent Ask returns ErrBusy.
func (g *Gate) Ask(ctx context.Context, req Request) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(req.Description) == "" {
		return errors.New("approval: description is required")
	}
	if req.Workspace == "" {
		req.Workspace = g.workspace
	}

	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return ErrGateClosed
	}
	if g.pending != nil {
		g.mu.Unlock()
		return ErrBusy
	}
	g.seq++
	req.ID = newRequestID(g.seq)
	w := &waiter{req: req, done: make(chan struct{})}
	g.pending = w
	g.mu.Unlock()

	select {
	case <-w.done:
	case <-ctx.Done():
		g.mu.Lock()
		if g.pending == w {
			g.pending = nil
		}
		g.mu.Unlock()
		return ctx.Err()
	}

	g.mu.Lock()
	approved, closed := w.approved, w.closed
	g.mu.Unlock()
	if closed {
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrGateClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if approved {
		return nil
	}
	return &DeniedError{Request: req}
}

// Pending returns a copy of the current pending request, or nil.
func (g *Gate) Pending() *Request {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil {
		return nil
	}
	cp := g.pending.req
	return &cp
}

// Decide resolves the pending request whose id matches. A decision is accepted
// exactly once: after that Decide returns ErrNoPending, and an id that does not
// match the current pending request returns ErrStaleID without resolving it.
func (g *Gate) Decide(id string, approve bool) error {
	id = strings.TrimSpace(id)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return ErrGateClosed
	}
	if g.pending == nil {
		return ErrNoPending
	}
	if id == "" || g.pending.req.ID != id {
		return ErrStaleID
	}
	w := g.pending
	g.pending = nil
	w.approved = approve
	close(w.done)
	return nil
}

// Close ends the gate: any blocked Ask returns ErrGateClosed and later asks
// refuse. It is idempotent and called when the active turn is unregistered.
func (g *Gate) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return
	}
	g.closed = true
	if g.pending != nil {
		w := g.pending
		g.pending = nil
		w.closed = true
		close(w.done)
	}
}
