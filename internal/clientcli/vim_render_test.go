package clientcli

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

var ansiSeqRE = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func stripANSI(s string) string { return ansiSeqRE.ReplaceAllString(s, "") }

func framePlainRows(u *vimUI) []string {
	return strings.Split(stripANSI(u.renderFrame()), "\r\n")
}

func assertFrameShape(t *testing.T, u *vimUI) []string {
	t.Helper()
	rows := framePlainRows(u)
	if len(rows) != u.height {
		t.Fatalf("frame rows = %d, want %d", len(rows), u.height)
	}
	for i, row := range rows {
		if w := displayWidth(row); w > u.width {
			t.Errorf("row %d width = %d > %d: %q", i, w, u.width, row)
		}
	}
	return rows
}

func TestFrameLayoutStatusAndCursor(t *testing.T) {
	u := testUI(80, 24)
	raw := u.renderFrame()
	if !strings.HasPrefix(raw, "\x1b[?25l\x1b[H") {
		t.Fatalf("frame prefix = %q", raw[:min(len(raw), 30)])
	}
	if strings.Count(raw, "\r\n") != 23 {
		t.Fatalf("newline count = %d, want 23", strings.Count(raw, "\r\n"))
	}
	rows := assertFrameShape(t, u)
	joined := strings.Join(rows, "\n")
	for _, want := range []string{
		"welcome", "● INSERT · 输入", "CHAT", "Enter 发送", "Ctrl+J 换行",
		"? for shortcuts", "Ln 1/1", "❯ ", "输入消息，或 / 使用命令",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("frame missing %q\n%s", want, joined)
		}
	}
	lay := u.layout()
	if lay.logRows != 20 || lay.inputStartRow != 21 || lay.statusRow != 23 {
		t.Fatalf("layout = %+v", lay)
	}
	if rows[20] != strings.Repeat("─", 79) || rows[22] != strings.Repeat("─", 79) {
		t.Fatalf("rule rows mismatch: %q / %q", rows[20], rows[22])
	}
	if !strings.Contains(raw, "\x1b[22;3H\x1b[?25h") {
		t.Errorf("cursor is not shown at the prompt: %q", raw[len(raw)-120:])
	}
}

func TestRenderSlashMenuAndModes(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "/s")
	lay := u.layout()
	if lay.sugVisible != 2 {
		t.Fatalf("sugVisible = %d, want 2", lay.sugVisible)
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{"/status", "/sessions", "COMMAND", "● INSERT · 输入"} {
		if !strings.Contains(plain, want) {
			t.Errorf("slash frame missing %q\n%s", want, plain)
		}
	}

	// All commands are listed when only "/" is typed on a tall terminal.
	u = testUI(80, 24)
	feedText(u, "/")
	plain = stripANSI(u.renderFrame())
	for _, c := range slashCommands {
		if !strings.Contains(plain, c.name) {
			t.Errorf("bare / menu missing %s", c.name)
		}
	}

	u = testUI(80, 24)
	feedText(u, "hello")
	pressKey(u, keyEsc)
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "● NORMAL · 模态") || !strings.Contains(plain, "i/a 输入") {
		t.Errorf("NORMAL frame lacks mode label or hint:\n%s", plain)
	}
	if !strings.Contains(plain, "CHAT") {
		t.Error("NORMAL chat draft should still show CHAT")
	}

	u = testUI(80, 24)
	u.busy = true
	u.activeSeq = 1
	u.started = u.now()
	u.spin = 2
	u.pendingText = "hello"
	raw := u.renderFrame()
	plain = stripANSI(raw)
	for _, want := range []string{"Thinking…", "Esc / Ctrl+C 中断", "等待回复中"} {
		if !strings.Contains(plain, want) {
			t.Errorf("busy frame missing %q\n%s", want, plain)
		}
	}
	if !strings.HasSuffix(raw, "\x1b[?25l") {
		t.Error("cursor should be hidden while busy")
	}

	u.busy = false
	u.activeSeq = 0
	u.height = 40
	u.showHelp = true
	plain = stripANSI(u.renderFrame())
	for _, want := range []string{"快捷键 Shortcuts", "Shift+Enter", "Ctrl+J", "NORMAL 模态", "u 撤销"} {
		if !strings.Contains(plain, want) {
			t.Errorf("help frame missing %q\n%s", want, plain)
		}
	}
}

func TestRenderMultilineInputGrowsAndScrolls(t *testing.T) {
	u := testUI(80, 24)
	for i := 0; i < 12; i++ {
		feedText(u, "line")
		pressKey(u, keyNewline)
	}
	lay := u.layout()
	if lay.inputVisible != 8 {
		t.Fatalf("inputVisible = %d, want cap 8", lay.inputVisible)
	}
	if lay.inputFirst != 5 || lay.cursorRow != 12 {
		t.Fatalf("input window: first=%d cursorRow=%d", lay.inputFirst, lay.cursorRow)
	}
	rows := assertFrameShape(t, u)
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, "↥ ") {
		t.Errorf("scrolled prompt should mark hidden rows above:\n%s", joined)
	}
	if !strings.Contains(joined, "line") {
		t.Error("input text is missing from the frame")
	}
	// Cursor remains inside the visible input window.
	curRow := lay.inputStartRow + (lay.cursorRow - lay.inputFirst)
	if curRow < lay.inputStartRow || curRow >= lay.bottomRuleRow {
		t.Fatalf("cursor row %d outside input window [%d,%d)", curRow, lay.inputStartRow, lay.bottomRuleRow)
	}
	if !strings.Contains(u.renderFrame(), fmt.Sprintf("\x1b[%d;%dH", curRow+1, 3)) {
		t.Errorf("missing cursor position for the wrapped input")
	}
}

func TestRenderSurvivesSmallTerminals(t *testing.T) {
	for _, sz := range [][2]int{{24, 6}, {32, 8}, {40, 12}, {60, 20}, {80, 24}, {120, 40}} {
		u := testUI(sz[0], sz[1])
		feedText(u, "/")
		u.height = sz[1]
		rows := framePlainRows(u)
		if len(rows) != sz[1] {
			t.Errorf("%dx%d: rows = %d", sz[0], sz[1], len(rows))
		}
		for i, r := range rows {
			if displayWidth(r) > sz[0] {
				t.Errorf("%dx%d row %d too wide (%d): %q", sz[0], sz[1], i, displayWidth(r), r)
			}
		}
		u2 := testUI(sz[0], sz[1])
		feedText(u2, "long text that wraps around the prompt width and keeps going 中文中文")
		rows = framePlainRows(u2)
		if len(rows) != sz[1] {
			t.Errorf("%dx%d text: rows = %d", sz[0], sz[1], len(rows))
		}
		for i, r := range rows {
			if displayWidth(r) > sz[0] {
				t.Errorf("%dx%d text row %d too wide (%d): %q", sz[0], sz[1], i, displayWidth(r), r)
			}
		}
	}
}

func TestTranscriptScrollWithPageKeys(t *testing.T) {
	u := testUI(80, 12)
	for i := 0; i < 30; i++ {
		u.log.append(fmt.Sprintf("line-%02d", i), logPlain)
	}
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, "line-29") || strings.Contains(plain, "line-00") {
		t.Fatalf("tail view wrong: %q", plain)
	}
	before := u.scroll
	_ = before
	pressKey(u, keyPageUp)
	if u.scroll == 0 {
		t.Fatal("PageUp did not scroll the transcript")
	}
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "回溯") {
		t.Error("scroll indicator missing from status line")
	}
	if strings.Contains(plain, "line-29") {
		t.Error("tail line still visible after scrolling back")
	}
	scrolled := u.scroll
	for i := 0; i < 200; i++ {
		pressKey(u, keyPageUp)
	}
	if u.scroll <= scrolled || u.scroll != u.maxScroll() {
		t.Fatalf("scroll not clamped: %d max=%d", u.scroll, u.maxScroll())
	}
	for i := 0; i < 200; i++ {
		pressKey(u, keyPageDown)
	}
	if u.scroll != 0 {
		t.Fatalf("PageDown did not return to tail: %d", u.scroll)
	}
	if !strings.Contains(stripANSI(u.renderFrame()), "line-29") {
		t.Error("tail line did not return after PageDown")
	}
}

func TestElapsedAndSpinnerFrame(t *testing.T) {
	base := time.Unix(5000, 0)
	u := testUI(80, 24)
	u.now = func() time.Time { return base }
	u.busy = true
	u.started = base
	u.spin = 0
	frame0 := u.spinnerFrame()
	u.spin = 1
	if frame0 == u.spinnerFrame() {
		t.Fatal("spinner did not advance")
	}
	u.now = func() time.Time { return base.Add(1500 * time.Millisecond) }
	if got := formatElapsed(u.elapsed()); got != "1.5s" {
		t.Errorf("formatElapsed = %q", got)
	}
}
