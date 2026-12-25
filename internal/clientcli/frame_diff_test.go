package clientcli

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/wire"
)

var frameRowAddressRE = regexp.MustCompile("\x1b\\[(\\d+);1H")

// patchAddressedRows returns the zero-based terminal rows a diff patch
// addresses with CSI row positioning. Row writes are the only sequences using
// column 1 (the visible cursor never sits in column 1), so the cursor
// positioning sequence at the end of a patch cannot be mistaken for a row.
func patchAddressedRows(patch string) []int {
	matches := frameRowAddressRE.FindAllStringSubmatch(patch, -1)
	rows := make([]int, 0, len(matches))
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		rows = append(rows, n-1)
	}
	return rows
}

func changedFrameRows(prev, cur []string) []int {
	rows := make([]int, 0, 4)
	for i := 0; i < len(cur) && i < len(prev); i++ {
		if prev[i] != cur[i] {
			rows = append(rows, i)
		}
	}
	return rows
}

func assertDiffMatchesChangedRows(t *testing.T, prev []string, w *frameWriter, patch string) []int {
	t.Helper()
	changed := changedFrameRows(prev, w.prev.lines)
	got := patchAddressedRows(patch)
	if !reflect.DeepEqual(got, changed) {
		t.Fatalf("addressed rows = %v, changed rows = %v\npatch=%q", got, changed, patch)
	}
	for _, r := range changed {
		if r < 0 || r >= len(w.prev.lines) {
			t.Fatalf("changed row %d out of range", r)
		}
	}
	return changed
}

func TestFrameWriterFirstFrameFullThenOnlyChangedRows(t *testing.T) {
	u := testUI(80, 24)
	w := &frameWriter{}
	first := w.next(u)
	if first != u.renderFrame() {
		t.Fatalf("first frame is not the canonical full renderFrame output")
	}
	if !strings.HasPrefix(first, "\x1b[?25l\x1b[H") {
		t.Fatalf("first frame is not a full repaint: %q", first[:min(len(first), 30)])
	}
	if w.FullFrames != 1 || w.DiffFrames != 0 {
		t.Fatalf("writer stats after first frame: full=%d diff=%d", w.FullFrames, w.DiffFrames)
	}
	if second := w.next(u); second != "" {
		t.Fatalf("unchanged second frame wrote %d bytes", len(second))
	}
	if w.EmptyFrames != 1 {
		t.Fatalf("empty frames = %d, want 1", w.EmptyFrames)
	}

	feedText(u, "hello world")
	prev := append([]string(nil), w.prev.lines...)
	patch := w.next(u)
	changed := assertDiffMatchesChangedRows(t, prev, w, patch)
	if len(changed) == 0 {
		t.Fatal("typing did not change any rows")
	}
	if !strings.HasPrefix(patch, "\x1b[?25l") {
		t.Errorf("a visible cursor must be hidden before rewriting rows: %q", patch)
	}
	if !strings.HasSuffix(patch, "\x1b[?25h") {
		t.Errorf("cursor should be shown again at the end of the patch: %q", patch)
	}
	if !strings.Contains(patch, "hello world") {
		t.Errorf("typed text missing from diff patch: %q", patch)
	}
	if strings.Contains(patch, "welcome") {
		t.Errorf("unchanged transcript row was re-sent in diff patch: %q", patch)
	}
	if len(patch) >= len(first) {
		t.Errorf("diff patch (%d bytes) should be smaller than the full frame (%d bytes)", len(patch), len(first))
	}
	if w.FullFrames != 1 || w.DiffFrames != 1 {
		t.Errorf("writer stats: full=%d diff=%d, want 1/1", w.FullFrames, w.DiffFrames)
	}
	if again := w.next(u); again != "" {
		t.Errorf("unchanged frame after diff wrote %d bytes", len(again))
	}
}

func TestFrameWriterClearsShrunkRowAndKeepsTerminalInvariants(t *testing.T) {
	u := testUI(80, 24)
	w := &frameWriter{}
	_ = w.next(u)
	feedText(u, "abcdefghij")
	_ = w.next(u)
	prev := append([]string(nil), w.prev.lines...)
	pressCtrl(u, 'u') // kill to line start: the input row gets much shorter
	patch := w.next(u)
	changed := assertDiffMatchesChangedRows(t, prev, w, patch)
	foundInput := false
	for _, row := range changed {
		if strings.Contains(prev[row], "abcdefghij") {
			foundInput = true
			if !strings.Contains(patch, fmt.Sprintf("\x1b[%d;1H", row+1)) {
				t.Fatalf("shrunk input row %d is not addressed by the patch", row)
			}
		}
	}
	if !foundInput {
		t.Fatalf("the shrunk input row was not detected as changed: %v", changed)
	}
	if strings.Contains(patch, "abcdefghij") {
		t.Errorf("old input text leaked into the patch: %q", patch)
	}
	if strings.Count(patch, "\x1b[0m\x1b[K") != len(changed) {
		t.Errorf("each changed row must end in reset + erase-to-end-of-line: %q", patch)
	}
	if strings.Contains(stripANSI(patch), "abcdefghij") {
		t.Errorf("stale text remains visible in the patch's plain view")
	}
	// The screen rows are always exactly height rows and fit the terminal.
	_ = assertFrameShape(t, u)
}

func TestFrameWriterCursorHideShowTransitions(t *testing.T) {
	u := testUI(80, 24)
	w := &frameWriter{}
	first := w.next(u)
	if !strings.HasSuffix(first, "\x1b[?25h") {
		t.Fatalf("normal frame should end with a visible cursor: %q", first[len(first)-40:])
	}
	u.busy = true
	u.activeSeq = 1
	u.started = u.now()
	prev := append([]string(nil), w.prev.lines...)
	busyPatch := w.next(u)
	assertDiffMatchesChangedRows(t, prev, w, busyPatch)
	if !strings.Contains(busyPatch, "\x1b[?25l") {
		t.Errorf("busy patch must hide the cursor before rewriting rows: %q", busyPatch)
	}
	if strings.Contains(busyPatch, "\x1b[?25h") {
		t.Errorf("busy patch must not show the cursor: %q", busyPatch)
	}
	if strings.Count(busyPatch, "\x1b[?25l") != 1 {
		t.Errorf("cursor hide emitted more than once in one patch: %q", busyPatch)
	}
	if !w.prev.cursor.hidden {
		t.Error("writer snapshot did not record the hidden cursor state")
	}
	if w.next(u) != "" {
		t.Error("unchanged busy frame should write nothing")
	}
	u.busy = false
	u.activeSeq = 0
	prev = append([]string(nil), w.prev.lines...)
	shown := w.next(u)
	assertDiffMatchesChangedRows(t, prev, w, shown)
	if !strings.HasSuffix(shown, "\x1b[?25h") {
		t.Errorf("returning to normal mode must show the cursor: %q", shown)
	}
}

func TestFrameWriterFullRedrawOnResizeInvalidateAndLanguage(t *testing.T) {
	u := testUI(80, 24)
	w := &frameWriter{}
	_ = w.next(u)

	u.width, u.height = 60, 20
	resized := w.next(u)
	if !strings.HasPrefix(resized, "\x1b[?25l\x1b[H") {
		t.Fatalf("resize must paint a full frame, got %q", resized[:min(len(resized), 30)])
	}
	if resized != u.renderFrame() {
		t.Fatal("resize frame differs from renderFrame at the new size")
	}
	if w.FullFrames != 2 {
		t.Fatalf("full frames after resize = %d, want 2", w.FullFrames)
	}
	if w.next(u) != "" {
		t.Fatal("frame after resize should be an empty diff")
	}

	w.invalidate()
	if inv := w.next(u); !strings.HasPrefix(inv, "\x1b[?25l\x1b[H") || inv != u.renderFrame() {
		t.Fatal("invalidate() did not force a complete repaint")
	}
	if w.FullFrames != 3 {
		t.Fatalf("full frames after invalidate = %d, want 3", w.FullFrames)
	}

	u.setLanguage("en")
	langPatch := w.next(u)
	if !strings.HasPrefix(langPatch, "\x1b[?25l\x1b[H") {
		t.Fatalf("language change must repaint completely: %q", langPatch[:min(len(langPatch), 30)])
	}
	if strings.Count(langPatch, "\r\n") != u.height-1 {
		t.Fatalf("language full frame has %d row separators, want %d", strings.Count(langPatch, "\r\n"), u.height-1)
	}
}

func TestFrameWriterStreamsLiveMarkdownTailOnly(t *testing.T) {
	u := testUI(80, 24)
	u.log.appendMarkdown("# Committed\n\ncommitted paragraph text")
	u.busy = true
	u.activeSeq = 7
	u.nextSeq = 7
	w := &frameWriter{}
	full := w.next(u)
	committedRows := len(u.log.renderLines(innerWidth(80)))
	fullBytes := len(full)

	// A stable prefix paragraph followed by an open tail paragraph.
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	base := strings.Repeat("stable prefix paragraph with **bold** and `code`. ", 3) + "\n\nTail"
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: base})
	_ = w.next(u)
	parsesBefore := u.log.mdParses

	steps := 40
	totalBytes, totalRows := 0, 0
	for i := 0; i < steps; i++ {
		prev := append([]string(nil), w.prev.lines...)
		u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: fmt.Sprintf(" word%d", i)})
		patch := w.next(u)
		if patch == "" {
			t.Fatalf("step %d: delta did not change the rendered frame", i)
		}
		changed := assertDiffMatchesChangedRows(t, prev, w, patch)
		for _, row := range changed {
			if row < committedRows {
				t.Fatalf("step %d: committed transcript row %d was re-sent\npatch=%q", i, row, patch)
			}
		}
		if strings.Contains(patch, "Committed") || strings.Contains(patch, "committed paragraph") {
			t.Fatalf("step %d: committed transcript content leaked into patch", i)
		}
		totalBytes += len(patch)
		totalRows += len(changed)
	}
	if totalRows >= steps*u.height/4 {
		t.Fatalf("streamed %d deltas sent %d rows; expected incremental tail rows, not full-screen repaints", steps, totalRows)
	}
	if totalBytes >= fullBytes*steps/4 {
		t.Fatalf("streamed %d deltas wrote %d bytes vs full frame %d bytes; expected near-incremental output", steps, totalBytes, fullBytes)
	}
	if u.log.mdParses != parsesBefore {
		t.Fatalf("committed Markdown was re-parsed while streaming: %d -> %d", parsesBefore, u.log.mdParses)
	}
	if hits := u.log.cacheHits; hits == 0 {
		t.Error("committed transcript cache was not hit during streaming frames")
	}
	if c := u.live.md; c == nil || c.stats.StableRenders == 0 || c.stats.ReusedUpdates < steps {
		t.Fatalf("live Markdown cache did not reuse the stable prefix: %+v", c)
	}
}

func TestFrameWriterRetroactiveTableRewriteResendsEarlierRows(t *testing.T) {
	for _, width := range []int{48, 80} {
		t.Run(fmt.Sprintf("width%d", width), func(t *testing.T) {
			u := newVimUI(width, 24, &logView{})
			u.setLanguage("en")
			u.busy = true
			u.activeSeq = 7
			u.nextSeq = 7
			w := &frameWriter{}
			_ = w.next(u)

			feed := func(delta string) string {
				t.Helper()
				prev := append([]string(nil), w.prev.lines...)
				if !u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: delta}) {
					t.Fatal("stream delta rejected")
				}
				patch := w.next(u)
				assertDiffMatchesChangedRows(t, prev, w, patch)
				return patch
			}

			_ = feed("| 名称 | Value |\n| --- | --- |\n| a | <span style=\"color:#ff0000\">one</span> |\n")
			prev := append([]string(nil), w.prev.lines...)
			beforeRows := prev
			patch := feed("| 这是一个非常长的中文单元格需要换行 | x |\n")
			addr := patchAddressedRows(patch)
			inAddr := func(row int) bool {
				for _, a := range addr {
					if a == row {
						return true
					}
				}
				return false
			}
			tableTop, headerRow := -1, -1
			for i, line := range beforeRows {
				plain := stripANSI(line)
				if tableTop < 0 && strings.Contains(plain, "┌") {
					tableTop = i
				}
				if headerRow < 0 && strings.Contains(plain, "名称") {
					headerRow = i
				}
			}
			if tableTop < 0 || headerRow < 0 {
				t.Fatalf("live table was not rendered before the wide row: %v", beforeRows)
			}
			for _, row := range []int{tableTop, headerRow} {
				if !inAddr(row) {
					t.Fatalf("earlier table row %d was not re-sent after width change; addressed=%v\npatch=%q", row, addr, patch)
				}
			}
			if !strings.Contains(stripANSI(patch), "这是一个非常长的中文单元格") {
				t.Errorf("new wide CJK row missing from patch: %q", patch)
			}
			// The live rows must still equal a one-shot render of all content.
			contentRows := u.renderLiveLines(innerWidth(width))[1:]
			want := renderMarkdown(u.live.content, innerWidth(width))
			if !markdownRowsEqual(contentRows, want) {
				t.Fatalf("live table rows differ from one-shot render\ngot  %q\nwant %q", markdownRowsText(contentRows), markdownRowsText(want))
			}

			// Closing the table freezes it: later deltas after a blank line must
			// not re-render or re-send any table row.
			_ = feed("\n\nAfter table ")
			c := u.live.md
			if c == nil || c.stableLen == 0 {
				t.Fatal("closed table followed by a paragraph did not freeze a stable prefix")
			}
			frozenLen, frozenRenders, frozenBytes := c.stableLen, c.stats.StableRenders, c.stats.StableBytes
			prev = append([]string(nil), w.prev.lines...)
			patch = feed("more tail words")
			if c.stableLen != frozenLen || c.stats.StableRenders != frozenRenders || c.stats.StableBytes != frozenBytes {
				t.Fatalf("frozen table prefix was re-rendered after a tail-only delta: %+v", c.stats)
			}
			changed := changedFrameRows(prev, w.prev.lines)
			for _, row := range changed {
				plain := stripANSI(w.prev.lines[row])
				if strings.ContainsAny(plain, "┌┬┐├┼┤└┴┘│") || strings.Contains(plain, "名称") {
					t.Fatalf("frozen table row %d was re-sent after the table closed\npatch=%q", row, patch)
				}
			}
			if strings.Contains(stripANSI(patch), "名称") {
				t.Errorf("patch unexpectedly contains old table text: %q", patch)
			}
		})
	}
}

func TestFrameWriterRetroactiveInlineAndBlockRewrites(t *testing.T) {
	cases := []struct {
		name   string
		before string
		after  string
		marker string
	}{
		{"emphasis", "**bold", "**", "bold"},
		{"list marker", "-", " item", "•"},
		{"inline code", "run `cmd", "` now", "cmd"},
		{"link", "see [docs](https://e.test", ") here", "docs"},
		{"setext", "Heading\n", "===\n", "Heading"},
		{"fence opener", "para\n``", "`\ncode line", "``"},
		{"table delimiter", "| A | B |\n| ---", " | --- |\n| 1 | 2 |", "| A | B |"},
		{"html anchor", "see <a href=\"https://e.test\">link", "</a> end", "link"},
		{"blockquote", "> quoted", " line\n", "quoted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := newVimUI(60, 20, &logView{})
			u.setLanguage("en")
			u.busy = true
			u.activeSeq = 7
			u.nextSeq = 7
			w := &frameWriter{}
			_ = w.next(u)
			u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: tc.before})
			_ = w.next(u)
			prev := append([]string(nil), w.prev.lines...)
			targetRow := -1
			for i, line := range prev {
				if strings.Contains(stripANSI(line), tc.marker) && i >= 1 {
					targetRow = i
					break
				}
			}
			if targetRow < 0 {
				t.Fatalf("marker %q not rendered before rewrite: %q", tc.marker, markdownRowsText(func() []renderedLog {
					var out []renderedLog
					for _, l := range prev {
						out = append(out, renderedLog{text: stripANSI(l)})
					}
					return out
				}()))
			}
			u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: tc.after})
			patch := w.next(u)
			changed := assertDiffMatchesChangedRows(t, prev, w, patch)
			if w.prev.lines[targetRow] == prev[targetRow] {
				t.Fatalf("target row %d was expected to be rewritten by the closing syntax", targetRow)
			}
			found := false
			for _, row := range changed {
				if row == targetRow {
					found = true
				}
			}
			if !found {
				t.Fatalf("rewritten earlier row %d was not re-sent; changed=%v patch=%q", targetRow, changed, patch)
			}
			if !strings.Contains(patch, fmt.Sprintf("\x1b[%d;1H", targetRow+1)) {
				t.Fatalf("patch does not address rewritten row %d: %q", targetRow, patch)
			}
			content := u.live.content
			got := u.renderLiveLines(innerWidth(60))[1:]
			want := renderMarkdown(content, innerWidth(60))
			if !markdownRowsEqual(got, want) {
				t.Fatalf("live rows differ from one-shot after rewrite\ngot  %q\nwant %q", markdownRowsText(got), markdownRowsText(want))
			}
		})
	}
}

func TestFrameWriterCJKMarkdownSelectionAndQuoteDiff(t *testing.T) {
	u := newVimUI(60, 20, &logView{})
	u.setLanguage("en")
	u.busy = true
	u.activeSeq = 7
	u.nextSeq = 7
	w := &frameWriter{}
	_ = w.next(u)
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "# 标题 中文\n\n**粗体** 与 `代码`\n\nsecond line"})
	prev := append([]string(nil), w.prev.lines...)
	patch := w.next(u)
	assertDiffMatchesChangedRows(t, prev, w, patch)
	if !strings.Contains(patch, "\x1b[1m") {
		t.Errorf("live Markdown SGR (bold) missing from diff patch: %q", patch)
	}
	if !strings.Contains(stripANSI(patch), "粗体") || !strings.Contains(stripANSI(patch), "标题") {
		t.Errorf("CJK Markdown text missing from diff patch: %q", stripANSI(patch))
	}
	for _, row := range w.prev.lines {
		if displayWidth(stripANSI(row)) > 60 {
			t.Fatalf("CJK row wider than terminal: %q", stripANSI(row))
		}
	}

	// Selection + pending quote preview on a non-busy transcript.
	u2 := selUI(60, 20, "alpha line", "beta 中文 line", "gamma line")
	w2 := &frameWriter{}
	_ = w2.next(u2)
	lines := u2.transcriptLines()
	target := -1
	for i, l := range lines {
		if l.text == "beta 中文 line" {
			target = i
		}
	}
	if target < 0 {
		t.Fatalf("selection target missing: %+v", lines)
	}
	dragTranscript(u2, target, 0, target, displayWidth("beta 中文 line")-1)
	prev2 := append([]string(nil), w2.prev.lines...)
	patch2 := w2.next(u2)
	assertDiffMatchesChangedRows(t, prev2, w2, patch2)
	if !strings.Contains(patch2, "\x1b[7m") {
		t.Errorf("selection highlight was not re-sent in the diff: %q", patch2)
	}
	if !strings.Contains(stripANSI(patch2), "beta 中文 line") {
		t.Errorf("selected row missing from diff: %q", patch2)
	}
	if strings.Contains(patch2, "alpha line") {
		t.Errorf("unchanged transcript row re-sent during selection: %q", patch2)
	}
	if !strings.Contains(stripANSI(patch2), u2.t("quote.previewLabel")) {
		t.Errorf("pending-quote preview rows not sent in diff: %q", stripANSI(patch2))
	}
	if !strings.Contains(stripANSI(patch2), "> beta 中文 line") {
		t.Errorf("quote preview text missing from diff: %q", stripANSI(patch2))
	}
}
