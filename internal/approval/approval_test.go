package approval

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sampleReq() Request {
	return Request{Tool: "shell", Description: "List the temp folder", Action: "shell", Target: "dir C:\\Windows", Reason: "outside workspace"}
}

func TestGateApproveBlocksUntilDecided(t *testing.T) {
	g := NewGate("/ws")
	done := make(chan error, 1)
	go func() { done <- g.Ask(context.Background(), sampleReq()) }()

	var pending *Request
	deadline := time.Now().Add(2 * time.Second)
	for {
		pending = g.Pending()
		if pending != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Ask did not publish a pending request")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("Ask returned before a decision: %v", err)
	default:
	}
	if pending.ID == "" || pending.Tool != "shell" || pending.Description != "List the temp folder" || pending.Workspace != "/ws" {
		t.Fatalf("pending = %+v", pending)
	}
	if err := g.Decide("wrong-id", true); !errors.Is(err, ErrStaleID) {
		t.Fatalf("Decide wrong id = %v, want ErrStaleID", err)
	}
	if g.Pending() == nil {
		t.Fatal("a stale decision cleared the pending request")
	}
	if err := g.Decide(pending.ID, true); err != nil {
		t.Fatalf("Decide = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Ask after approval = %v", err)
	}
	if g.Pending() != nil {
		t.Fatal("pending request still visible after decision")
	}
	if err := g.Decide(pending.ID, true); !errors.Is(err, ErrNoPending) {
		t.Fatalf("second Decide = %v, want ErrNoPending", err)
	}
}

func TestGateDenyReturnsExplicitError(t *testing.T) {
	g := NewGate("/ws")
	done := make(chan error, 1)
	go func() { done <- g.Ask(context.Background(), sampleReq()) }()
	var pending *Request
	for pending == nil {
		pending = g.Pending()
		time.Sleep(time.Millisecond)
	}
	if err := g.Decide(pending.ID, false); err != nil {
		t.Fatal(err)
	}
	err := <-done
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("denied Ask = %v, want ErrDenied", err)
	}
	var de *DeniedError
	if !errors.As(err, &de) {
		t.Fatalf("denied Ask type = %T", err)
	}
	if !strings.Contains(err.Error(), "List the temp folder") || !strings.Contains(err.Error(), pending.Target) {
		t.Fatalf("denied error lacks description/target: %v", err)
	}
}

func TestGateCancelClearsPending(t *testing.T) {
	g := NewGate("/ws")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- g.Ask(ctx, sampleReq()) }()
	for g.Pending() == nil {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Ask = %v, want context.Canceled", err)
	}
	if g.Pending() != nil {
		t.Fatal("canceled Ask left a pending request")
	}
	if err := g.Decide("anything", true); !errors.Is(err, ErrNoPending) {
		t.Fatalf("Decide after cancel = %v, want ErrNoPending", err)
	}
	// The gate stays usable after a canceled request.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() { done2 <- g.Ask(ctx2, sampleReq()) }()
	for g.Pending() == nil {
		time.Sleep(time.Millisecond)
	}
	p := g.Pending()
	if err := g.Decide(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := <-done2; err != nil {
		t.Fatalf("Ask after cancel = %v", err)
	}
}

func TestGateCloseUnblocksAsk(t *testing.T) {
	g := NewGate("/ws")
	done := make(chan error, 1)
	go func() { done <- g.Ask(context.Background(), sampleReq()) }()
	for g.Pending() == nil {
		time.Sleep(time.Millisecond)
	}
	g.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrGateClosed) {
			t.Fatalf("Ask after Close = %v, want ErrGateClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not unblock Ask")
	}
	if err := g.Ask(context.Background(), sampleReq()); !errors.Is(err, ErrGateClosed) {
		t.Fatalf("Ask on closed gate = %v", err)
	}
	g.Close() // idempotent
}

func TestGateConcurrentDecisionsAcceptExactlyOne(t *testing.T) {
	g := NewGate("/ws")
	done := make(chan error, 1)
	go func() { done <- g.Ask(context.Background(), sampleReq()) }()
	for g.Pending() == nil {
		time.Sleep(time.Millisecond)
	}
	id := g.Pending().ID
	const n = 32
	var wins atomic.Int32
	var wg sync.WaitGroup
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := g.Decide(id, i%2 == 0)
			if err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrNoPending) {
				t.Errorf("losing Decide = %v, want ErrNoPending", err)
			}
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	if wins.Load() != 1 {
		t.Fatalf("successful decisions = %d, want 1", wins.Load())
	}
	select {
	case err := <-done:
		_ = err
	case <-time.After(2 * time.Second):
		t.Fatal("Ask did not finish after a decision")
	}
}

func TestGateRejectsConcurrentAskWhilePending(t *testing.T) {
	g := NewGate("/ws")
	done := make(chan error, 1)
	go func() { done <- g.Ask(context.Background(), sampleReq()) }()
	for g.Pending() == nil {
		time.Sleep(time.Millisecond)
	}
	if err := g.Ask(context.Background(), sampleReq()); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Ask = %v, want ErrBusy", err)
	}
	if g.Pending() == nil {
		t.Fatal("rejected second Ask disturbed the first pending request")
	}
	_ = g.Decide(g.Pending().ID, true)
	<-done
}

func TestAskRequiresApproverAndDescription(t *testing.T) {
	err := Ask(context.Background(), sampleReq())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Ask without approver = %v, want ErrUnavailable", err)
	}
	if !strings.Contains(err.Error(), "List the temp folder") {
		t.Fatalf("unavailable error lacks description: %v", err)
	}
	g := NewGate("/ws")
	ctx := WithApprover(context.Background(), g)
	if err := Ask(ctx, Request{Tool: "read_file", Action: "read"}); err == nil || !strings.Contains(err.Error(), "description is required") {
		t.Fatalf("Ask with empty description = %v", err)
	}
	if g.Pending() != nil {
		t.Fatal("invalid request became pending")
	}
}

func TestRequestIDsAreUniqueAcrossSequentialAsks(t *testing.T) {
	g := NewGate("/ws")
	ctx := WithApprover(context.Background(), g)
	var ids []string
	for i := 0; i < 3; i++ {
		done := make(chan error, 1)
		go func() { done <- Ask(ctx, sampleReq()) }()
		for g.Pending() == nil {
			time.Sleep(time.Millisecond)
		}
		p := g.Pending()
		ids = append(ids, p.ID)
		if err := g.Decide(p.ID, true); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	for i := range ids {
		for j := i + 1; j < len(ids); j++ {
			if ids[i] == ids[j] {
				t.Fatalf("duplicate approval ids: %v", ids)
			}
		}
	}
}

func TestAskHonorsCanceledContextBeforePublishing(t *testing.T) {
	g := NewGate("/ws")
	ctx, cancel := context.WithCancel(WithApprover(context.Background(), g))
	cancel()
	if err := Ask(ctx, sampleReq()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ask on canceled ctx = %v", err)
	}
	if g.Pending() != nil {
		t.Fatal("canceled context published a request")
	}
}
