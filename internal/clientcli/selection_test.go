package clientcli

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func selUI(w, h int, lines ...string) *vimUI {
	log := &logView{}
	for _, line := range lines {
		log.append(line, logPlain)
	}
	u := newVimUI(w, h, log)
	u.setLanguage("en")
	return u
}

// mouseAt translates a rendered transcript line/cell to the 1-based SGR mouse
// column/row that currently addresses it.
func mouseAt(u *vimUI, kind keyKind, line, col int) keyEvent {
	lines := u.transcriptLines()
	start, _ := transcriptWindow(len(lines), u.layout().logRows, u.scroll)
	return keyEvent{kind: kind, col: col + 1, row: line - start + 1}
}

func dragTranscript(u *vimUI, aLine, aCol, bLine, bCol int) {
	u.handleKey(mouseAt(u, keyMouseDown, aLine, aCol))
	u.handleKey(mouseAt(u, keyMouseDrag, bLine, bCol))
	u.handleKey(mouseAt(u, keyMouseUp, bLine, bCol))
}

func assertFit(t *testing.T, u *vimUI) []string {
	t.Helper()
	rows := framePlainRows(u)
	if len(rows) != maxInt(u.height, 6) {
		t.Fatalf("frame rows = %d, want %d", len(rows), u.height)
	}
	for i, row := range rows {
		if w := displayWidth(row); w > u.width {
			t.Errorf("row %d width = %d > %d: %q", i, w, u.width, row)
		}
	}
	return rows
}

func TestKeySourceSGRMousePressDragRelease(t *testing.T) {
	in := "\x1b[<0;3;2M\x1b[<32;5;2M\x1b[<32;6;3M\x1b[<0;7;3m"
	got := collectKeys(t, in)
	want := []keyEvent{
		{kind: keyMouseDown, col: 3, row: 2},
		{kind: keyMouseDrag, col: 5, row: 2},
		{kind: keyMouseDrag, col: 6, row: 3},
		{kind: keyMouseUp, col: 7, row: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded = %+v, want %+v", got, want)
	}
}

func TestMouseDragSelectsSingleLineAndClickClears(t *testing.T) {
	u := selUI(40, 12, "hello world")
	before := framePlainRows(u)
	dragTranscript(u, 0, 1, 0, 7)
	if u.pendingQuote != "> ello wo" {
		t.Fatalf("pendingQuote = %q, want %q", u.pendingQuote, "> ello wo")
	}
	if !u.hasSel || u.visual || u.mouseDown {
		t.Fatalf("selection state hasSel=%v visual=%v mouseDown=%v", u.hasSel, u.visual, u.mouseDown)
	}
	if got := selectionTextFor(u.transcriptLines(), u.sel); got != "ello wo" {
		t.Fatalf("selected text = %q", got)
	}
	rows := assertFit(t, u)
	lay := u.layout()
	for i := 0; i < lay.logRows; i++ {
		if rows[i] != before[i] {
			t.Fatalf("selection changed visible transcript row %d: %q != %q", i, rows[i], before[i])
		}
	}
	raw := u.renderFrame()
	if !strings.Contains(raw, "\x1b[7m") {
		t.Fatalf("confirmed selection is not highlighted: %q", raw)
	}
	if strings.Contains(raw, "\x1b[7m\x1b[1m\x1b[4m") {
		t.Fatalf("mouse-confirmed selection should not draw the keyboard cursor: %q", raw)
	}

	// A plain click (press + release without dragging) clears the quote.
	u.handleKey(mouseAt(u, keyMouseDown, 0, 2))
	u.handleKey(mouseAt(u, keyMouseUp, 0, 2))
	if u.pendingQuote != "" || u.hasSel || u.mouseDown {
		t.Fatalf("click did not clear selection: quote=%q hasSel=%v", u.pendingQuote, u.hasSel)
	}
}

func TestMouseDragSelectsMultipleLinesWithBlankLine(t *testing.T) {
	u := selUI(40, 14, "alpha\n\nbeta")
	lines := u.transcriptLines()
	if len(lines) != 3 || lines[0].text != "alpha" || lines[1].text != "" || lines[2].text != "beta" {
		t.Fatalf("unexpected transcript %+v", lines)
	}
	dragTranscript(u, 0, 2, 2, 1)
	if got := selectionTextFor(lines, u.sel); got != "pha\n\nbe" {
		t.Fatalf("selected text = %q", got)
	}
	if u.pendingQuote != "> pha\n> \n> be" {
		t.Fatalf("pendingQuote = %q", u.pendingQuote)
	}
}

func TestMouseDragWideCharactersAreNeverSplit(t *testing.T) {
	u := selUI(40, 12, "中文ab测试")
	if selectionCellAt("中文ab测试", 1) != 0 {
		t.Fatalf("cell 1 should snap to the start of 中: %d", selectionCellAt("中文ab测试", 1))
	}
	if selectionCellAt("中文ab测试", 7) != 6 {
		t.Fatalf("cell 7 should snap to the start of 测: %d", selectionCellAt("中文ab测试", 7))
	}
	before := framePlainRows(u)
	dragTranscript(u, 0, 1, 0, 7)
	if u.pendingQuote != "> 中文ab测" {
		t.Fatalf("pendingQuote = %q, want %q", u.pendingQuote, "> 中文ab测")
	}
	rows := assertFit(t, u)
	if rows[0] != before[0] {
		t.Fatalf("wide-char highlight changed the plain row: %q != %q", rows[0], before[0])
	}
	if !strings.Contains(u.renderFrame(), "\x1b[7m中\x1b[27m") {
		t.Fatalf("whole wide rune was not highlighted: %q", u.renderFrame())
	}
}

func TestHighlightLinePreservesSGRAndWidths(t *testing.T) {
	styled := "\x1b[1mabc\x1b[0m def"
	out := highlightLine(styled, 1, 5, -1)
	if stripANSI(out) != "abc def" || displayWidth(stripANSI(out)) != displayWidth("abc def") {
		t.Fatalf("highlight changed visible text: %q", out)
	}
	if !strings.HasPrefix(out, "\x1b[1m") || !strings.Contains(out, "\x1b[0m") {
		t.Fatalf("original SGR lost: %q", out)
	}
	if !strings.Contains(out, "\x1b[7mb\x1b[27m") || !strings.Contains(out, "\x1b[7m \x1b[27m") {
		t.Fatalf("selected cells were not wrapped in reverse without touching SGR: %q", out)
	}
	cursor := highlightLine(styled, 1, 5, 2)
	if stripANSI(cursor) != "abc def" {
		t.Fatalf("cursor highlight changed visible text: %q", cursor)
	}
	if !strings.Contains(cursor, "\x1b[7m\x1b[1m\x1b[4mc\x1b[27m\x1b[1m\x1b[24m") {
		t.Fatalf("cursor cell did not get and restore the distinct style: %q", cursor)
	}
	wide := highlightLine("中文字", 1, 3, 2)
	if stripANSI(wide) != "中文字" || displayWidth(stripANSI(wide)) != 6 {
		t.Fatalf("wide highlight changed width: %q", wide)
	}
	if !strings.Contains(wide, "\x1b[7m中\x1b[27m") || !strings.Contains(wide, "\x1b[7m\x1b[1m\x1b[4m文") {
		t.Fatalf("wide runes were split or not highlighted whole: %q", wide)
	}
}

func TestMouseSelectionPreservesStyledAndTableWidths(t *testing.T) {
	u := selUI(80, 20)
	u.log.appendMarkdown("**bold** and *em* text")
	u.log.appendMarkdown("| A | B |\n|---|---|\n| x | y |")
	lines := u.transcriptLines()
	if len(lines) < 5 {
		t.Fatalf("expected rendered markdown and table lines, got %+v", lines)
	}
	before := framePlainRows(u)
	beforeLogRows := u.layout().logRows
	beforeTranscript := append([]string(nil), before[:beforeLogRows]...)
	dragTranscript(u, 0, 0, 0, displayWidth(lines[0].text)-1)
	if u.pendingQuote != "> "+lines[0].text {
		t.Fatalf("quote = %q, want %q", u.pendingQuote, "> "+lines[0].text)
	}
	raw := u.renderFrame()
	if !strings.Contains(raw, "\x1b[7m") {
		t.Fatal("styled line has no selection highlight")
	}
	if !strings.Contains(raw, "\x1b[1m") {
		t.Fatal("markdown bold SGR disappeared while highlighting")
	}
	rows := assertFit(t, u)
	lay := u.layout()
	start, end := transcriptWindow(len(lines), lay.logRows, 0)
	for i := start; i < end; i++ {
		if rows[i-start] != lines[i].text {
			t.Fatalf("row %d changed visibly: %q != %q", i-start, rows[i-start], lines[i].text)
		}
	}
	_ = beforeTranscript
	_ = beforeLogRows

	// Select a whole table row: widths must not grow and the table stays intact.
	u2 := selUI(80, 20)
	u2.log.appendMarkdown("| A | B |\n|---|---|\n| x | y |")
	tbl := u2.transcriptLines()
	row := -1
	for i, l := range tbl {
		if strings.HasPrefix(strings.TrimSpace(l.text), "│ x") || strings.Contains(l.text, " x ") {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("did not find table data row in %+v", tbl)
	}
	beforeTbl := framePlainRows(u2)
	beforeTblRows := u2.layout().logRows
	beforeTblTranscript := append([]string(nil), beforeTbl[:beforeTblRows]...)
	dragTranscript(u2, row, 0, row, displayWidth(tbl[row].text)-1)
	if !strings.HasPrefix(u2.pendingQuote, "> ") || strings.Contains(u2.pendingQuote, "\x1b") {
		t.Fatalf("table quote = %q", u2.pendingQuote)
	}
	_ = beforeTblTranscript
	_ = beforeTblRows
	rows2 := assertFit(t, u2)
	lay2 := u2.layout()
	start2, end2 := transcriptWindow(len(tbl), lay2.logRows, 0)
	for i := start2; i < end2; i++ {
		if rows2[i-start2] != tbl[i].text {
			t.Fatalf("table row %d changed visibly: %q != %q", i-start2, rows2[i-start2], tbl[i].text)
		}
	}
}

func TestMouseSelectionReplacementAndOutsideClickClear(t *testing.T) {
	u := selUI(40, 12, "hello world")
	dragTranscript(u, 0, 0, 0, 4)
	if u.pendingQuote != "> hello" {
		t.Fatalf("first quote = %q", u.pendingQuote)
	}
	dragTranscript(u, 0, 6, 0, 10)
	if u.pendingQuote != "> world" {
		t.Fatalf("replacement quote = %q, want %q", u.pendingQuote, "> world")
	}
	lo, hi := selectionEndpoints(u.sel)
	if lo != (selPoint{line: 0, col: 6}) || hi != (selPoint{line: 0, col: 10}) {
		t.Fatalf("new selection endpoints = %+v .. %+v", lo, hi)
	}
	// A left press on the input/status chrome (outside the transcript) clears.
	lay := u.layout()
	u.handleKey(keyEvent{kind: keyMouseDown, col: 3, row: lay.logRows + 2})
	if u.pendingQuote != "" || u.hasSel || u.visual || u.mouseDown {
		t.Fatalf("outside click did not clear pending selection: %q %v", u.pendingQuote, u.hasSel)
	}
	u.handleKey(keyEvent{kind: keyMouseUp, col: 3, row: lay.logRows + 2})
	if u.pendingQuote != "" || u.hasSel {
		t.Fatalf("outside release resurrected a selection: %q", u.pendingQuote)
	}
}

func TestMouseDragClampsToVisibleTranscript(t *testing.T) {
	u := selUI(40, 12, "hello world")
	u.handleKey(keyEvent{kind: keyMouseDown, col: 3, row: 1})   // line 0 col 2
	u.handleKey(keyEvent{kind: keyMouseDrag, col: 20, row: 50}) // far below the screen
	u.handleKey(keyEvent{kind: keyMouseUp, col: 20, row: 50})
	if u.pendingQuote != "> llo world" {
		t.Fatalf("clamped quote = %q, want %q", u.pendingQuote, "> llo world")
	}
	for _, ev := range []keyEvent{
		{kind: keyMouseDrag, col: 1, row: 1},
		{kind: keyMouseUp, col: 1, row: 1},
	} {
		u.handleKey(ev)
	}
	if u.mouseDown {
		t.Fatal("stray drag/up without press left mouseDown set")
	}
}

func TestMouseSelectionDisabledInHelpChooserAndApproval(t *testing.T) {
	// Help: any other key closes it; the leftover drag/up must not select.
	u := selUI(50, 16, "alpha beta")
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if !u.showHelp {
		t.Fatal("? did not open help")
	}
	u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	if u.showHelp {
		t.Fatal("mouse press should close help like any other key")
	}
	u.handleKey(keyEvent{kind: keyMouseDrag, col: 5, row: 1})
	u.handleKey(keyEvent{kind: keyMouseUp, col: 5, row: 1})
	if u.hasSel || u.pendingQuote != "" || u.visual {
		t.Fatalf("help key leaked into a selection: %q", u.pendingQuote)
	}

	// Chooser: ignores mouse selection events and stays open.
	uc := selUI(50, 16, "alpha beta")
	uc.sessionChooser = &chosPicker{}
	uc.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	uc.handleKey(keyEvent{kind: keyMouseDrag, col: 5, row: 1})
	uc.handleKey(keyEvent{kind: keyMouseUp, col: 5, row: 1})
	if uc.sessionChooser == nil || uc.hasSel || uc.pendingQuote != "" {
		t.Fatalf("chooser mouse events started a selection (chooser=%v sel=%v quote=%q)", uc.sessionChooser, uc.hasSel, uc.pendingQuote)
	}

	// Approval: the card owns the keyboard/input; no transcript selection.
	ua := selUI(80, 24, "alpha beta")
	ua.busy = true
	ua.activeSeq = 1
	ua.applyApproval(approvalFixture("apr-mouse"))
	ua.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	ua.handleKey(keyEvent{kind: keyMouseDrag, col: 5, row: 1})
	ua.handleKey(keyEvent{kind: keyMouseUp, col: 5, row: 1})
	if ua.hasSel || ua.pendingQuote != "" || ua.visual {
		t.Fatalf("approval card allowed a selection: %q", ua.pendingQuote)
	}
}

func TestMouseSelectionSurvivesScrollAndDropsStaleHighlightOnResize(t *testing.T) {
	log := &logView{}
	var want string
	for i := 0; i < 30; i++ {
		text := fmt.Sprintf("transcript row %02d has plenty of words to wrap", i)
		log.append(text, logPlain)
		if i == 25 {
			want = text
		}
	}
	u := newVimUI(60, 12, log)
	u.setLanguage("en")
	dragTranscript(u, 25, 0, 25, displayWidth(want)-1)
	if u.pendingQuote != "> "+want {
		t.Fatalf("quote = %q", u.pendingQuote)
	}
	u.handleKey(keyEvent{kind: keyWheelUp})
	if u.scroll == 0 {
		t.Fatal("wheel did not scroll")
	}
	if !u.hasSel || u.pendingQuote != "> "+want {
		t.Fatalf("scrolling dropped a valid selection: hasSel=%v quote=%q", u.hasSel, u.pendingQuote)
	}
	raw := u.renderFrame()
	rawRows := strings.Split(raw, "\r\n")
	plainRows := framePlainRows(u)
	found := false
	lay := u.layout()
	for i, row := range plainRows {
		if i < lay.logRows && strings.TrimRight(row, " ") == want {
			found = true
			if !strings.Contains(rawRows[i], "\x1b[7m") {
				t.Fatalf("scrolled highlight is missing on the matching row %d: %q", i, rawRows[i])
			}
		}
	}
	if !found {
		t.Fatalf("selected line is not visible after scrolling: %q", plainRows)
	}

	// Resize reflows the transcript: the old highlight must not land on
	// unrelated cells, while the confirmed quote text stays stable.
	u.width = 30
	_ = u.renderFrame()
	if u.hasSel {
		t.Fatal("resize kept a stale highlight after reflow")
	}
	if u.pendingQuote != "> "+want {
		t.Fatalf("resize changed the quote text: %q", u.pendingQuote)
	}
	if strings.Contains(u.renderFrame(), "\x1b[7m") {
		t.Fatal("stale highlight still painted after resize")
	}

	// A resize in the middle of an unconfirmed drag cancels it instead of
	// committing text from the wrong cells.
	u.width = 60
	u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	u.width = 30
	u.handleKey(keyEvent{kind: keyMouseDrag, col: 3, row: 1})
	u.handleKey(keyEvent{kind: keyMouseUp, col: 3, row: 1})
	if u.hasSel || u.mouseDown {
		t.Fatalf("resize during drag left selection active: hasSel=%v mouseDown=%v", u.hasSel, u.mouseDown)
	}
}

func TestMouseSelectionDuringStreamingKeepsQuoteSnapshot(t *testing.T) {
	u := newVimUI(50, 16, &logView{})
	u.setLanguage("en")
	u.log.append("committed line", logPlain)
	u.busy = true
	u.activeSeq = 1
	u.live = liveState{active: true, seq: 1, content: "stream line one\nstream line two"}
	lines := u.transcriptLines()
	target := -1
	for i, l := range lines {
		if l.text == "stream line two" {
			target = i
		}
	}
	if target < 0 {
		t.Fatalf("live content missing from transcript: %+v", lines)
	}
	dragTranscript(u, target, 0, target, displayWidth("stream line two")-1)
	if u.pendingQuote != "> stream line two" {
		t.Fatalf("streaming selection quote = %q", u.pendingQuote)
	}
	saved := u.pendingQuote
	u.live.content = "completely replaced\nnew ending"
	_ = u.renderFrame()
	if u.hasSel {
		t.Fatal("stale highlight stayed on rewritten streaming lines")
	}
	if u.pendingQuote != saved {
		t.Fatalf("streaming redraw changed the confirmed quote: %q", u.pendingQuote)
	}
}

func TestQuoteFormattingMatchesDSH(t *testing.T) {
	if got, want := formatQuoteText("a\r\nb\rc\n\n d"), "> a\n> b\n> c\n> \n>  d"; got != want {
		t.Fatalf("formatQuoteText = %q, want %q", got, want)
	}
	if got := formatQuoteText("one"); got != "> one" {
		t.Fatalf("single line = %q", got)
	}
	if got := combineQuotedMessage("> a\n> b", "  hello \n"); got != "> a\n> b\n\nhello" {
		t.Fatalf("combined = %q", got)
	}
	if got := combineQuotedMessage("> a", "   "); got != "> a" {
		t.Fatalf("quote-only = %q", got)
	}
	if got := combineQuotedMessage("", "  hi "); got != "hi" {
		t.Fatalf("plain = %q", got)
	}
}

func TestVisualModeEntersAtRecentLineAndKeepsDraft(t *testing.T) {
	u := selUI(60, 20, "first\nsecond\nthird")
	feedText(u, "draft")
	pressKey(u, keyEsc)
	if u.mode != modeNormal {
		t.Fatalf("Esc did not enter NORMAL: %v", u.mode)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	if !u.visual || !u.hasSel {
		t.Fatalf("v did not enter visual selection: visual=%v hasSel=%v flash=%q", u.visual, u.hasSel, u.flash)
	}
	if u.mode != modeNormal || u.buf.String() != "draft" {
		t.Fatalf("v changed draft/mode: mode=%v buf=%q", u.mode, u.buf.String())
	}
	if u.sel.anchor != (selPoint{line: 2, col: 4}) || u.sel.focus != (selPoint{line: 2, col: 4}) {
		t.Fatalf("initial cursor = %+v / %+v, want last char of third", u.sel.anchor, u.sel.focus)
	}
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, messageFor("en", "badge.visual")) {
		t.Fatalf("status line does not show the visual badge:\n%s", plain)
	}
	if !strings.Contains(plain, "quote") || !strings.Contains(plain, "Esc cancel") || !strings.Contains(plain, "Enter") {
		t.Fatalf("status line does not explain confirm/cancel:\n%s", plain)
	}
	if !strings.Contains(u.renderFrame(), "\x1b[7m\x1b[1m\x1b[4m") {
		t.Fatal("keyboard selection cursor is not visibly marked")
	}

	// INSERT v still types a literal v.
	ins := selUI(40, 12, "abc")
	feedText(ins, "v")
	if ins.buf.String() != "v" || ins.visual {
		t.Fatalf("INSERT v = %q visual=%v", ins.buf.String(), ins.visual)
	}
}

func TestVisualModeMovementAndConfirm(t *testing.T) {
	u := selUI(60, 24, "alpha\nbeta gamma\ndelta")
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	check := func(step string, line, col int) {
		t.Helper()
		if u.sel.focus != (selPoint{line: line, col: col}) {
			t.Fatalf("%s: focus = %+v, want {%d %d}", step, u.sel.focus, line, col)
		}
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'k'})
	check("k", 1, 4)
	u.handleKey(keyEvent{kind: keyRune, r: 'h'})
	check("h", 1, 3)
	u.handleKey(keyEvent{kind: keyLeft})
	check("left", 1, 2)
	u.handleKey(keyEvent{kind: keyDown})
	check("down", 2, 2)
	u.handleKey(keyEvent{kind: keyEnd})
	check("End", 2, 4)
	u.handleKey(keyEvent{kind: keyHome})
	check("Home", 2, 0)
	u.handleKey(keyEvent{kind: keyRune, r: '$'})
	check("$", 2, 4)
	u.handleKey(keyEvent{kind: keyRune, r: '0'})
	check("0", 2, 0)
	u.handleKey(keyEvent{kind: keyRune, r: 'G'})
	check("G", 2, 0)
	u.handleKey(keyEvent{kind: keyRune, r: 'g'})
	check("g", 0, 0)
	u.handleKey(keyEvent{kind: keyRune, r: 'g'})
	check("gg", 0, 0)

	if eff := pressKey(u, keyEnter); eff.kind != effectNone {
		t.Fatalf("confirm produced an effect: %+v", eff)
	}
	if u.pendingQuote != "> alpha\n> beta gamma\n> delta" {
		t.Fatalf("confirmed quote = %q", u.pendingQuote)
	}
	if u.visual || !u.hasSel || u.mode != modeInsert {
		t.Fatalf("after Enter: visual=%v hasSel=%v mode=%v", u.visual, u.hasSel, u.mode)
	}
	raw := u.renderFrame()
	if !strings.Contains(raw, "\x1b[7m") {
		t.Fatal("confirmed keyboard selection lost its highlight")
	}
	if strings.Contains(raw, "\x1b[7m\x1b[1m\x1b[4m") {
		t.Fatal("keyboard cursor should disappear after confirmation")
	}

	// y confirms too, extends the selection and enters INSERT.
	u2 := selUI(60, 24, "one\ntwo")
	pressKey(u2, keyEsc)
	u2.handleKey(keyEvent{kind: keyRune, r: 'v'})
	u2.handleKey(keyEvent{kind: keyRune, r: 'k'})
	if u2.sel.focus != (selPoint{line: 0, col: 2}) {
		t.Fatalf("vertical goal column: %+v", u2.sel.focus)
	}
	u2.handleKey(keyEvent{kind: keyRune, r: 'y'})
	if u2.pendingQuote != "> e\n> two" || u2.mode != modeInsert || u2.visual {
		t.Fatalf("y confirm: quote=%q mode=%v visual=%v", u2.pendingQuote, u2.mode, u2.visual)
	}
}

func TestVisualModePageUpDownScrollAndMove(t *testing.T) {
	lines := make([]string, 0, 30)
	for i := 0; i < 30; i++ {
		lines = append(lines, fmt.Sprintf("row-%02d", i))
	}
	u := selUI(40, 10, lines...)
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	if u.sel.focus.line != 29 {
		t.Fatalf("initial line = %d, want 29", u.sel.focus.line)
	}
	rows := u.layout().logRows
	step := rows - 1
	u.handleKey(keyEvent{kind: keyPageUp})
	if u.sel.focus.line != 29-step || u.scroll != step {
		t.Fatalf("PageUp: line=%d scroll=%d, want %d/%d", u.sel.focus.line, u.scroll, 29-step, step)
	}
	u.handleKey(keyEvent{kind: keyPageDown})
	if u.sel.focus.line != 29 || u.scroll != 0 {
		t.Fatalf("PageDown: line=%d scroll=%d, want 29/0", u.sel.focus.line, u.scroll)
	}
	u.handleKey(keyEvent{kind: keyPageUp})
	u.handleKey(keyEvent{kind: keyPageUp})
	if u.sel.focus.line != 29-2*step || u.scroll != 2*step {
		t.Fatalf("double PageUp: line=%d scroll=%d, want %d/%d", u.sel.focus.line, u.scroll, 29-2*step, 2*step)
	}
	// The cursor must still be inside the visible transcript window.
	start, end := transcriptWindow(30, u.layout().logRows, u.scroll)
	if u.sel.focus.line < start || u.sel.focus.line >= end {
		t.Fatalf("cursor line %d outside visible [%d,%d)", u.sel.focus.line, start, end)
	}
	// Wheel in visual mode scrolls and moves the cursor by the wheel step.
	before := u.sel.focus.line
	u.handleKey(keyEvent{kind: keyWheelDown})
	if u.sel.focus.line != before+wheelScrollStep {
		t.Fatalf("visual wheel down: line=%d, want %d", u.sel.focus.line, before+wheelScrollStep)
	}
}

func TestVisualModeCancelAndUnsupportedKeysKeepDraft(t *testing.T) {
	u := selUI(60, 16, "alpha beta")
	feedText(u, "keep me")
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	u.handleKey(keyEvent{kind: keyRune, r: 'k'})
	if !u.visual {
		t.Fatal("visual mode not active")
	}
	u.handleKey(keyEvent{kind: keyEsc})
	if u.visual || u.hasSel || u.pendingQuote != "" {
		t.Fatalf("Esc did not cancel selection: visual=%v hasSel=%v quote=%q", u.visual, u.hasSel, u.pendingQuote)
	}
	if u.mode != modeNormal || u.buf.String() != "keep me" {
		t.Fatalf("Esc cancel changed draft/mode: mode=%v buf=%q", u.mode, u.buf.String())
	}

	// Ctrl+C inside visual selection cancels it without clearing the draft.
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	if !u.visual {
		t.Fatal("v did not re-enter visual mode")
	}
	u.handleKey(keyEvent{kind: keyCtrl, r: 'c'})
	if u.visual || u.hasSel || u.buf.String() != "keep me" || u.mode != modeNormal {
		t.Fatalf("Ctrl+C in visual mode: visual=%v buf=%q mode=%v", u.visual, u.buf.String(), u.mode)
	}

	// Unsupported keys are ignored: no draft edits and no submission.
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	pos := u.buf.pos
	for _, ev := range []keyEvent{
		{kind: keyRune, r: 'x'}, {kind: keyRune, r: 'i'}, {kind: keyRune, r: 'd'},
		{kind: keyRune, r: 'c'}, {kind: keyRune, r: 'w'}, {kind: keyRune, r: ' '},
		{kind: keyTab}, {kind: keyBackspace}, {kind: keyDelete}, {kind: keyNewline},
		{kind: keyPaste, text: "zzz"}, {kind: keyCtrl, r: 'a'}, {kind: keyCtrl, r: 'k'},
	} {
		eff := u.handleKey(ev)
		if eff.kind != effectNone {
			t.Fatalf("unsupported visual key %+v produced effect %+v", ev, eff)
		}
		if !u.visual || u.buf.String() != "keep me" || u.buf.pos != pos || u.mode != modeNormal {
			t.Fatalf("unsupported visual key %+v changed state: visual=%v buf=%q pos=%d mode=%v", ev, u.visual, u.buf.String(), u.buf.pos, u.mode)
		}
		if u.pendingQuote != "" {
			t.Fatalf("unsupported visual key %+v set a quote", ev)
		}
	}
	if eff := pressKey(u, keyEnter); eff.kind != effectNone || u.mode != modeInsert {
		t.Fatalf("Enter confirm after ignored keys: eff=%+v mode=%v", eff, u.mode)
	}
	if u.buf.String() != "keep me" {
		t.Fatalf("draft after confirm = %q", u.buf.String())
	}
}

func TestVisualModeCursorOnEmptyLineIsVisible(t *testing.T) {
	u := selUI(40, 12, "alpha\n\nbeta")
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	if u.sel.focus.line != 2 {
		t.Fatalf("initial focus line = %d, want 2", u.sel.focus.line)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'k'})
	if u.sel.focus.line != 1 || u.sel.focus.col != 0 {
		t.Fatalf("focus on blank line = %+v", u.sel.focus)
	}
	raw := u.renderFrame()
	if !strings.Contains(raw, "\x1b[7m\x1b[1m\x1b[4m \x1b[27m\x1b[22m\x1b[24m") {
		t.Fatalf("empty-line cursor block is not painted: %q", raw)
	}
	assertFit(t, u)
}

func TestVisualModeEmptyTranscript(t *testing.T) {
	u := newVimUI(40, 12, &logView{})
	u.setLanguage("en")
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: 'v'})
	if u.visual || u.hasSel {
		t.Fatalf("empty transcript entered visual mode: visual=%v hasSel=%v", u.visual, u.hasSel)
	}
	if u.flash != messageFor("en", "flash.quoteEmpty") || u.mode != modeNormal {
		t.Fatalf("empty transcript flash=%q mode=%v", u.flash, u.mode)
	}
}

func TestPendingQuotePreviewFitsAndModalsHideIt(t *testing.T) {
	u := selUI(60, 20, "hello preview")
	dragTranscript(u, 0, 0, 0, 4)
	if u.pendingQuote != "> hello" {
		t.Fatalf("quote = %q", u.pendingQuote)
	}
	lay := u.layout()
	if len(lay.quoteLines) == 0 || len(lay.quoteLines) > 4 {
		t.Fatalf("quote preview rows = %d", len(lay.quoteLines))
	}
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, messageFor("en", "quote.previewLabel")) {
		t.Fatalf("preview label missing:\n%s", plain)
	}
	if !strings.Contains(plain, "> hello") {
		t.Fatalf("actual quote preview missing:\n%s", plain)
	}
	assertFit(t, u)

	// A 6-row terminal keeps at least one transcript row and the prompt while
	// showing a truncated preview title instead of breaking the layout.
	small := selUI(30, 6, "hello preview")
	dragTranscript(small, 0, 0, 0, 4)
	slay := small.layout()
	if slay.logRows < 1 || slay.inputVisible < 2 || len(slay.quoteLines) != 1 {
		t.Fatalf("small terminal layout: logRows=%d inputVisible=%d quoteLines=%d", slay.logRows, slay.inputVisible, len(slay.quoteLines))
	}
	rows := assertFit(t, small)
	if !strings.Contains(strings.Join(rows, "\n"), "Quote pending") {
		t.Fatalf("small preview title missing:\n%s", strings.Join(rows, "\n"))
	}

	// Help, chooser and approval layouts do not reserve preview rows but the
	// quote itself stays pending for the next message.
	u.showHelp = true
	if len(u.layout().quoteLines) != 0 || u.pendingQuote != "> hello" {
		t.Fatal("help layout should hide, not clear, the quote preview")
	}
	u.showHelp = false
	u.sessionChooser = &chosPicker{}
	if len(u.layout().quoteLines) != 0 || u.pendingQuote != "> hello" {
		t.Fatal("chooser layout should hide, not clear, the quote preview")
	}
	u.sessionChooser = nil
	u.busy = true
	u.activeSeq = 1
	u.applyApproval(approvalFixture("apr-preview"))
	if len(u.layout().quoteLines) != 0 || u.pendingQuote != "> hello" {
		t.Fatal("approval layout should hide, not clear, the quote preview")
	}
	if strings.Contains(stripANSI(u.renderFrame()), messageFor("en", "quote.previewLabel")) {
		t.Fatal("approval card rendered the quote preview")
	}
}

func TestPendingQuoteEscAndBackspaceClearWithoutDraftLoss(t *testing.T) {
	u := selUI(60, 16, "hello world")
	dragTranscript(u, 0, 0, 0, 4)
	feedText(u, "draft")
	if u.pendingQuote != "> hello" {
		t.Fatalf("quote = %q", u.pendingQuote)
	}
	pressKey(u, keyEsc)
	if u.pendingQuote != "" || u.hasSel || u.mode != modeInsert || u.buf.String() != "draft" {
		t.Fatalf("first Esc should only clear the quote: quote=%q hasSel=%v mode=%v buf=%q", u.pendingQuote, u.hasSel, u.mode, u.buf.String())
	}
	pressKey(u, keyEsc)
	if u.mode != modeNormal || u.buf.String() != "draft" {
		t.Fatalf("second Esc should enter NORMAL with draft: mode=%v buf=%q", u.mode, u.buf.String())
	}
	// A pending quote in NORMAL is cleared by Esc without leaving NORMAL.
	dragTranscript(u, 0, 0, 0, 4)
	if u.pendingQuote == "" || u.mode != modeNormal {
		t.Fatalf("mouse confirm in NORMAL: quote=%q mode=%v", u.pendingQuote, u.mode)
	}
	pressKey(u, keyEsc)
	if u.pendingQuote != "" || u.hasSel || u.mode != modeNormal || u.buf.String() != "draft" {
		t.Fatalf("Esc in NORMAL with quote: quote=%q hasSel=%v mode=%v buf=%q", u.pendingQuote, u.hasSel, u.mode, u.buf.String())
	}

	// Backspace on an empty prompt clears the quote; with text it edits text.
	ub := selUI(40, 12, "hello world")
	dragTranscript(ub, 0, 0, 0, 4)
	pressKey(ub, keyBackspace)
	if ub.pendingQuote != "" || ub.hasSel || ub.buf.String() != "" || ub.mode != modeInsert {
		t.Fatalf("Backspace on empty prompt: quote=%q hasSel=%v buf=%q mode=%v", ub.pendingQuote, ub.hasSel, ub.buf.String(), ub.mode)
	}
	uc := selUI(40, 12, "hello world")
	dragTranscript(uc, 0, 0, 0, 4)
	feedText(uc, "ab")
	pressKey(uc, keyBackspace)
	if uc.buf.String() != "a" || uc.pendingQuote != "> hello" || !uc.hasSel {
		t.Fatalf("Backspace with draft: buf=%q quote=%q hasSel=%v", uc.buf.String(), uc.pendingQuote, uc.hasSel)
	}
}

func TestSubmitCombinesQuoteTypedAndClearsState(t *testing.T) {
	u := selUI(60, 16, "alpha beta")
	dragTranscript(u, 0, 0, 0, 4)
	feedText(u, "  hello there  ")
	eff := pressKey(u, keyEnter)
	want := "> alpha\n\nhello there"
	if eff.kind != effectChat || eff.text != want {
		t.Fatalf("chat effect = %+v, want text %q", eff, want)
	}
	if u.pendingQuote != "" || u.hasSel || len(u.buf.text) != 0 || u.visual || u.sel.lines != nil {
		t.Fatalf("state not cleared after send: quote=%q hasSel=%v buf=%q sel=%+v", u.pendingQuote, u.hasSel, u.buf.String(), u.sel)
	}
	if u.mode != modeInsert || u.pendingText != want {
		t.Fatalf("mode=%v pendingText=%q", u.mode, u.pendingText)
	}
	if len(u.hist) == 0 || u.hist[len(u.hist)-1] != want {
		t.Fatalf("history = %q, want combined text %q", u.hist, want)
	}
	if !logContains(u, "❯ > alpha") || !logContains(u, "  hello there") {
		t.Fatalf("transcript user echo missing combined text:\n%+v", u.log.blocks)
	}
	// The next message is plain again.
	feedText(u, "next")
	if eff := pressKey(u, keyEnter); eff.kind != effectChat || eff.text != "next" {
		t.Fatalf("second chat effect = %+v", eff)
	}
}

func TestSubmitQuoteOnlyAndEmptySubmit(t *testing.T) {
	u := selUI(40, 12, "hello world")
	dragTranscript(u, 0, 0, 0, displayWidth("hello world")-1)
	if u.pendingQuote != "> hello world" {
		t.Fatalf("quote = %q", u.pendingQuote)
	}
	eff := pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "> hello world" {
		t.Fatalf("quote-only submit = %+v", eff)
	}
	if u.pendingQuote != "" || u.hasSel || u.buf.String() != "" {
		t.Fatalf("quote-only send did not clear state: quote=%q hasSel=%v buf=%q", u.pendingQuote, u.hasSel, u.buf.String())
	}
	if !logContains(u, "❯ > hello world") {
		t.Fatalf("quote-only echo missing:\n%+v", u.log.blocks)
	}
	if len(u.hist) == 0 || u.hist[len(u.hist)-1] != "> hello world" {
		t.Fatalf("history = %q", u.hist)
	}
	eff = pressKey(u, keyEnter)
	if eff.kind != effectNone || u.flash != messageFor("en", "flash.emptySubmit") {
		t.Fatalf("empty submit without quote: eff=%+v flash=%q", eff, u.flash)
	}
}

func TestSlashCommandsNeverTakeQuote(t *testing.T) {
	u := selUI(60, 16, "alpha beta")
	dragTranscript(u, 0, 0, 0, 4)
	if u.pendingQuote != "> alpha" {
		t.Fatalf("quote = %q", u.pendingQuote)
	}
	feedText(u, "/status")
	eff := pressKey(u, keyEnter)
	if eff.kind != effectCommand || eff.text != "/status" {
		t.Fatalf("slash command effect = %+v, want plain /status", eff)
	}
	if u.pendingQuote != "> alpha" {
		t.Fatalf("slash command consumed/changed the pending quote: %q", u.pendingQuote)
	}
	if len(u.hist) == 0 || u.hist[len(u.hist)-1] != "/status" {
		t.Fatalf("slash history = %q", u.hist)
	}
	feedText(u, "hello")
	eff = pressKey(u, keyEnter)
	if eff.kind != effectChat || eff.text != "> alpha\n\nhello" {
		t.Fatalf("chat after slash = %+v, want quote + typed", eff)
	}
	if u.pendingQuote != "" || u.hasSel {
		t.Fatal("chat send did not clear the quote")
	}

	// NORMAL ":" commands take submitColon and are never quoted either.
	uc := selUI(60, 16, "alpha beta")
	pressKey(uc, keyEsc)
	if uc.mode != modeNormal {
		t.Fatal("Esc did not enter NORMAL")
	}
	dragTranscript(uc, 0, 0, 0, 4)
	if uc.pendingQuote != "> alpha" || uc.mode != modeNormal {
		t.Fatalf("mouse quote in NORMAL: quote=%q mode=%v", uc.pendingQuote, uc.mode)
	}
	uc.handleKey(keyEvent{kind: keyRune, r: ':'})
	if !uc.colon {
		t.Fatal(": did not open the colon command line")
	}
	feedText(uc, "status")
	eff = pressKey(uc, keyEnter)
	if eff.kind != effectCommand || eff.text != "/status" {
		t.Fatalf("colon command effect = %+v, want plain /status", eff)
	}
	if uc.pendingQuote != "> alpha" {
		t.Fatalf("colon command consumed/changed the pending quote: %q", uc.pendingQuote)
	}
}

func TestApprovalAndInterruptNeverSendQuote(t *testing.T) {
	u := selUI(80, 24, "alpha beta")
	u.pendingQuote = "> alpha"
	u.busy = true
	u.activeSeq = 1
	u.applyApproval(approvalFixture("apr-quote"))
	u.approvalBuf = editBufferFromString("y")
	eff := pressKey(u, keyEnter)
	if eff.kind != effectApproval || !eff.approve || eff.text != "apr-quote" {
		t.Fatalf("approval effect = %+v", eff)
	}
	if u.pendingQuote != "> alpha" {
		t.Fatalf("approval decision touched the pending quote: %q", u.pendingQuote)
	}

	ui := selUI(80, 24, "alpha beta")
	ui.pendingQuote = "> alpha"
	ui.busy = true
	ui.activeSeq = 1
	eff = pressKey(ui, keyEsc)
	if eff.kind != effectNone {
		t.Fatalf("Esc interrupt produced %+v", eff)
	}
	if ui.pendingQuote != "> alpha" {
		t.Fatalf("interrupt changed or sent the pending quote: %q", ui.pendingQuote)
	}
}

func TestVisualModeStatusAllLocales(t *testing.T) {
	for _, code := range LanguageCodes() {
		u := selUI(160, 24, "hello world")
		u.setLanguage(code)
		pressKey(u, keyEsc)
		u.handleKey(keyEvent{kind: keyRune, r: 'v'})
		if !u.visual {
			t.Fatalf("%s: v did not enter visual mode", code)
		}
		plain := stripANSI(u.renderFrame())
		if !strings.Contains(plain, messageFor(code, "badge.visual")) {
			t.Errorf("%s: visual badge missing:\n%s", code, plain)
		}
		if !strings.Contains(plain, messageFor(code, "hint.select1")) {
			t.Errorf("%s: full selection hint missing on a wide terminal:\n%s", code, plain)
		}
		if messageFor(code, "quote.previewLabel") == "" || messageFor(code, "flash.quoteEmpty") == "" {
			t.Errorf("%s: empty quote copy", code)
		}
	}
}
