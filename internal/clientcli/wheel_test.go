package clientcli

import (
	"fmt"
	"strings"
	"testing"
)

func seedScrollableLog(u *vimUI, lines int) {
	for i := 0; i < lines; i++ {
		u.log.append(fmt.Sprintf("logline-%02d", i), logPlain)
	}
}

func TestDecodeSGRMouseWheelAndModifiers(t *testing.T) {
	cases := []struct {
		name   string
		params string
		final  byte
		want   keyEvent
	}{
		{"wheel up", "<64;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"wheel down", "<65;12;8", 'M', keyEvent{kind: keyWheelDown}},
		{"shift wheel up", "<68;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"alt wheel up", "<72;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"ctrl wheel up", "<80;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"shift alt ctrl wheel up", "<92;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"shift wheel down", "<69;12;8", 'M', keyEvent{kind: keyWheelDown}},
		{"alt wheel down", "<73;12;8", 'M', keyEvent{kind: keyWheelDown}},
		{"ctrl wheel down", "<81;12;8", 'M', keyEvent{kind: keyWheelDown}},
		{"shift alt ctrl wheel down", "<93;12;8", 'M', keyEvent{kind: keyWheelDown}},
		{"motion bit wheel up", "<96;12;8", 'M', keyEvent{kind: keyWheelUp}},
		{"motion bit wheel down", "<97;12;8", 'M', keyEvent{kind: keyWheelDown}},
		// Left-button press/drag/release are decoded for transcript selection (they
		// still must not scroll); middle/right buttons, no-button motion, legacy
		// release code 3 and horizontal wheel remain ignored.
		{"left press", "<0;12;8", 'M', keyEvent{kind: keyMouseDown, col: 12, row: 8}},
		{"left drag", "<32;12;8", 'M', keyEvent{kind: keyMouseDrag, col: 12, row: 8}},
		{"left release", "<0;12;8", 'm', keyEvent{kind: keyMouseUp, col: 12, row: 8}},
		{"shift left press", "<4;12;8", 'M', keyEvent{kind: keyMouseDown, col: 12, row: 8}},
		{"alt left press", "<8;12;8", 'M', keyEvent{kind: keyMouseDown, col: 12, row: 8}},
		{"ctrl left press", "<16;12;8", 'M', keyEvent{kind: keyMouseDown, col: 12, row: 8, ctrl: true}},
		{"ctrl shift drag", "<52;12;8", 'M', keyEvent{kind: keyMouseDrag, col: 12, row: 8, ctrl: true}},
		{"modified release", "<20;12;8", 'm', keyEvent{kind: keyMouseUp, col: 12, row: 8, ctrl: true}},
		{"left drag row 1 col 1", "<32;1;1", 'M', keyEvent{kind: keyMouseDrag, col: 1, row: 1}},
		{"middle click", "<1;12;8", 'M', keyEvent{}},
		{"right click", "<2;12;8", 'M', keyEvent{}},
		{"legacy button 3 press", "<3;12;8", 'M', keyEvent{}},
		{"right drag", "<34;12;8", 'M', keyEvent{}},
		{"middle drag", "<33;12;8", 'M', keyEvent{}},
		{"no-button motion", "<35;12;8", 'M', keyEvent{}},
		{"wheel release", "<64;12;8", 'm', keyEvent{}},
		{"wheel down release", "<65;12;8", 'm', keyEvent{}},
		{"wheel left", "<66;12;8", 'M', keyEvent{}},
		{"wheel right", "<67;12;8", 'M', keyEvent{}},
		{"horizontal wheel motion", "<99;12;8", 'M', keyEvent{}},
		{"extended button", "<128;12;8", 'M', keyEvent{}},
		{"extended left press", "<129;12;8", 'M', keyEvent{}},
		{"right release", "<2;12;8", 'm', keyEvent{}},
		{"middle release", "<1;12;8", 'm', keyEvent{}},
		{"no-button motion release", "<35;12;8", 'm', keyEvent{}},
		{"left release missing coords", "<0;12", 'm', keyEvent{}},
		{"left press zero col", "<0;0;8", 'M', keyEvent{}},
		{"left press negative row", "<0;12;-1", 'M', keyEvent{}},
		{"left press extra field", "<0;12;8;1", 'M', keyEvent{}},
		{"left press nonnumeric", "<zero;12;8", 'M', keyEvent{}},
		{"left press no sgr marker", "0;12;8", 'M', keyEvent{}},
		{"missing column", "<64;12", 'M', keyEvent{}},
		{"column zero", "<64;0;8", 'M', keyEvent{}},
		{"row zero", "<64;12;0", 'M', keyEvent{}},
		{"non numeric", "<abc;12;8", 'M', keyEvent{}},
		{"extra field", "<64;12;8;1", 'M', keyEvent{}},
		{"no sgr marker", "64;12;8", 'M', keyEvent{}},
		{"rxvt style click", "0;12;8", 'M', keyEvent{}},
		{"plain CSI M", "", 'M', keyEvent{}},
		{"ordinary page up", "5", '~', keyEvent{kind: keyPageUp}},
		{"ordinary page down", "6", '~', keyEvent{kind: keyPageDown}},
		{"ordinary arrow up", "", 'A', keyEvent{kind: keyUp}},
		{"ordinary ctrl right", "1;5", 'C', keyEvent{kind: keyCtrlRight}},
		{"ordinary modified enter", "13;2", 'u', keyEvent{kind: keyNewline}},
	}
	for _, tc := range cases {
		if got := decodeCSI(tc.params, tc.final); got != tc.want {
			t.Errorf("%s: decodeCSI(%q, %q) = %+v, want %+v", tc.name, tc.params, tc.final, got, tc.want)
		}
	}
}

func TestKeySourceSGRMouseInterleavedWithKeyboardAndPaste(t *testing.T) {
	in := "\x1b[<64;12;8M" + // wheel up
		"\x1b[A" + // Up still decodes
		"\x1b[<65;12;8M" + // wheel down
		"\x1b[5~\x1b[6~" + // PageUp/PageDown unchanged
		"\x1b[13;2u" + // Shift+Enter unchanged
		"\x1b[<0;12;8M\x1b[<0;12;8m" + // left press + release (selection events)
		"\x1b[<2;12;8M\x1b[<34;12;8M" + // right click and right drag stay ignored
		"\x1b[200~hi\x1b[201~" + // bracketed paste unaffected
		"x" +
		"\x1b[<68;1;1M\x1b[<69;1;1M" // shift-modified wheel
	got := collectKeys(t, in)
	wantKinds := []keyKind{keyWheelUp, keyUp, keyWheelDown, keyPageUp, keyPageDown, keyNewline,
		keyMouseDown, keyMouseUp, keyPaste, keyRune, keyWheelUp, keyWheelDown}
	if len(got) != len(wantKinds) {
		t.Fatalf("decoded %d events %+v, want %d", len(got), got, len(wantKinds))
	}
	for i, kind := range wantKinds {
		if got[i].kind != kind {
			t.Errorf("event %d = %+v, want kind %v", i, got[i], kind)
		}
	}
	if got[6].col != 12 || got[6].row != 8 || got[7].col != 12 || got[7].row != 8 {
		t.Errorf("mouse coordinates = %+v", got[6:8])
	}
	if got[8].text != "hi" || got[9].r != 'x' {
		t.Errorf("paste/runes disturbed: %+v", got[8:10])
	}
}

func TestKeySourceX10MouseWheelFallback(t *testing.T) {
	x10 := func(button byte) string {
		return "\x1b[M" + string([]byte{button + 32, 32 + 10, 32 + 5})
	}
	in := x10(64) + x10(65) + x10(64+4) + x10(64+8) + x10(64+16) + x10(0) + "x"
	got := collectKeys(t, in)
	want := []keyKind{keyWheelUp, keyWheelDown, keyWheelUp, keyWheelUp, keyWheelUp, keyRune}
	if len(got) != len(want) {
		t.Fatalf("X10 decoded %d events %+v, want %d", len(got), got, len(want))
	}
	for i, kind := range want {
		if got[i].kind != kind {
			t.Errorf("X10 event %d = %+v, want %v", i, got[i], kind)
		}
	}
	if got[5].r != 'x' {
		t.Errorf("X10 click disturbed following rune: %+v", got[5])
	}
}

func TestWheelScrollsTranscriptInInsertAndNormal(t *testing.T) {
	u := testUI(80, 12)
	seedScrollableLog(u, 40)
	feedText(u, "draft")
	bufBefore, posBefore := u.buf.String(), u.buf.pos
	if u.scroll != 0 {
		t.Fatalf("initial scroll = %d", u.scroll)
	}
	pressKey(u, keyWheelUp)
	if u.scroll != wheelScrollStep {
		t.Fatalf("wheel up scroll = %d, want %d", u.scroll, wheelScrollStep)
	}
	pressKey(u, keyWheelDown)
	if u.scroll != 0 {
		t.Fatalf("wheel down did not return to tail: %d", u.scroll)
	}
	pressKey(u, keyWheelDown)
	if u.scroll != 0 {
		t.Fatalf("wheel down past tail = %d, want 0", u.scroll)
	}
	for i := 0; i < 100; i++ {
		pressKey(u, keyWheelUp)
	}
	if u.scroll != u.maxScroll() {
		t.Fatalf("wheel up not clamped: %d max=%d", u.scroll, u.maxScroll())
	}
	for i := 0; i < 100; i++ {
		pressKey(u, keyWheelDown)
	}
	if u.scroll != 0 {
		t.Fatalf("wheel down not clamped to tail: %d", u.scroll)
	}
	if u.buf.String() != bufBefore || u.buf.pos != posBefore || u.mode != modeInsert {
		t.Fatalf("wheel changed insert draft: buf=%q pos=%d mode=%v", u.buf.String(), u.buf.pos, u.mode)
	}
	// Up/Down keep their editing/history meaning and never scroll the log.
	pressKey(u, keyUp)
	if u.scroll != 0 {
		t.Fatalf("Up arrow scrolled transcript: %d", u.scroll)
	}
	pressKey(u, keyDown)
	if u.scroll != 0 {
		t.Fatalf("Down arrow scrolled transcript: %d", u.scroll)
	}
	// PageUp/PageDown still use the existing full-page step.
	pressKey(u, keyPageUp)
	if u.scroll != u.pageStep() || u.pageStep() <= wheelScrollStep {
		t.Fatalf("PageUp scroll = %d, want pageStep %d (> wheel %d)", u.scroll, u.pageStep(), wheelScrollStep)
	}
	pressKey(u, keyPageDown)
	if u.scroll != 0 {
		t.Fatalf("PageDown did not return to tail: %d", u.scroll)
	}

	un := testUI(80, 12)
	seedScrollableLog(un, 40)
	feedText(un, "hello")
	pressKey(un, keyEsc)
	if un.mode != modeNormal {
		t.Fatal("Esc did not enter NORMAL")
	}
	nbuf, npos, npending := un.buf.String(), un.buf.pos, un.pending
	pressKey(un, keyWheelUp)
	if un.scroll != wheelScrollStep {
		t.Fatalf("NORMAL wheel up scroll = %d, want %d", un.scroll, wheelScrollStep)
	}
	if un.buf.String() != nbuf || un.buf.pos != npos || un.pending != npending || un.mode != modeNormal {
		t.Fatalf("wheel changed NORMAL state: buf=%q pos=%d pending=%q mode=%v", un.buf.String(), un.buf.pos, un.pending, un.mode)
	}
	pressKey(un, keyWheelDown)
	if un.scroll != 0 {
		t.Fatalf("NORMAL wheel down = %d, want 0", un.scroll)
	}
	scrollBefore := un.scroll
	pressKey(un, keyDown)
	if un.scroll != scrollBefore {
		t.Fatalf("NORMAL Down arrow changed transcript scroll: %d -> %d", scrollBefore, un.scroll)
	}
	pressKey(un, keyPageUp)
	if un.scroll != un.pageStep() {
		t.Fatalf("NORMAL PageUp = %d, want %d", un.scroll, un.pageStep())
	}
}

func TestWheelScrollsHelpPanelWithoutClosingIt(t *testing.T) {
	u := testUI(80, 24)
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	if !u.showHelp || u.helpScroll != 0 {
		t.Fatalf("open help: show=%v scroll=%d", u.showHelp, u.helpScroll)
	}
	total := len(buildHelpLinesLang(u.lang, innerWidth(u.width)))
	maxScroll := total - u.layout().logRows
	if maxScroll <= wheelScrollStep {
		t.Fatalf("help does not overflow enough for wheel test: total=%d rows=%d", total, u.layout().logRows)
	}
	u.handleKey(keyEvent{kind: keyWheelDown})
	if !u.showHelp || u.helpScroll != wheelScrollStep {
		t.Fatalf("wheel down help: show=%v scroll=%d", u.showHelp, u.helpScroll)
	}
	u.handleKey(keyEvent{kind: keyWheelUp})
	if u.helpScroll != 0 || !u.showHelp {
		t.Fatalf("wheel up help: show=%v scroll=%d", u.showHelp, u.helpScroll)
	}
	// Wheel up at the top is consumed and must not close the panel.
	u.handleKey(keyEvent{kind: keyWheelUp})
	if !u.showHelp || u.helpScroll != 0 {
		t.Fatalf("wheel up at top closed help: show=%v scroll=%d", u.showHelp, u.helpScroll)
	}
	for i := 0; i < 100; i++ {
		u.handleKey(keyEvent{kind: keyWheelDown})
	}
	if !u.showHelp || u.helpScroll != maxScroll {
		t.Fatalf("wheel down help not clamped: show=%v scroll=%d max=%d", u.showHelp, u.helpScroll, maxScroll)
	}
	// PageUp/PageDown still scroll a full page.
	u.handleKey(keyEvent{kind: keyRune, r: 'g'})
	u.handleKey(keyEvent{kind: keyPageDown})
	page := u.layout().logRows - 1
	if page < 1 {
		page = 1
	}
	if page > maxScroll {
		page = maxScroll
	}
	if u.helpScroll != page {
		t.Fatalf("PageDown help = %d, want %d (clamped to maxScroll %d)", u.helpScroll, page, maxScroll)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'x'})
	if u.showHelp {
		t.Fatal("non-scroll key should still close help")
	}
}

func TestWheelInColonAndBusyStates(t *testing.T) {
	u := testUI(80, 12)
	seedScrollableLog(u, 40)
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	if !u.colon {
		t.Fatal(": did not open the colon command line")
	}
	feedText(u, "status")
	cmdBefore, posBefore := u.cmd.String(), u.cmd.pos
	pressKey(u, keyWheelUp)
	if u.scroll != wheelScrollStep || u.cmd.String() != cmdBefore || u.cmd.pos != posBefore || !u.colon {
		t.Fatalf("colon wheel up: scroll=%d cmd=%q pos=%d colon=%v", u.scroll, u.cmd.String(), u.cmd.pos, u.colon)
	}
	pressKey(u, keyWheelDown)
	if u.scroll != 0 || u.cmd.String() != cmdBefore {
		t.Fatalf("colon wheel down: scroll=%d cmd=%q", u.scroll, u.cmd.String())
	}
	pressKey(u, keyPageUp)
	if u.scroll != u.pageStep() {
		t.Fatalf("colon PageUp = %d, want %d", u.scroll, u.pageStep())
	}

	b := testUI(80, 12)
	seedScrollableLog(b, 40)
	b.busy = true
	b.activeSeq = 1
	b.started = b.now()
	pressKey(b, keyWheelUp)
	if b.scroll != wheelScrollStep || !b.busy {
		t.Fatalf("busy wheel up: scroll=%d busy=%v", b.scroll, b.busy)
	}
	pressKey(b, keyWheelDown)
	if b.scroll != 0 || !b.busy {
		t.Fatalf("busy wheel down: scroll=%d busy=%v", b.scroll, b.busy)
	}
	pressKey(b, keyPageUp)
	if b.scroll != b.pageStep() {
		t.Fatalf("busy PageUp = %d, want %d", b.scroll, b.pageStep())
	}

	// While an approval card is shown the wheel (like PageUp/PageDown) is a
	// safe no-op and must not dismiss or decide the request.
	a := approvalBusyUI(80, 12, "apr-wheel")
	seedScrollableLog(a, 40)
	pressKey(a, keyWheelUp)
	pressKey(a, keyWheelDown)
	if a.scroll != 0 {
		t.Fatalf("approval wheel changed transcript scroll: %d", a.scroll)
	}
	if a.approval == nil || a.approval.ID != "apr-wheel" || !a.busy {
		t.Fatalf("approval wheel disturbed approval state: %+v busy=%v", a.approval, a.busy)
	}
}

func TestWheelScrollsSlashSuggestionMenu(t *testing.T) {
	u := testUI(80, 24)
	seedScrollableLog(u, 40)
	feedText(u, "/")
	lay := u.layout()
	matches := slashMatches("/")
	if len(matches) <= lay.sugVisible {
		t.Fatalf("precondition: need more matches (%d) than visible rows (%d)", len(matches), lay.sugVisible)
	}
	maxOffset := len(matches) - lay.sugVisible
	plain := stripANSI(u.renderFrame())
	if !strings.Contains(plain, "/status") {
		t.Fatalf("initial suggestion window missing /status:\n%s", plain)
	}
	if strings.Contains(plain, "/exit") {
		t.Fatalf("precondition: /exit unexpectedly visible before scrolling:\n%s", plain)
	}
	// Wheel up at the top is consumed by the menu and does not scroll the log.
	pressKey(u, keyWheelUp)
	if u.sugScroll != 0 || u.scroll != 0 {
		t.Fatalf("wheel up in menu: sugScroll=%d scroll=%d", u.sugScroll, u.scroll)
	}
	pressKey(u, keyWheelDown)
	if u.scroll != 0 {
		t.Fatalf("wheel down in menu leaked to transcript scroll: %d", u.scroll)
	}
	if u.sugScroll != maxOffset {
		t.Fatalf("wheel down sugScroll = %d, want %d", u.sugScroll, maxOffset)
	}
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "/exit") || !strings.Contains(plain, "/quit") {
		t.Fatalf("wheel down did not reveal the tail commands:\n%s", plain)
	}
	pressKey(u, keyWheelDown)
	if u.sugScroll != maxOffset {
		t.Fatalf("sugScroll not clamped: %d max=%d", u.sugScroll, maxOffset)
	}
	pressKey(u, keyWheelUp)
	if u.sugScroll != 0 {
		t.Fatalf("wheel up did not return to first suggestion: %d", u.sugScroll)
	}
	// Changing the input resets the offset and filters the list.
	pressKey(u, keyWheelDown)
	if u.sugScroll == 0 {
		t.Fatal("precondition: expected a non-zero suggestion offset")
	}
	feedText(u, "c")
	_ = u.renderFrame()
	if u.sugScroll != 0 {
		t.Fatalf("input change did not reset suggestion offset: %d", u.sugScroll)
	}
	got := slashMatches("/c")
	if len(got) != 2 || got[0].name != "/config" || got[1].name != "/chos" {
		t.Fatalf("slashMatches(/c) = %+v, want /config and /chos", got)
	}
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "/chos") || !strings.Contains(plain, "/config") {
		t.Fatalf("filtered suggestion list missing /config or /chos:\n%s", plain)
	}

	// A short terminal needs several wheel notches; the last page is full and
	// reaches the final command.
	small := testUI(80, 14)
	feedText(small, "/")
	smallLay := small.layout()
	smallMatches := slashMatches("/")
	smallMax := len(smallMatches) - smallLay.sugVisible
	if smallMax < 2*wheelScrollStep {
		t.Fatalf("precondition: small terminal max offset %d too small", smallMax)
	}
	pressKey(small, keyWheelDown)
	if small.sugScroll != wheelScrollStep {
		t.Fatalf("small terminal first wheel = %d, want %d", small.sugScroll, wheelScrollStep)
	}
	pressKey(small, keyWheelDown)
	wantSecond := 2 * wheelScrollStep
	if wantSecond > smallMax {
		wantSecond = smallMax
	}
	if small.sugScroll != wantSecond {
		t.Fatalf("small terminal second wheel = %d, want %d (max %d)", small.sugScroll, wantSecond, smallMax)
	}
	if small.sugScroll < smallMax {
		pressKey(small, keyWheelDown)
		if small.sugScroll != smallMax {
			t.Fatalf("small terminal next wheel = %d, want clamped %d", small.sugScroll, smallMax)
		}
	}
	plain = stripANSI(small.renderFrame())
	if !strings.Contains(plain, smallMatches[len(smallMatches)-1].name) {
		t.Fatalf("scrolled menu does not show the last command %q:\n%s", smallMatches[len(smallMatches)-1].name, plain)
	}
	assertFrameShape(t, small)

	// With no overflow, the wheel scrolls the transcript as before.
	tail := testUI(80, 12)
	seedScrollableLog(tail, 40)
	feedText(tail, "/s")
	if len(slashMatches("/s")) > tail.layout().sugVisible {
		t.Fatal("precondition: /s should fit without menu scrolling")
	}
	pressKey(tail, keyWheelUp)
	if tail.scroll != wheelScrollStep {
		t.Fatalf("wheel with a fitting menu should scroll transcript: %d", tail.scroll)
	}

	// Tab completion still cycles the matches for the current prefix.
	tab := testUI(80, 24)
	feedText(tab, "/")
	pressKey(tab, keyWheelDown)
	feedText(tab, "s")
	pressKey(tab, keyTab)
	if tab.buf.String() != "/status" {
		t.Fatalf("Tab after wheel = %q, want /status", tab.buf.String())
	}
	pressKey(tab, keyTab)
	if tab.buf.String() != "/sessions" {
		t.Fatalf("second Tab = %q, want /sessions", tab.buf.String())
	}
	pressKey(tab, keyTab)
	if tab.buf.String() != "/status" {
		t.Fatalf("third Tab = %q, want /status", tab.buf.String())
	}
}

func TestWheelPagesSessionsInTUI(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 25)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	u := testUI(100, 30)
	u.setLanguage("en")
	for i := 0; i < 40; i++ {
		u.log.append(fmt.Sprintf("history-%02d", i), logPlain)
	}
	u.runCommand(r, "/sessions")
	if r.sessionPage != 1 {
		t.Fatalf("sessionPage after /sessions = %d, want 1", r.sessionPage)
	}
	if u.sessionPager == nil {
		t.Fatal("/sessions did not arm the TUI session pager")
	}
	if !logContains(u, "  ses_01 [1]  Title 01  upd-01") || !logContains(u, "page 1/3 · 25 session(s)") {
		t.Fatal("page 1 output missing")
	}
	if u.scroll != 0 {
		t.Fatalf("scroll after /sessions = %d, want tail", u.scroll)
	}

	// PageUp/PageDown keep scrolling the transcript and must not turn pages.
	pressKey(u, keyPageUp)
	if u.scroll == 0 || r.sessionPage != 1 {
		t.Fatalf("PageUp paged sessions or did not scroll: scroll=%d page=%d", u.scroll, r.sessionPage)
	}
	pressKey(u, keyPageDown)
	if u.scroll != 0 || r.sessionPage != 1 {
		t.Fatalf("PageDown paged sessions or did not return to tail: scroll=%d page=%d", u.scroll, r.sessionPage)
	}

	// Wheel down at the tail replaces the listing with page 2 in place.
	eff := pressKey(u, keyWheelDown)
	if eff.kind != effectSessionsPage || eff.step != 1 {
		t.Fatalf("wheel down effect = %+v, want effectSessionsPage +1", eff)
	}
	if !u.runSessionsPage(r, eff.step) {
		t.Fatal("runSessionsPage returned false for page 2")
	}
	if r.sessionPage != 2 {
		t.Fatalf("sessionPage after wheel page = %d, want 2", r.sessionPage)
	}
	if !logContains(u, "  ses_11 [1]  Title 11  upd-11") || !logContains(u, "page 2/3 · 25 session(s)") {
		t.Fatal("page 2 output missing after wheel page turn")
	}
	if logContains(u, "Title 01") {
		t.Fatal("page 1 listing was appended instead of replaced")
	}
	if !logContains(u, "history-00") {
		t.Fatal("wheel page turn dropped earlier transcript history")
	}
	if u.scroll != 0 || len(u.log.blocks) != u.sessionPager.blockEnd {
		t.Fatalf("after page turn: scroll=%d pager=%+v blocks=%d", u.scroll, u.sessionPager, len(u.log.blocks))
	}

	// /use <index> now refers to page 2, proving repl.sessionPage followed.
	u.runCommand(r, "/use 1")
	if r.current != "ses_11" {
		t.Fatalf("/use 1 after wheel page = %q, want ses_11", r.current)
	}
	if !logContains(u, "current session: ses_11 (Title 11), 0 message(s)") {
		t.Fatal("/use output missing after wheel page")
	}
	if u.sessionPager != nil {
		t.Fatal("non-sessions command did not clear the session pager")
	}

	// Fresh listing: page down twice to the last page, then page back up.
	u.runCommand(r, "/sessions 1")
	if u.sessionPager == nil {
		t.Fatal("/sessions 1 did not re-arm the pager")
	}
	eff = pressKey(u, keyWheelDown)
	if eff.kind != effectSessionsPage || eff.step != 1 || !u.runSessionsPage(r, eff.step) {
		t.Fatalf("page 1 -> 2 via wheel failed: %+v", eff)
	}
	eff = pressKey(u, keyWheelDown)
	if eff.kind != effectSessionsPage || eff.step != 1 || !u.runSessionsPage(r, eff.step) {
		t.Fatalf("page 2 -> 3 via wheel failed: %+v", eff)
	}
	if r.sessionPage != 3 || !logContains(u, "ses_25") || !logContains(u, "page 3/3") {
		t.Fatalf("did not reach last session page: page=%d", r.sessionPage)
	}
	// At the last page's tail wheel down has no page to load and is a no-op.
	eff = pressKey(u, keyWheelDown)
	if eff.kind == effectSessionsPage || r.sessionPage != 3 || u.scroll != 0 {
		t.Fatalf("wheel down on last page turned page: eff=%+v page=%d scroll=%d", eff, r.sessionPage, u.scroll)
	}
	// Wheel up at the tail returns to page 2, then page 1.
	eff = pressKey(u, keyWheelUp)
	if eff.kind != effectSessionsPage || eff.step != -1 || !u.runSessionsPage(r, eff.step) {
		t.Fatalf("page 3 -> 2 via wheel failed: %+v", eff)
	}
	if r.sessionPage != 2 || !logContains(u, "ses_11") || logContains(u, "ses_25") {
		t.Fatalf("page 2 not restored after wheel up: page=%d", r.sessionPage)
	}
	eff = pressKey(u, keyWheelUp)
	if eff.kind != effectSessionsPage || eff.step != -1 || !u.runSessionsPage(r, eff.step) {
		t.Fatalf("page 2 -> 1 via wheel failed: %+v", eff)
	}
	if r.sessionPage != 1 || !logContains(u, "Title 01") {
		t.Fatalf("page 1 not restored after wheel up: page=%d", r.sessionPage)
	}
	// On page 1 at the tail, wheel up is the ordinary transcript scroll again.
	eff = pressKey(u, keyWheelUp)
	if eff.kind == effectSessionsPage || r.sessionPage != 1 || u.scroll != wheelScrollStep {
		t.Fatalf("page 1 wheel up: eff=%+v page=%d scroll=%d", eff, r.sessionPage, u.scroll)
	}
	// Wheel down first scrolls back to the tail; a second notch turns page 2.
	pressKey(u, keyWheelDown)
	if u.scroll != 0 || r.sessionPage != 1 {
		t.Fatalf("wheel down did not scroll back to tail: scroll=%d page=%d", u.scroll, r.sessionPage)
	}
	eff = pressKey(u, keyWheelDown)
	if eff.kind != effectSessionsPage || eff.step != 1 {
		t.Fatalf("wheel down at tail after scroll = %+v, want page turn", eff)
	}
	if !u.runSessionsPage(r, eff.step) || r.sessionPage != 2 {
		t.Fatalf("second page turn failed: page=%d", r.sessionPage)
	}
}

func TestSessionPagerDisarmsOnTranscriptChangeAndSinglePage(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	seedSessions(st, 5)
	r, _ := newTestRepl(t, srv.URL)
	r.lang = "en"
	u := testUI(100, 30)
	u.setLanguage("en")
	u.runCommand(r, "/sessions")
	if u.sessionPager != nil {
		t.Fatal("a single-page /sessions listing armed the pager")
	}
	pressKey(u, keyWheelUp)
	if u.scroll != 0 {
		t.Fatalf("single page wheel up scrolled unexpectedly: %d", u.scroll)
	}

	seedSessions(st, 25)
	u.runCommand(r, "/sessions 2")
	if u.sessionPager == nil || r.sessionPage != 2 {
		t.Fatalf("/sessions 2 did not arm page 2: pager=%+v page=%d", u.sessionPager, r.sessionPage)
	}
	// Anything else appended after the listing invalidates the page range;
	// the wheel must fall back to ordinary transcript scrolling.
	u.log.append("new output after listing", logPlain)
	eff := pressKey(u, keyWheelDown)
	if eff.kind == effectSessionsPage {
		t.Fatalf("wheel paged a stale listing: %+v", eff)
	}
	if u.sessionPager != nil {
		t.Fatal("stale pager was not cleared")
	}
	if r.sessionPage != 2 {
		t.Fatalf("stale wheel changed sessionPage to %d", r.sessionPage)
	}
	if u.scroll != 0 {
		t.Fatalf("stale listing wheel scroll = %d, want 0", u.scroll)
	}
}
