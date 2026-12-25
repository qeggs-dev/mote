package clientcli

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// frameCursor is the terminal cursor state at the end of a painted frame.
// row/col are 0-based cell coordinates and are meaningful when hidden is
// false (they are still tracked while hidden so a later show can position it).
type frameCursor struct {
	row, col int
	hidden   bool
}

// assembleFullFrame paints every row from the top-left and positions the
// cursor at the end. It never emits a trailing newline on the last row, so it
// cannot scroll the screen by accident.
func assembleFullFrame(lines []string, cur frameCursor) string {
	var b strings.Builder
	b.WriteString("\x1b[?25l\x1b[H")
	for i, line := range lines {
		b.WriteString(line)
		b.WriteString(ansiReset)
		b.WriteString("\x1b[K")
		if i < len(lines)-1 {
			b.WriteString("\r\n")
		}
	}
	if cur.hidden {
		b.WriteString("\x1b[?25l")
	} else {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", cur.row+1, cur.col+1)
	}
	return b.String()
}

// frameSnapshot is the previous painted frame the incremental writer compares
// against: every rendered terminal row plus the cursor state and the context
// (size, language, colour) that requires a full repaint when it changes.
type frameSnapshot struct {
	lines         []string
	cursor        frameCursor
	width, height int
	lang          string
	color         bool
}

// frameWriter produces terminal output that contains only changed rows. The
// first frame, a resize, a language/colour change or an explicit invalidate()
// paints a full frame; every later call compares the complete new frame's row
// strings with the previous frame and emits only rows whose rendered content
// differs. Any row may be rewritten (the mechanism is generic: tables, setext
// headings, fences, HTML blocks, scroll/selection changes and status rows are
// all handled the same way) and unchanged rows are never included.
//
// A single call returns one string containing all changed rows, each addressed
// with CSI row positioning and terminated with SGR reset + erase-to-end-of-line
// (so a shorter replacement clears old trailing cells). Cursor hide/show and
// positioning sequences are only emitted when the cursor state actually
// changes or when a visible cursor had to be hidden to rewrite rows.
type frameWriter struct {
	prev  frameSnapshot
	valid bool

	FullFrames  int
	DiffFrames  int
	EmptyFrames int
	RowsSent    int
	BytesSent   int
}

// invalidate forces the next next() call to emit a complete frame. It is used
// on resize and when the UI re-enters the screen.
func (w *frameWriter) invalidate() { w.valid = false }

// next computes the current frame, updates the saved snapshot and returns the
// terminal patch (empty when nothing at all changed).
func (w *frameWriter) next(u *vimUI) string {
	lines, cur := u.frameContent()
	snap := frameSnapshot{
		lines:  append([]string(nil), lines...),
		cursor: cur,
		width:  u.width,
		height: u.height,
		lang:   u.lang,
		color:  markdownColorEnabled(),
	}
	full := !w.valid || w.prev.width != snap.width || w.prev.height != snap.height ||
		w.prev.lang != snap.lang || w.prev.color != snap.color || len(w.prev.lines) != len(lines)
	if full {
		frame := assembleFullFrame(lines, cur)
		w.prev = snap
		w.valid = true
		w.FullFrames++
		w.RowsSent += len(lines)
		w.BytesSent += len(frame)
		return frame
	}
	prev := w.prev
	changed := make([]int, 0, 4)
	for i := range lines {
		if lines[i] != prev.lines[i] {
			changed = append(changed, i)
		}
	}
	cursorMoved := prev.cursor.row != cur.row || prev.cursor.col != cur.col
	cursorVisChanged := prev.cursor.hidden != cur.hidden
	if len(changed) == 0 && !cursorMoved && !cursorVisChanged {
		w.EmptyFrames++
		return ""
	}
	var b strings.Builder
	hid := false
	if len(changed) > 0 && !prev.cursor.hidden {
		// Hide a visible cursor before moving it with CUP/row rewrites so it
		// cannot flicker over a half-painted row.
		b.WriteString("\x1b[?25l")
		hid = true
	}
	for _, r := range changed {
		fmt.Fprintf(&b, "\x1b[%d;1H", r+1)
		b.WriteString(lines[r])
		b.WriteString(ansiReset)
		b.WriteString("\x1b[K")
	}
	if cur.hidden {
		if !hid && !prev.cursor.hidden {
			b.WriteString("\x1b[?25l")
		}
	} else {
		if hid || prev.cursor.hidden || cursorMoved {
			fmt.Fprintf(&b, "\x1b[%d;%dH", cur.row+1, cur.col+1)
		}
		if hid || prev.cursor.hidden {
			b.WriteString("\x1b[?25h")
		}
	}
	w.prev = snap
	w.DiffFrames++
	w.RowsSent += len(changed)
	w.BytesSent += b.Len()
	return b.String()
}

const (
	// streamFrameInterval targets ~30fps for stream-driven repaints: fast
	// enough to feel live, cheap enough that a table or paragraph reflow does
	// not run per network delta. Local input (keys, done, approval, resize)
	// bypasses the budget and flushes immediately.
	streamFrameInterval = 33 * time.Millisecond
	// streamFrameMaxInterval caps the adaptive slowdown when a frame's
	// render+write exceeds the budget.
	streamFrameMaxInterval = 250 * time.Millisecond
	// streamDrainBatch bounds how many already-queued stream events one loop
	// turn consumes before select gets a chance to deliver key input.
	streamDrainBatch = 128
)

type frameScheduleStats struct {
	Marks             int // mark() calls (deltas + local changes)
	CoalescedMarks    int // marks that arrived while a frame was already pending
	Renders           int // flush attempts that actually rendered the UI
	Writes            int // non-empty terminal writes
	Forced            int // flushes that bypassed the frame budget
	SkippedNotDue     int // frame ticks that were too early for the adaptive budget
	EmptyFrames       int // renders whose diff was empty (zero bytes written)
	Bytes             int
	AdaptiveSlowdowns int
}

// frameScheduler decouples state changes (network deltas, spinner ticks) from
// terminal output. Callers mark the UI dirty as often as they like; a single
// flush renders the newest state once and writes one patch. The interactive
// loop calls flushDue from a fixed-rate ticker for stream updates and flush(true)
// for local/blocking transitions (keys, done, resize, approval). The clock is
// injectable so tests do not depend on wall time.
type frameScheduler struct {
	u            *vimUI
	out          io.Writer
	writer       *frameWriter
	now          func() time.Time
	baseInterval time.Duration
	maxInterval  time.Duration
	interval     time.Duration
	lastFlush    time.Time
	pending      bool
	started      bool
	stats        frameScheduleStats
}

func newFrameScheduler(u *vimUI, out io.Writer) *frameScheduler {
	return &frameScheduler{
		u:            u,
		out:          out,
		writer:       &frameWriter{},
		now:          time.Now,
		baseInterval: streamFrameInterval,
		maxInterval:  streamFrameMaxInterval,
		interval:     streamFrameInterval,
	}
}

func (s *frameScheduler) invalidate() { s.writer.invalidate() }

// mark records that the UI changed. It never renders or writes.
func (s *frameScheduler) mark() {
	s.stats.Marks++
	if s.pending {
		s.stats.CoalescedMarks++
	}
	s.pending = true
}

// due reports whether a pending frame may be painted at now. The small slack
// (a quarter of the base interval) prevents a ticker running at the same
// nominal period from missing every second frame because of timer jitter.
func (s *frameScheduler) due(now time.Time) bool {
	if !s.pending {
		return false
	}
	if !s.started {
		return true
	}
	threshold := s.interval - s.baseInterval/4
	if threshold < 0 {
		threshold = 0
	}
	return now.Sub(s.lastFlush) >= threshold
}

// flush renders the current UI state and writes at most one patch. With
// force=false it only runs when something is pending. With force=true it also
// runs with no pending mark (so the first frame and explicit invalidations are
// not lost), while still writing zero bytes when the diff is empty.
func (s *frameScheduler) flush(force bool) (int, error) {
	if !s.pending && !force {
		return 0, nil
	}
	start := s.now()
	patch := s.writer.next(s.u)
	s.pending = false
	s.started = true
	end := s.now()
	dur := end.Sub(start)
	if dur < 0 {
		dur = 0
	}
	s.lastFlush = end
	s.stats.Renders++
	if force {
		s.stats.Forced++
	}
	if dur > s.interval {
		next := dur * 2
		if next <= s.interval {
			next = s.interval * 2
		}
		if next > s.maxInterval {
			next = s.maxInterval
		}
		s.interval = next
		s.stats.AdaptiveSlowdowns++
	} else if s.interval > s.baseInterval {
		next := s.interval / 2
		if next < s.baseInterval {
			next = s.baseInterval
		}
		s.interval = next
	}
	if patch == "" {
		s.stats.EmptyFrames++
		return 0, nil
	}
	n, err := io.WriteString(s.out, patch)
	if n > 0 {
		s.stats.Writes++
		s.stats.Bytes += n
	}
	return n, err
}

// flushDue is the frame-ticker entry point: it paints only when a frame is
// pending and the current adaptive interval has elapsed.
func (s *frameScheduler) flushDue(now time.Time) (int, error) {
	if !s.pending {
		return 0, nil
	}
	if !s.due(now) {
		s.stats.SkippedNotDue++
		return 0, nil
	}
	return s.flush(false)
}
