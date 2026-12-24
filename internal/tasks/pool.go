// Package tasks implements mote's Host-level bounded task pool.
//
// Every ordinary (foreground) model tool call is submitted here and the agent
// implicitly waits for its result. async_run submits a background task that
// keeps running after the originating SendMessage request returns. Tasks live
// only in Host memory: a Host restart drops the whole table, and Host shutdown
// cancels every queued or running task.
package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Task-control tool names. These tools are executed inline by the agent loop
// (never as pooled tasks themselves) and are refused as async_run targets so a
// background task can never wait on itself.
const (
	AsyncRunToolName   = "async_run"
	WaitTaskToolName   = "wait_task"
	TaskStatusToolName = "task_status"
	TaskListToolName   = "task_list"
	CancelTaskToolName = "cancel_task"
)

// ControlToolNames lists the task-control tools in display order.
func ControlToolNames() []string {
	return []string{AsyncRunToolName, WaitTaskToolName, TaskStatusToolName, TaskListToolName, CancelTaskToolName}
}

// IsControlTool reports whether name is one of the task-control tools.
func IsControlTool(name string) bool {
	switch name {
	case AsyncRunToolName, WaitTaskToolName, TaskStatusToolName, TaskListToolName, CancelTaskToolName:
		return true
	}
	return false
}

// Status is the lifecycle state of one task.
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// Terminal reports whether the status is final (the task will not change
// again).
func (s Status) Terminal() bool {
	switch s {
	case StatusSucceeded, StatusFailed, StatusCancelled:
		return true
	}
	return false
}

// Default pool limits. They bound both concurrency (and its FIFO queue) and
// how many finished tasks/results are retained in Host memory.
const (
	DefaultMaxConcurrent  = 8
	DefaultMaxQueued      = 64
	DefaultMaxRetained    = 256
	DefaultMaxResultBytes = 4 << 20
)

// ErrQueueFull is returned by Submit when every concurrency slot is busy and
// the waiting queue has reached its configured bound.
var ErrQueueFull = errors.New("task queue is full")

// ErrClosed is returned by Submit after Shutdown has begun.
var ErrClosed = errors.New("task pool is shut down")

// ErrNotFound is wrapped by errors returned for unknown task ids.
var ErrNotFound = errors.New("unknown task id")

// Options configures a Pool. Zero values use the package defaults.
type Options struct {
	MaxConcurrent  int
	MaxQueued      int
	MaxRetained    int
	MaxResultBytes int
}

// Request describes one tool call submitted to the pool.
type Request struct {
	// Tool is the model-visible name of the target tool.
	Tool string
	// Description is the target call's validated purpose (used by task
	// listings and by wait_task to reproduce the target Purpose line).
	Description string
	// SessionID is the session that submitted the call (for task_list filters).
	SessionID string
	// Background detaches the task from the submitting context: the task keeps
	// running after the originating HTTP request/turn ends. Context values
	// (notably the approval gate) are preserved.
	Background bool
	// Run executes the tool call. It observes the task context (cancellation
	// from the caller, cancel_task, or Host shutdown).
	Run func(ctx context.Context) (string, error)
}

// Snapshot is an immutable view of one task, safe to hand to callers.
type Snapshot struct {
	ID          string    `json:"id"`
	Tool        string    `json:"tool"`
	Description string    `json:"description,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Background  bool      `json:"background"`
	Status      Status    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	StartedAt   time.Time `json:"started_at,omitempty"`
	FinishedAt  time.Time `json:"finished_at,omitempty"`
	DurationMs  int64     `json:"duration_ms"`
	Error       string    `json:"error,omitempty"`
	ResultChars int       `json:"result_chars,omitempty"`
}

// Result is the final outcome of a task. Content is set when Status is
// StatusSucceeded; Error is set when Status is StatusFailed or StatusCancelled.
type Result struct {
	ID       string
	Tool     string
	Status   Status
	Content  string
	Error    string
	Duration time.Duration
}

// CancelOutcome reports what Cancel did.
type CancelOutcome struct {
	Snapshot Snapshot
	// Changed is true when this call requested cancellation of a queued or
	// running task. It is false for already-terminal tasks (a no-op).
	Changed bool
}

type task struct {
	id              string
	ctx             context.Context
	tool            string
	description     string
	sessionID       string
	background      bool
	nested          bool
	status          Status
	createdAt       time.Time
	startedAt       time.Time
	finishedAt      time.Time
	content         string
	errText         string
	run             func(ctx context.Context) (string, error)
	cancel          context.CancelFunc
	stopWatch       func() bool
	done            chan struct{}
	cancelRequested bool
}

type poolOptions struct {
	maxConcurrent  int
	maxQueued      int
	maxRetained    int
	maxResultBytes int
}

// Pool is a concurrency-safe bounded task executor. The zero value is not
// usable; construct one with New.
type Pool struct {
	mu     sync.Mutex
	opts   poolOptions
	tasks  map[string]*task
	order  []string
	queue  []*task
	active int
	seq    uint64
	closed bool

	rootCtx    context.Context
	rootCancel context.CancelFunc
	wg         sync.WaitGroup
}

// New returns a task pool configured by opts. Non-positive limits fall back
// to the package defaults.
func New(opts Options) *Pool {
	resolved := poolOptions{maxConcurrent: opts.MaxConcurrent, maxQueued: opts.MaxQueued, maxRetained: opts.MaxRetained, maxResultBytes: opts.MaxResultBytes}
	if resolved.maxConcurrent <= 0 {
		resolved.maxConcurrent = DefaultMaxConcurrent
	}
	if resolved.maxQueued <= 0 {
		resolved.maxQueued = DefaultMaxQueued
	}
	if resolved.maxRetained <= 0 {
		resolved.maxRetained = DefaultMaxRetained
	}
	if resolved.maxResultBytes <= 0 {
		resolved.maxResultBytes = DefaultMaxResultBytes
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &Pool{opts: resolved, tasks: map[string]*task{}, rootCtx: rootCtx, rootCancel: rootCancel}
}

type taskContextKey struct{}

// WithTaskContext marks ctx as the execution context of a running task. A
// foreground Submit from such a context is a nested call (for example a
// subagent's file read) and does not consume a second concurrency slot, which
// keeps a full pool from deadlocking against its own children. Background
// submissions always queue normally.
func WithTaskContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, taskContextKey{}, true)
}

func hasTaskContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	marker, _ := ctx.Value(taskContextKey{}).(bool)
	return marker
}

// Submit registers a task and either starts it immediately or appends it to
// the FIFO queue. It returns as soon as the task is recorded.
func (p *Pool) Submit(ctx context.Context, req Request) (Snapshot, error) {
	if p == nil {
		return Snapshot{}, errors.New("task: pool is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(req.Tool) == "" {
		return Snapshot{}, errors.New("task: tool name is required")
	}
	if req.Run == nil {
		return Snapshot{}, errors.New("task: run function is required")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return Snapshot{}, ErrClosed
	}
	nested := !req.Background && hasTaskContext(ctx)
	if !nested && p.active >= p.opts.maxConcurrent && len(p.queue) >= p.opts.maxQueued {
		p.mu.Unlock()
		return Snapshot{}, fmt.Errorf("%w (limit %d; wait for running tasks to finish)", ErrQueueFull, p.opts.maxQueued)
	}
	p.seq++
	now := time.Now()
	t := &task{id: fmt.Sprintf("task-%d", p.seq), tool: req.Tool, description: req.Description, sessionID: req.SessionID, background: req.Background, nested: nested, status: StatusQueued, createdAt: now, done: make(chan struct{}), run: req.Run}
	var taskCtx context.Context
	if req.Background {
		// Keep context values (the approval gate) but drop cancellation and any
		// deadline of the originating request.
		taskCtx, t.cancel = context.WithCancel(context.WithoutCancel(ctx))
	} else {
		taskCtx, t.cancel = context.WithCancel(ctx)
	}
	t.ctx = taskCtx
	t.stopWatch = context.AfterFunc(p.rootCtx, t.cancel)
	p.tasks[t.id] = t
	p.order = append(p.order, t.id)
	p.pruneLocked()

	if nested || (p.active < p.opts.maxConcurrent && len(p.queue) == 0) {
		if !nested {
			p.active++
		}
		p.startLocked(t, taskCtx)
	} else {
		p.queue = append(p.queue, t)
	}
	snap := snapshotOf(t)
	p.mu.Unlock()
	return snap, nil
}

// startLocked transitions a task to running and spawns its goroutine. The
// caller must hold p.mu and must have accounted for the concurrency slot.
func (p *Pool) startLocked(t *task, taskCtx context.Context) {
	t.status = StatusRunning
	t.startedAt = time.Now()
	p.wg.Add(1)
	go p.run(t, taskCtx)
}

func (p *Pool) run(t *task, ctx context.Context) {
	defer p.wg.Done()
	ctx = WithTaskContext(ctx)
	content, err := invoke(ctx, t.run)

	p.mu.Lock()
	if t.stopWatch != nil {
		t.stopWatch()
	}
	cancelled := t.cancelRequested || ctx.Err() != nil
	switch {
	case cancelled:
		t.status = StatusCancelled
		if err != nil {
			t.errText = err.Error()
		} else if ctx.Err() != nil {
			t.errText = ctx.Err().Error()
		} else {
			t.errText = "cancelled"
		}
	case err != nil:
		t.status = StatusFailed
		t.errText = truncateText(err.Error(), p.opts.maxResultBytes)
	default:
		t.status = StatusSucceeded
		t.content = truncateText(content, p.opts.maxResultBytes)
	}
	t.finishedAt = time.Now()
	t.cancel()
	close(t.done)
	if !t.nested {
		p.active--
	}
	p.dispatchLocked()
	p.mu.Unlock()
}

func invoke(ctx context.Context, run func(context.Context) (string, error)) (content string, err error) {
	defer func() {
		if r := recover(); r != nil {
			content = ""
			err = fmt.Errorf("task panicked: %v", r)
		}
	}()
	return run(ctx)
}

func truncateText(s string, limit int) string {
	if limit <= 0 || len(s) <= limit {
		return s
	}
	return s[:limit] + fmt.Sprintf("\n[task result truncated: %d bytes total, only the first %d bytes are kept]", len(s), limit)
}

// dispatchLocked starts queued tasks while concurrency slots are free. The
// caller must hold p.mu.
func (p *Pool) dispatchLocked() {
	for !p.closed && p.active < p.opts.maxConcurrent && len(p.queue) > 0 {
		t := p.queue[0]
		p.queue = p.queue[1:]
		p.active++
		p.startLocked(t, t.ctx)
	}
}

// pruneLocked forgets the oldest finished tasks once the retention bound is
// exceeded. The caller must hold p.mu.
func (p *Pool) pruneLocked() {
	excess := len(p.order) - p.opts.maxRetained
	if excess <= 0 {
		return
	}
	kept := make([]string, 0, len(p.order))
	for _, id := range p.order {
		t, ok := p.tasks[id]
		if !ok {
			continue
		}
		if excess > 0 && t.status.Terminal() {
			delete(p.tasks, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	p.order = kept
}

func snapshotOf(t *task) Snapshot {
	s := Snapshot{ID: t.id, Tool: t.tool, Description: t.description, SessionID: t.sessionID, Background: t.background, Status: t.status, CreatedAt: t.createdAt, StartedAt: t.startedAt, FinishedAt: t.finishedAt, Error: t.errText, ResultChars: len(t.content)}
	if !t.startedAt.IsZero() {
		end := t.finishedAt
		if end.IsZero() {
			end = time.Now()
		}
		s.DurationMs = end.Sub(t.startedAt).Milliseconds()
		if s.DurationMs < 0 {
			s.DurationMs = 0
		}
	}
	return s
}

func resultOf(t *task) Result {
	r := Result{ID: t.id, Tool: t.tool, Status: t.status, Error: t.errText}
	if !t.startedAt.IsZero() && !t.finishedAt.IsZero() {
		r.Duration = t.finishedAt.Sub(t.startedAt)
	}
	if t.status == StatusSucceeded {
		r.Content = t.content
	}
	return r
}

// Wait blocks until the task reaches a terminal status or ctx is done. A
// context error only stops the wait; it does not cancel the task. Waiting for
// an already-finished task returns the same result again (idempotent).
func (p *Pool) Wait(ctx context.Context, id string) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	p.mu.Lock()
	t, ok := p.tasks[id]
	if !ok {
		p.mu.Unlock()
		return Result{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	done := t.done
	p.mu.Unlock()
	select {
	case <-done:
		p.mu.Lock()
		defer p.mu.Unlock()
		return resultOf(t), nil
	case <-ctx.Done():
		// If the task finished at the same moment, prefer its result.
		select {
		case <-done:
			p.mu.Lock()
			defer p.mu.Unlock()
			return resultOf(t), nil
		default:
			return Result{}, ctx.Err()
		}
	}
}

// Snapshot returns a copy of one task's state. ok is false for unknown ids.
func (p *Pool) Snapshot(id string) (Snapshot, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, ok := p.tasks[id]
	if !ok {
		return Snapshot{}, false
	}
	return snapshotOf(t), true
}

// Snapshots returns all retained tasks in creation order (oldest first).
func (p *Pool) Snapshots() []Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Snapshot, 0, len(p.order))
	for _, id := range p.order {
		if t, ok := p.tasks[id]; ok {
			out = append(out, snapshotOf(t))
		}
	}
	return out
}

// Cancel cancels a queued or running task. Cancelling a terminal task is a
// no-op (Changed=false). Cancelling a running task requests context
// cancellation; its status becomes cancelled once the tool returns. A queued
// task is cancelled immediately and never runs.
func (p *Pool) Cancel(id string) (CancelOutcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, ok := p.tasks[id]
	if !ok {
		return CancelOutcome{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if t.status.Terminal() {
		return CancelOutcome{Snapshot: snapshotOf(t), Changed: false}, nil
	}
	if t.status == StatusQueued {
		for i, q := range p.queue {
			if q == t {
				p.queue = append(p.queue[:i], p.queue[i+1:]...)
				break
			}
		}
		t.status = StatusCancelled
		t.cancelRequested = true
		t.errText = "cancelled before start"
		t.finishedAt = time.Now()
		if t.stopWatch != nil {
			t.stopWatch()
		}
		t.cancel()
		close(t.done)
		return CancelOutcome{Snapshot: snapshotOf(t), Changed: true}, nil
	}
	t.cancelRequested = true
	t.cancel()
	return CancelOutcome{Snapshot: snapshotOf(t), Changed: true}, nil
}

// Shutdown stops accepting new tasks, cancels every queued and running task
// and then waits up to wait for the running goroutines to return. It is
// idempotent. Running tasks whose tools ignore context cancellation may keep
// the wait from completing; Shutdown never blocks longer than wait.
func (p *Pool) Shutdown(wait time.Duration) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.rootCancel()
		queued := p.queue
		p.queue = nil
		for _, t := range queued {
			t.cancelRequested = true
			t.status = StatusCancelled
			t.errText = "task pool shut down before the task started"
			t.finishedAt = time.Now()
			if t.stopWatch != nil {
				t.stopWatch()
			}
			t.cancel()
			close(t.done)
		}
		for _, t := range p.tasks {
			if t.status == StatusRunning {
				t.cancelRequested = true
				t.cancel()
			}
		}
	}
	p.mu.Unlock()
	if wait <= 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
}
