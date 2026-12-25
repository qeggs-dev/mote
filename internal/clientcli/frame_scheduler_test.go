package clientcli

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/wire"
)

// fakeFrameClock is a deterministic clock for the frame scheduler. An optional
// per-Now step simulates the cost of a slow render+write without real sleeps.
type fakeFrameClock struct {
	t    time.Time
	step time.Duration
}

func (c *fakeFrameClock) Now() time.Time {
	now := c.t
	c.t = c.t.Add(c.step)
	return now
}

// TestFrameSchedulerCoalescesHighFrequencyDeltas proves stream deltas only
// update state and mark the UI dirty: hundreds of deltas produce no terminal
// write and no Markdown render until one frame is due, which paints the final
// merged state once.
func TestFrameSchedulerCoalescesHighFrequencyDeltas(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	var buf bytes.Buffer
	s := newFrameScheduler(u, &buf)
	clk := &fakeFrameClock{t: time.Unix(1000, 0)}
	s.now = clk.Now
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	if s.stats.Writes != 1 || s.stats.Forced != 1 {
		t.Fatalf("initial frame stats: writes=%d forced=%d", s.stats.Writes, s.stats.Forced)
	}
	writesAfterInitial := s.stats.Writes
	bytesAfterInitial := buf.Len()

	const deltas = 200
	for i := 0; i < deltas; i++ {
		if !u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: fmt.Sprintf(" d%d", i)}) {
			t.Fatalf("delta %d rejected", i)
		}
		s.mark()
		if _, err := s.flushDue(clk.t); err != nil { // clock has not advanced: not due
			t.Fatal(err)
		}
	}
	if buf.Len() != bytesAfterInitial || s.stats.Writes != writesAfterInitial {
		t.Fatalf("%d deltas were written before the frame budget: %d new bytes, %d writes", deltas, buf.Len()-bytesAfterInitial, s.stats.Writes-writesAfterInitial)
	}
	if s.stats.Renders != 1 {
		t.Fatalf("deltas synchronously rendered: %d renders", s.stats.Renders)
	}
	if u.live.md != nil {
		t.Fatal("a delta rendered Markdown synchronously; rendering must be deferred to flush")
	}
	if s.stats.Marks != deltas || s.stats.CoalescedMarks != deltas-1 {
		t.Fatalf("coalescing stats: marks=%d coalesced=%d", s.stats.Marks, s.stats.CoalescedMarks)
	}
	if s.stats.SkippedNotDue == 0 {
		t.Fatal("early ticks were not counted as skipped")
	}

	// Advance the fake clock to the next frame: one render, one write, newest state.
	clk.t = s.lastFlush.Add(s.interval)
	if _, err := s.flushDue(clk.t); err != nil {
		t.Fatal(err)
	}
	if s.stats.Writes != writesAfterInitial+1 {
		t.Fatalf("expected exactly one coalesced frame write, got %d", s.stats.Writes-writesAfterInitial)
	}
	if s.stats.Renders != 2 {
		t.Fatalf("renders = %d, want 2 (initial + one merged frame)", s.stats.Renders)
	}
	if u.live.md == nil {
		t.Fatal("flush did not render the live Markdown")
	}
	if u.live.md.stats.Updates != 1 || u.live.md.stats.TailRenders != 1 {
		t.Fatalf("the merged frame should render the Markdown once: %+v", u.live.md.stats)
	}
	tail := buf.String()[bytesAfterInitial:]
	plainTail := stripANSI(tail)
	if !strings.Contains(plainTail, " d199") {
		t.Fatalf("coalesced frame is missing the newest delta: %q", plainTail)
	}
	if strings.Count(tail, "\x1b[?25l\x1b[H") != 0 {
		t.Errorf("a stream frame should be an incremental diff, not a full-screen repaint")
	}
	wantRows := renderMarkdown(u.live.content, innerWidth(u.width))
	if !markdownRowsEqual(u.live.md.rows, wantRows) {
		t.Fatal("merged live frame is not the latest state's Markdown")
	}

	// A tick with nothing pending writes zero bytes.
	before := buf.Len()
	if _, err := s.flushDue(clk.t.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != before {
		t.Fatalf("idle tick wrote %d bytes", buf.Len()-before)
	}
	// Marked but unchanged state renders an empty diff and still writes zero bytes.
	s.mark()
	beforeWrites := s.stats.Writes
	if _, err := s.flushDue(clk.t.Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != before || s.stats.Writes != beforeWrites {
		t.Fatalf("unchanged frame wrote %d bytes", buf.Len()-before)
	}
	if s.stats.EmptyFrames == 0 {
		t.Fatal("unchanged frame was not recorded as empty")
	}
}

// TestFrameSchedulerForceFlushFinalState verifies a mid-stream frame plus the
// forced final (done) flush: the last frame is written even though the fake
// clock never advances, it reflects the committed transcript rather than the
// transient live block, and a no-change forced flush writes nothing.
func TestFrameSchedulerForceFlushFinalState(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	var buf bytes.Buffer
	s := newFrameScheduler(u, &buf)
	clk := &fakeFrameClock{t: time.Unix(2000, 0)}
	s.now = clk.Now
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	final := "# Final\n\nDone **now** with `code`.\n\n| A | B |\n| --- | --- |\n| 1 | 2 |"
	feed := func(from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			if !u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: final[i : i+1]}) {
				t.Fatalf("byte %d rejected", i)
			}
			s.mark()
		}
	}
	feed(0, len(final)/2)
	// One due mid-stream frame is actually written.
	clk.t = s.lastFlush.Add(s.interval)
	if _, err := s.flushDue(clk.t); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stripANSI(buf.String()), u.t("live.streaming")) {
		t.Fatal("mid-stream frame did not show the live status")
	}
	feed(len(final)/2, len(final))
	if !u.finishChat(chatResult{seq: 7, turn: &wire.SendMessageResponse{Content: final}}) {
		t.Fatal("finishChat rejected the active result")
	}
	s.mark()
	beforeDone := buf.Len()
	writesBeforeDone := s.stats.Writes
	// The fake clock is not advanced: done must force the final frame anyway.
	n, err := s.flush(true)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || s.stats.Writes != writesBeforeDone+1 {
		t.Fatalf("forced final flush wrote %d bytes / %d writes", n, s.stats.Writes-writesBeforeDone)
	}
	if s.stats.Forced != 2 { // initial frame + done; the mid-stream flushDue is not forced
		t.Fatalf("forced flushes = %d, want 2", s.stats.Forced)
	}
	doneTail := stripANSI(buf.String()[beforeDone:])
	if strings.Contains(doneTail, u.t("live.streaming")) {
		t.Errorf("final frame still shows the transient live status: %q", doneTail)
	}
	for _, want := range []string{"Final", "Done now with code.", "┌"} {
		if !strings.Contains(doneTail, want) {
			t.Errorf("final frame missing %q: %q", want, doneTail)
		}
	}
	if u.live.active || u.live.md != nil {
		t.Fatal("finishChat did not clear live state/cache")
	}
	if got, want := u.log.renderLines(innerWidth(u.width)), renderMarkdown(final, innerWidth(u.width)); !markdownRowsEqual(got, want) {
		t.Fatalf("committed final rows differ from one-shot render\ngot  %q\nwant %q", markdownRowsDump(got), markdownRowsDump(want))
	}

	before := buf.Len()
	s.mark()
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != before {
		t.Fatalf("no-change forced flush wrote %d bytes", buf.Len()-before)
	}
}

// TestFrameSchedulerLocalInputFlushesImmediately covers the key-input path: a
// local state change is painted in the same scheduler turn without waiting for
// the stream frame budget.
func TestFrameSchedulerLocalInputFlushesImmediately(t *testing.T) {
	u := testUI(80, 24)
	var buf bytes.Buffer
	s := newFrameScheduler(u, &buf)
	clk := &fakeFrameClock{t: time.Unix(3000, 0)}
	s.now = clk.Now
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	before := buf.Len()
	feedText(u, "hello")
	s.mark()
	n, err := s.flush(true) // no clock advance
	if err != nil || n == 0 {
		t.Fatalf("local input flush wrote %d bytes err=%v", n, err)
	}
	if buf.Len() <= before {
		t.Fatal("local input produced no terminal output")
	}
	if out := stripANSI(buf.String()[before:]); !strings.Contains(out, "hello") {
		t.Fatalf("local input diff missing typed text: %q", out)
	}
	if s.stats.Forced != 2 {
		t.Fatalf("forced flushes = %d, want initial + key", s.stats.Forced)
	}
	if s.writer.FullFrames != 1 {
		t.Fatalf("typing should diff, not repaint completely: full frames=%d", s.writer.FullFrames)
	}
}

// TestFrameSchedulerAdaptiveSlowdownAndRecovery simulates a frame whose
// render+write overruns the budget: the interval doubles (capped), early ticks
// are skipped while the frame stays pending, and a later fast frame recovers
// toward the base target.
func TestFrameSchedulerAdaptiveSlowdownAndRecovery(t *testing.T) {
	u := newStreamingVimUI()
	var buf bytes.Buffer
	s := newFrameScheduler(u, &buf)
	clk := &fakeFrameClock{t: time.Unix(4000, 0)}
	s.now = clk.Now
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	base := s.interval
	clk.step = 50 * time.Millisecond // each Now call advances time: a slow frame
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "slow frame"})
	s.mark()
	if _, err := s.flush(true); err != nil {
		t.Fatal(err)
	}
	if s.interval <= base {
		t.Fatalf("slow frame did not widen the frame interval: %v (base %v)", s.interval, base)
	}
	if s.stats.AdaptiveSlowdowns != 1 {
		t.Fatalf("adaptive slowdowns = %d, want 1", s.stats.AdaptiveSlowdowns)
	}
	slowed := s.interval
	clk.step = 0
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: " more"})
	s.mark()
	writes := s.stats.Writes
	if _, err := s.flushDue(s.lastFlush.Add(slowed / 2)); err != nil {
		t.Fatal(err)
	}
	if s.stats.Writes != writes || s.stats.SkippedNotDue == 0 {
		t.Fatal("early tick within the slowed budget should be skipped")
	}
	if !s.pending {
		t.Fatal("skipped tick must keep the frame pending")
	}
	now := s.lastFlush.Add(slowed + time.Millisecond)
	if _, err := s.flushDue(now); err != nil {
		t.Fatal(err)
	}
	if s.stats.Writes != writes+1 {
		t.Fatal("frame was not written once the slowed budget elapsed")
	}
	if s.interval >= slowed || s.interval < base {
		t.Fatalf("fast frame did not recover the interval: slowed=%v now=%v base=%v", slowed, s.interval, base)
	}
}
