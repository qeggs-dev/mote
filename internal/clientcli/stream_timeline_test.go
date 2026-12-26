package clientcli

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/wire"
)

func liveRowsText(rows []renderedLog) string {
	parts := make([]string, len(rows))
	for i := range rows {
		parts[i] = rows[i].text
	}
	return strings.Join(parts, "\n")
}

// A multi-step turn must render live steps in event order: the first step
// text and tool rows belong before the next step text, not pinned below the
// newest live content.
func TestLiveStreamRendersStepsChronologically(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Step: 1, Delta: "first look"})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "Checking the file."})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolCallStarted, Step: 1, Index: 0, CallID: "c1", Name: "read_file"})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolCallCompleted, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Arguments: `{"description":"Inspect a.txt","path":"a.txt"}`})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolResult, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Content: "hello", IsError: false})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 2})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Step: 2, Delta: "now decide"})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 2, Delta: "It says hello."})

	rows := u.renderLiveLines(innerWidth(u.width))
	joined := liveRowsText(rows)
	first := strings.Index(joined, "Checking the file.")
	tool := strings.Index(joined, "→ read_file")
	second := strings.Index(joined, "It says hello.")
	if first < 0 || tool < 0 || second < 0 {
		t.Fatalf("missing live rows in %q", joined)
	}
	r1 := strings.Index(joined, "first look")
	r2 := strings.Index(joined, "now decide")
	if r1 < 0 || r2 < 0 {
		t.Fatalf("missing per-step reasoning rows in %q", joined)
	}
	if !(r1 < first && first < tool && tool < r2 && r2 < second) {
		t.Fatalf("live steps are not chronological: want step1 reasoning < text < tool row < step2 reasoning < text, got %d, %d, %d, %d, %d in:\n%s", r1, first, tool, r2, second, joined)
	}
}

// A finished step tool row must move up (and eventually scroll off) as the
// next step streams more text; it must not stay pinned at the bottom.
func TestLiveToolRowScrollsUpWithNextStepOutput(t *testing.T) {
	u := newStreamingVimUI()
	u.width = 60
	u.height = 14
	u.setLanguage("en")
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "Checking the file."})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolCallStarted, Step: 1, Index: 0, CallID: "c1", Name: "read_file"})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolCallCompleted, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Arguments: `{"description":"Inspect a.txt","path":"a.txt"}`})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolResult, Step: 1, Index: 0, CallID: "c1", Name: "read_file", Content: "hello", IsError: false})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 2})

	findToolRow := func(lines []string) int {
		for i, ln := range lines {
			if strings.Contains(ln, "→ read_file") {
				return i
			}
		}
		return -1
	}
	before, _ := u.frameContent()
	beforeRow := findToolRow(before)
	if beforeRow < 0 {
		t.Fatalf("tool row was not visible in the before frame:\n%s", strings.Join(before, "\n"))
	}
	var b strings.Builder
	for i := 0; i < 18; i++ {
		b.WriteString("next step output line ")
		b.WriteString(strings.Repeat("x", 24))
		b.WriteString("\n\n")
	}
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 2, Delta: b.String()})
	after, _ := u.frameContent()
	afterRow := findToolRow(after)
	if afterRow >= 0 && afterRow >= beforeRow {
		t.Fatalf("tool row stayed pinned: before row %d, after row %d\nbefore:\n%s\nafter:\n%s", beforeRow, afterRow, strings.Join(before, "\n"), strings.Join(after, "\n"))
	}
	lay := u.layout()
	visible := after[:lay.logRows]
	if !strings.Contains(strings.Join(visible, "\n"), "next step output line") {
		t.Fatalf("newest step-2 output is not visible at the viewport tail:\n%s", strings.Join(visible, "\n"))
	}
}
