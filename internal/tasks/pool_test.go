package tasks

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitStatus(t *testing.T, p *Pool, id string, want Status, timeout time.Duration) Snapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		snap, ok := p.Snapshot(id)
		if ok && snap.Status == want {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s status = %q (%v), want %q", id, snap.Status, ok, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPoolRunsWaitsAndRepeatsIdempotently(t *testing.T) {
	p := New(Options{})
	defer p.Shutdown(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snap, err := p.Submit(ctx, Request{Tool: "echo", Description: "Echo a string", SessionID: "s1", Run: func(context.Context) (string, error) { return "hello", nil }})
	if err != nil {
		t.Fatal(err)
	}
	if snap.ID != "task-1" || snap.Tool != "echo" || snap.Description != "Echo a string" || snap.SessionID != "s1" || snap.Background {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.Status != StatusQueued && snap.Status != StatusRunning {
		t.Fatalf("initial status = %q", snap.Status)
	}
	res, err := p.Wait(ctx, snap.ID)
	if err != nil || res.Status != StatusSucceeded || res.Content != "hello" {
		t.Fatalf("Wait = %+v, %v", res, err)
	}
	// Waiting again returns the same result (idempotent).
	for i := 0; i < 3; i++ {
		again, err := p.Wait(ctx, snap.ID)
		if err != nil || again.Content != "hello" || again.Status != StatusSucceeded {
			t.Fatalf("repeat Wait[%d] = %+v, %v", i, again, err)
		}
	}
	final, _ := p.Snapshot(snap.ID)
	if final.Status != StatusSucceeded || final.FinishedAt.IsZero() || final.DurationMs < 0 || final.ResultChars != len("hello") {
		t.Fatalf("final snapshot = %+v", final)
	}
	if got := p.Snapshots(); len(got) != 1 || got[0].ID != snap.ID {
		t.Fatalf("Snapshots = %+v", got)
	}
}

func TestPoolConcurrencyQueueAndQueueFull(t *testing.T) {
	p := New(Options{MaxConcurrent: 2, MaxQueued: 2})
	defer p.Shutdown(2 * time.Second)
	ctx := context.Background()
	gate := make(chan struct{})
	var active, peak int32
	run := func(ctx context.Context) (string, error) {
		cur := atomic.AddInt32(&active, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if cur <= old || atomic.CompareAndSwapInt32(&peak, old, cur) {
				break
			}
		}
		<-gate
		atomic.AddInt32(&active, -1)
		return "done", nil
	}
	ids := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		snap, err := p.Submit(ctx, Request{Tool: "block", Run: run})
		if err != nil {
			t.Fatalf("Submit %d: %v", i, err)
		}
		ids = append(ids, snap.ID)
	}
	// With two slots busy, the next two submissions must queue.
	waitStatus(t, p, ids[0], StatusRunning, 2*time.Second)
	waitStatus(t, p, ids[1], StatusRunning, 2*time.Second)
	if snap, _ := p.Snapshot(ids[2]); snap.Status != StatusQueued {
		t.Fatalf("task 3 status = %q, want queued", snap.Status)
	}
	if snap, _ := p.Snapshot(ids[3]); snap.Status != StatusQueued {
		t.Fatalf("task 4 status = %q, want queued", snap.Status)
	}
	if _, err := p.Submit(ctx, Request{Tool: "block", Run: run}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("fifth Submit err = %v, want ErrQueueFull", err)
	}
	close(gate)
	for _, id := range ids {
		res, err := p.Wait(ctx, id)
		if err != nil || res.Status != StatusSucceeded || res.Content != "done" {
			t.Fatalf("Wait(%s) = %+v, %v", id, res, err)
		}
	}
	if got := atomic.LoadInt32(&peak); got > 2 {
		t.Fatalf("peak concurrency = %d, want <= 2", got)
	}
}

func TestPoolIDsAreUnique(t *testing.T) {
	p := New(Options{MaxConcurrent: 1})
	defer p.Shutdown(time.Second)
	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		snap, err := p.Submit(context.Background(), Request{Tool: "x", Run: func(context.Context) (string, error) { return "ok", nil }})
		if err != nil {
			t.Fatal(err)
		}
		if seen[snap.ID] {
			t.Fatalf("duplicate task id %q", snap.ID)
		}
		seen[snap.ID] = true
		if _, err := p.Wait(context.Background(), snap.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPoolWaitTimeoutThenIdempotent(t *testing.T) {
	p := New(Options{})
	defer p.Shutdown(time.Second)
	release := make(chan struct{})
	snap, err := p.Submit(context.Background(), Request{Tool: "slow", Run: func(ctx context.Context) (string, error) {
		select {
		case <-release:
			return "finished", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	if _, err := p.Wait(wctx, snap.ID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed Wait err = %v, want deadline exceeded", err)
	}
	still, _ := p.Snapshot(snap.ID)
	if still.Status != StatusRunning {
		t.Fatalf("task status after Wait timeout = %q, want running", still.Status)
	}
	close(release)
	res, err := p.Wait(context.Background(), snap.ID)
	if err != nil || res.Status != StatusSucceeded || res.Content != "finished" {
		t.Fatalf("Wait = %+v, %v", res, err)
	}
	again, err := p.Wait(context.Background(), snap.ID)
	if err != nil || again.Content != "finished" {
		t.Fatalf("repeat Wait = %+v, %v", again, err)
	}
}

func TestPoolCancelQueuedAndRunning(t *testing.T) {
	p := New(Options{MaxConcurrent: 1})
	defer p.Shutdown(time.Second)
	started := make(chan struct{})
	first, err := p.Submit(context.Background(), Request{Tool: "hang", Run: func(ctx context.Context) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	second, err := p.Submit(context.Background(), Request{Tool: "queued", Run: func(context.Context) (string, error) { return "should not run", nil }})
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, p, first.ID, StatusRunning, time.Second)
	if snap, _ := p.Snapshot(second.ID); snap.Status != StatusQueued {
		t.Fatalf("second status = %q, want queued", snap.Status)
	}
	out, err := p.Cancel(second.ID)
	if err != nil || !out.Changed || out.Snapshot.Status != StatusCancelled {
		t.Fatalf("Cancel queued = %+v, %v", out, err)
	}
	res, err := p.Wait(context.Background(), second.ID)
	if err != nil || res.Status != StatusCancelled {
		t.Fatalf("Wait cancelled queued = %+v, %v", res, err)
	}
	out, err = p.Cancel(first.ID)
	if err != nil || !out.Changed {
		t.Fatalf("Cancel running = %+v, %v", out, err)
	}
	res, err = p.Wait(context.Background(), first.ID)
	if err != nil || res.Status != StatusCancelled {
		t.Fatalf("Wait cancelled running = %+v, %v", res, err)
	}
	// Terminal tasks: cancelling is an explicit no-op.
	out, err = p.Cancel(first.ID)
	if err != nil || out.Changed || out.Snapshot.Status != StatusCancelled {
		t.Fatalf("Cancel terminal = %+v, %v", out, err)
	}
	if _, err := p.Cancel("task-nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Cancel unknown err = %v", err)
	}
	if _, err := p.Wait(context.Background(), "task-nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Wait unknown err = %v", err)
	}
}

func TestPoolBackgroundSurvivesCallerCancellation(t *testing.T) {
	p := New(Options{})
	defer p.Shutdown(time.Second)
	caller, cancelCaller := context.WithCancel(context.Background())
	release := make(chan struct{})
	snap, err := p.Submit(caller, Request{Tool: "bg", Background: true, Run: func(ctx context.Context) (string, error) {
		select {
		case <-release:
			return "background-ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	cancelCaller()
	time.Sleep(10 * time.Millisecond)
	if snap, _ := p.Snapshot(snap.ID); snap.Status != StatusRunning {
		t.Fatalf("background task after caller cancel = %q, want running", snap.Status)
	}
	close(release)
	res, err := p.Wait(context.Background(), snap.ID)
	if err != nil || res.Status != StatusSucceeded || res.Content != "background-ok" {
		t.Fatalf("background Wait = %+v, %v", res, err)
	}
}

func TestPoolForegroundFollowsCallerCancellation(t *testing.T) {
	p := New(Options{})
	defer p.Shutdown(time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	snap, err := p.Submit(ctx, Request{Tool: "fg", Run: func(ctx context.Context) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	cancel()
	if _, err := p.Wait(ctx, snap.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait after cancel err = %v", err)
	}
	waitStatus(t, p, snap.ID, StatusCancelled, 2*time.Second)
}

func TestPoolNestedCallBypassesConcurrencyLimit(t *testing.T) {
	p := New(Options{MaxConcurrent: 1, MaxQueued: 1})
	defer p.Shutdown(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	outer, err := p.Submit(ctx, Request{Tool: "outer", Run: func(taskCtx context.Context) (string, error) {
		inner, err := p.Submit(taskCtx, Request{Tool: "inner", Run: func(context.Context) (string, error) { return "nested-ok", nil }})
		if err != nil {
			return "", fmt.Errorf("nested submit: %w", err)
		}
		res, err := p.Wait(taskCtx, inner.ID)
		if err != nil {
			return "", err
		}
		return "outer+" + res.Content, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Wait(ctx, outer.ID)
	if err != nil || res.Content != "outer+nested-ok" {
		t.Fatalf("nested Wait = %+v, %v", res, err)
	}
}

func TestPoolShutdownCancelsRunningAndQueued(t *testing.T) {
	p := New(Options{MaxConcurrent: 1, MaxQueued: 2})
	started := make(chan struct{})
	blocking := func(ctx context.Context) (string, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-ctx.Done()
		return "", ctx.Err()
	}
	running, _ := p.Submit(context.Background(), Request{Tool: "r", Run: blocking})
	queued, _ := p.Submit(context.Background(), Request{Tool: "q", Run: blocking})
	<-started
	p.Shutdown(2 * time.Second)
	if snap, _ := p.Snapshot(running.ID); snap.Status != StatusCancelled {
		t.Fatalf("running after Shutdown = %q", snap.Status)
	}
	if snap, _ := p.Snapshot(queued.ID); snap.Status != StatusCancelled {
		t.Fatalf("queued after Shutdown = %q", snap.Status)
	}
	if _, err := p.Submit(context.Background(), Request{Tool: "x", Run: func(context.Context) (string, error) { return "", nil }}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Submit after Shutdown err = %v", err)
	}
	p.Shutdown(time.Second) // idempotent
}

func TestPoolRetentionBoundsStoredTasks(t *testing.T) {
	p := New(Options{MaxRetained: 3})
	defer p.Shutdown(time.Second)
	var ids []string
	for i := 0; i < 5; i++ {
		snap, err := p.Submit(context.Background(), Request{Tool: "quick", Run: func(context.Context) (string, error) { return "ok", nil }})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, snap.ID)
		if _, err := p.Wait(context.Background(), snap.ID); err != nil {
			t.Fatal(err)
		}
	}
	snaps := p.Snapshots()
	if len(snaps) > 3 {
		t.Fatalf("retained snapshots = %d, want <= 3", len(snaps))
	}
	if _, ok := p.Snapshot(ids[0]); ok {
		t.Fatal("oldest task still present after retention pruning")
	}
	if _, ok := p.Snapshot(ids[len(ids)-1]); !ok {
		t.Fatal("newest task missing after retention pruning")
	}
}

func TestPoolPanicBecomesFailure(t *testing.T) {
	p := New(Options{})
	defer p.Shutdown(time.Second)
	snap, err := p.Submit(context.Background(), Request{Tool: "boom", Run: func(context.Context) (string, error) { panic("kaboom") }})
	if err != nil {
		t.Fatal(err)
	}
	res, err := p.Wait(context.Background(), snap.ID)
	if err != nil || res.Status != StatusFailed || res.Error == "" {
		t.Fatalf("panic task = %+v, %v", res, err)
	}
}

func TestPoolConcurrentSubmitsAndCancelsAreSafe(t *testing.T) {
	p := New(Options{MaxConcurrent: 4, MaxQueued: 100})
	defer p.Shutdown(2 * time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			snap, err := p.Submit(context.Background(), Request{Tool: "t", Run: func(ctx context.Context) (string, error) {
				select {
				case <-time.After(time.Millisecond):
					return fmt.Sprintf("ok-%d", i), nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}})
			if err != nil {
				t.Errorf("Submit: %v", err)
				return
			}
			if i%3 == 0 {
				_, _ = p.Cancel(snap.ID)
			}
			_, _ = p.Wait(context.Background(), snap.ID)
		}(i)
	}
	wg.Wait()
}
