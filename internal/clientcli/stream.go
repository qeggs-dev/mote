package clientcli

import (
	"fmt"
	"io"
	"strings"

	"github.com/qeggs-dev/mote/internal/wire"
)

// lineStreamPrinter renders streaming events as plain (no ANSI) text for the
// line-oriented and --cli-mode=ansi clients. Visible text deltas are written
// directly; reasoning is prefixed once with [thinking]; tool calls and results
// are printed from the final response after the turn completes.
type lineStreamPrinter struct {
	out            io.Writer
	lang           string
	wroteText      bool
	wroteReasoning bool
	needNewline    bool
}

func (p *lineStreamPrinter) handle(ev wire.StreamEvent) {
	switch ev.Type {
	case wire.StreamEventReasoningDelta:
		if ev.Delta == "" {
			return
		}
		if !p.wroteReasoning {
			if p.needNewline {
				_, _ = io.WriteString(p.out, "\n")
				p.needNewline = false
			}
			_, _ = io.WriteString(p.out, translate(p.lang, "stream.thinkingPrefix"))
			p.wroteReasoning = true
		}
		p.writePlain(ev.Delta)
	case wire.StreamEventTextDelta:
		if ev.Delta == "" {
			return
		}
		if p.wroteReasoning && !p.wroteText {
			_, _ = io.WriteString(p.out, "\n")
			p.needNewline = false
		}
		p.wroteText = true
		p.writePlain(ev.Delta)
	}
}

func (p *lineStreamPrinter) writePlain(s string) {
	clean := sanitizeStreamPlain(s)
	if clean == "" {
		return
	}
	_, _ = io.WriteString(p.out, clean)
	p.needNewline = !strings.HasSuffix(clean, "\n")
}

func (p *lineStreamPrinter) finish() {
	if p.needNewline {
		_, _ = io.WriteString(p.out, "\n")
		p.needNewline = false
	}
}

// sanitizeStreamPlain removes control characters (including ESC) so streaming
// plain-text mode never emits terminal escape sequences, while preserving
// newlines and tabs.
func sanitizeStreamPlain(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// Drop control bytes; never forward raw ESC to old terminals.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// liveToolView is the transient state of one tool call inside the TUI's live
// streaming block. It disappears when the turn finishes and the final folded
// tool entries are appended to the transcript.
type liveToolView struct {
	index     int
	callID    string
	name      string
	arguments string
	hasResult bool
	isError   bool
}

type liveState struct {
	active     bool
	seq        int
	content    string
	reasoning  string
	step       int
	compacting bool
	tools      []*liveToolView
	// segments holds completed earlier steps of this turn in event order.
	// Freezing each step keeps its text and tool rows above later step text
	// instead of pinning every tool row below the newest live content.
	segments []liveSegment

	// md caches the incremental Markdown rendering of content for the live
	// block only (committed transcript blocks are cached by logView). It is
	// reset with the whole liveState on a new turn / finish / interrupt and
	// invalidated when a new step or tool starts.
	md *markdownStreamCache
}

// liveSegment is one completed step of the in-flight turn. md belongs to the
// frozen segment; markdownStreamCache handles width changes.
type liveSegment struct {
	step      int
	content   string
	reasoning string
	tools     []*liveToolView
	md        *markdownStreamCache
}

// hasStepData reports whether the current live step has anything to render.
func (l *liveState) hasStepData() bool {
	return l.content != "" || l.reasoning != "" || len(l.tools) > 0
}

// freezeCurrentStep moves the current step into segments (chronological) and
// clears the per-step state. A non-rendering step (such as one superseded
// immediately by the next step_started) is dropped instead of leaving a gap.
func (l *liveState) freezeCurrentStep() {
	if l.hasStepData() {
		seg := liveSegment{step: l.step, content: l.content, reasoning: l.reasoning, md: l.md}
		if len(l.tools) > 0 {
			seg.tools = append([]*liveToolView(nil), l.tools...)
		}
		l.segments = append(l.segments, seg)
	}
	l.content = ""
	l.reasoning = ""
	l.tools = nil
	l.md = nil
}

func (u *vimUI) ensureLiveTool(ev wire.StreamEvent) *liveToolView {
	var found *liveToolView
	if ev.CallID != "" {
		for _, t := range u.live.tools {
			if t.callID == ev.CallID {
				found = t
				break
			}
		}
	}
	if found == nil {
		for _, t := range u.live.tools {
			if t.index == ev.Index {
				found = t
				break
			}
		}
	}
	if found == nil {
		found = &liveToolView{index: ev.Index}
		u.live.tools = append(u.live.tools, found)
	}
	if ev.CallID != "" && found.callID == "" {
		found.callID = ev.CallID
	}
	if ev.Name != "" {
		found.name = ev.Name
	}
	return found
}

// applyStreamEvent updates the transient live block for the active chat. It
// returns false for stale sequences (late events after finish/interrupt).
func (u *vimUI) applyStreamEvent(seq int, ev wire.StreamEvent) bool {
	if !u.busy || seq != u.activeSeq {
		return false
	}
	if !u.live.active {
		u.live = liveState{active: true, seq: seq}
	}
	switch ev.Type {
	case wire.StreamEventStepStarted:
		if u.live.step != ev.Step {
			// A new step must not inherit the previous step's cached rows.
			// Freeze the finished step (including its tool rows) ahead of it.
			u.live.freezeCurrentStep()
		}
		u.live.step = ev.Step
		u.live.compacting = false
	case wire.StreamEventCompaction:
		u.live.compacting = true
		u.live.md = nil
	case wire.StreamEventTextDelta:
		u.live.content += ev.Delta
	case wire.StreamEventReasoningDelta:
		u.live.reasoning += ev.Delta
	case wire.StreamEventToolCallStarted:
		u.live.compacting = false
		u.live.md = nil
		u.ensureLiveTool(ev)
	case wire.StreamEventToolCallDelta:
		t := u.ensureLiveTool(ev)
		t.arguments += ev.Delta
	case wire.StreamEventToolCallCompleted:
		t := u.ensureLiveTool(ev)
		t.arguments = ev.Arguments
	case wire.StreamEventToolResult:
		t := u.ensureLiveTool(ev)
		t.hasResult = true
		t.isError = ev.IsError
		if ev.Name != "" {
			t.name = ev.Name
		}
	}
	return true
}

// renderLiveLines renders the in-flight streaming block appended after the
// committed transcript. It is never added to u.log, so finishChat's final
// markdown/tool rendering is the single authoritative copy of the answer.
func (u *vimUI) renderLiveLines(width int) []renderedLog {
	l := &u.live
	if !l.active {
		return nil
	}
	if l.content == "" && l.reasoning == "" && len(l.tools) == 0 && l.step == 0 && !l.compacting {
		return nil
	}
	if width < 1 {
		width = 1
	}
	var out []renderedLog
	add := func(text string, kind logKind) {
		text = sanitizeDisplayLine(text)
		for _, line := range wrapDisplay(text, width) {
			out = append(out, renderedLog{text: line, kind: kind})
		}
	}
	status := u.t("live.streaming")
	if l.step > 0 {
		status += u.t("live.step", l.step)
	}
	if l.compacting {
		status = u.t("live.compacting")
	}
	add(status, logMeta)
	renderStep := func(reasoning, content string, tools []*liveToolView, md **markdownStreamCache) {
		if strings.TrimSpace(reasoning) != "" {
			add(u.t("live.reasoning"), logMeta)
			lines := strings.Split(strings.TrimRight(reasoning, "\n"), "\n")
			if len(lines) > 30 {
				lines = append([]string{"…"}, lines[len(lines)-30:]...)
			}
			for _, ln := range lines {
				add("  "+ln, logMeta)
			}
		}
		if content != "" {
			// Live assistant text goes through the same Markdown -> HTML -> ANSI
			// pipeline as committed transcript entries. Each step owns its
			// incremental cache, so freezing a finished step reuses its rows and
			// re-renders them on a width change instead of pinning them at the
			// tail after later step content.
			if *md == nil {
				*md = &markdownStreamCache{}
			}
			out = append(out, (*md).render(content, width, markdownColorEnabled())...)
		}
		for _, t := range tools {
			state := u.t("live.toolRunning")
			if t.hasResult {
				if t.isError {
					state = u.t("live.toolError")
				} else {
					state = u.t("live.toolDone")
				}
			}
			name := t.name
			if name == "" {
				name = u.t("live.toolFallback")
			}
			text := fmt.Sprintf("→ %s · %s", name, state)
			if t.arguments != "" {
				text += " · " + summarizeArguments(u.lang, t.arguments)
			}
			add(text, logTool)
		}
	}
	for i := range l.segments {
		seg := &l.segments[i]
		renderStep(seg.reasoning, seg.content, seg.tools, &seg.md)
	}
	renderStep(l.reasoning, l.content, l.tools, &l.md)
	return out
}
