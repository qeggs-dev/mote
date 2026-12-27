package clientcli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

func cellRangeText(text string, start, end int) string {
	var b strings.Builder
	cell := 0
	for _, r := range text {
		w := runeCellWidth(r)
		if w <= 0 {
			continue
		}
		if cell >= start && cell+w <= end {
			b.WriteRune(r)
		}
		cell += w
	}
	return b.String()
}

func rowLinkSegments(row renderedLog) []string {
	var out []string
	for _, l := range row.links {
		out = append(out, cellRangeText(row.text, l.col, l.col+l.width))
	}
	return out
}

func linkColOfText(row renderedLog, sub string) int {
	i := strings.Index(row.text, sub)
	if i < 0 {
		return -1
	}
	return displayWidth(row.text[:i])
}

func findTranscriptLine(lines []renderedLog, sub string) int {
	for i, row := range lines {
		if strings.Contains(row.text, sub) {
			return i
		}
	}
	return -1
}

func openLinkTestUI(markdown string) *vimUI {
	u := newVimUI(80, 24, &logView{})
	u.setLanguage("en")
	u.log.appendMarkdown(markdown)
	return u
}

func selectWholeTranscriptLine(u *vimUI, lineIdx int) {
	lines := u.transcriptLines()
	w := displayWidth(lines[lineIdx].text)
	dragTranscript(u, lineIdx, 0, lineIdx, w-1)
}

func runOpenLinkThroughCommand(t *testing.T, u *vimUI) {
	t.Helper()
	eff := submitText(u, "/openlink")
	if eff.kind != effectCommand || eff.text != "/openlink" {
		t.Fatalf("submitted /openlink = %+v, want effectCommand /openlink", eff)
	}
	r := &repl{lang: "en", out: &bytes.Buffer{}, errOut: &bytes.Buffer{}}
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal("/openlink unexpectedly quit")
	}
}

func TestRenderedLinksCarryLabelAndTargetMetadata(t *testing.T) {
	t.Run("label and displayed URL share the target", func(t *testing.T) {
		rows := renderMarkdown("Read [the docs](https://example.test/path?q=1) now.", 120)
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1: %+v", len(rows), rows)
		}
		row := rows[0]
		if !strings.Contains(row.text, "the docs (https://example.test/path?q=1)") {
			t.Fatalf("unexpected rendered text: %q", row.text)
		}
		if len(row.links) < 2 {
			t.Fatalf("links = %+v, want label and URL regions", row.links)
		}
		seenLabel, seenURL := false, false
		for _, l := range row.links {
			if l.url != "https://example.test/path?q=1" {
				t.Fatalf("link target = %q", l.url)
			}
			if l.col < 0 || l.width <= 0 || l.col+l.width > displayWidth(row.text) {
				t.Fatalf("link region out of bounds: %+v in %q", l, row.text)
			}
			switch cellRangeText(row.text, l.col, l.col+l.width) {
			case "the docs":
				seenLabel = true
			case "https://example.test/path?q=1":
				seenURL = true
			}
		}
		if !seenLabel || !seenURL {
			t.Fatalf("link regions = %+v, want label and URL", row.links)
		}
		labelCol := linkColOfText(row, "the docs")
		if url, ok := renderedLinkAt(row, labelCol); !ok || url != "https://example.test/path?q=1" {
			t.Fatalf("renderedLinkAt(label col %d) = %q, %v", labelCol, url, ok)
		}
		if _, ok := renderedLinkAt(row, 0); ok {
			t.Fatal("plain leading text was treated as a link")
		}
	})

	t.Run("mailto label hides the URL target yet remains clickable", func(t *testing.T) {
		rows := renderMarkdown("[user@example.test](mailto:user@example.test)", 80)
		row := rows[0]
		if strings.Contains(row.text, "mailto:") {
			t.Fatalf("mailto protocol unexpectedly displayed: %q", row.text)
		}
		if len(row.links) != 1 || row.links[0].url != "mailto:user@example.test" {
			t.Fatalf("links = %+v", row.links)
		}
		if got := cellRangeText(row.text, row.links[0].col, row.links[0].col+row.links[0].width); got != "user@example.test" {
			t.Fatalf("link region text = %q", got)
		}
		if url, ok := renderedLinkAt(row, 0); !ok || url != "mailto:user@example.test" {
			t.Fatalf("hidden-target label not clickable: %q, %v", url, ok)
		}
	})

	t.Run("code and unsafe schemes produce no link regions", func(t *testing.T) {
		rows := renderMarkdown("`https://not-a-link.test` and [bad](javascript:alert(1))", 100)
		for _, row := range rows {
			if len(row.links) != 0 {
				t.Fatalf("unexpected link regions in %q: %+v", row.text, row.links)
			}
		}
	})

	t.Run("wrapping and list prefix keep regions aligned", func(t *testing.T) {
		const target = "https://example.test/abcdefghijklmnopqrstuvwxyz"
		rows := renderMarkdown("- [docs]("+target+")", 22)
		var joined strings.Builder
		for _, row := range rows {
			for _, l := range row.links {
				if l.col < 0 || l.width <= 0 || l.col+l.width > displayWidth(row.text) {
					t.Fatalf("wrapped link region out of bounds: %+v in %q", l, row.text)
				}
				if l.url != target {
					t.Fatalf("wrapped link target = %q", l.url)
				}
				joined.WriteString(cellRangeText(row.text, l.col, l.col+l.width))
			}
		}
		if got := joined.String(); got != "docs"+target {
			t.Fatalf("wrapped link region text = %q, want docs+target", got)
		}
	})

	t.Run("table cells carry link regions with borders and padding", func(t *testing.T) {
		src := "| name | link |\n| --- | --- |\n| row | [docs](https://example.test/table) |\n"
		rows := renderMarkdown(src, 80)
		found := 0
		for _, row := range rows {
			for _, l := range row.links {
				found++
				if l.url != "https://example.test/table" {
					t.Fatalf("table link target = %q", l.url)
				}
				if l.col < 0 || l.width <= 0 || l.col+l.width > displayWidth(row.text) {
					t.Fatalf("table link region out of bounds: %+v in %q", l, row.text)
				}
				seg := cellRangeText(row.text, l.col, l.col+l.width)
				if seg != "docs" && seg != "https://example.test/table" {
					t.Fatalf("table link region = %q in %q", seg, row.text)
				}
			}
		}
		if found < 2 {
			t.Fatalf("table links found = %d, want label and displayed URL", found)
		}
	})
}

func TestLiveMarkdownLinksAreClickable(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	var opened []string
	u.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "See [live](https://live.test/x)"})
	lines := u.transcriptLines()
	lineIdx := findTranscriptLine(lines, "live")
	if lineIdx < 0 {
		t.Fatalf("live link row missing: %+v", lines)
	}
	col := linkColOfText(lines[lineIdx], "live")
	ev := mouseAt(u, keyMouseDown, lineIdx, col)
	ev.ctrl = true
	u.handleKey(ev)
	if len(opened) != 1 || opened[0] != "https://live.test/x" {
		t.Fatalf("ctrl+click live link opened %v", opened)
	}
}

func TestCtrlClickOpensLinkWithoutStartingSelection(t *testing.T) {
	u := openLinkTestUI("Contact [user@example.test](mailto:user@example.test) or visit [the guide](https://example.test/guide).")
	var opened []string
	u.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	lines := u.transcriptLines()
	lineIdx := findTranscriptLine(lines, "user@example.test")
	if lineIdx < 0 {
		t.Fatalf("mailto row missing: %+v", lines)
	}
	col := linkColOfText(lines[lineIdx], "user@example.test")
	ev := mouseAt(u, keyMouseDown, lineIdx, col)
	ev.ctrl = true
	if eff := u.handleKey(ev); eff.kind != effectNone {
		t.Fatalf("ctrl+click effect = %+v", eff)
	}
	if len(opened) != 1 || opened[0] != "mailto:user@example.test" {
		t.Fatalf("ctrl+click hidden mailto target opened %v", opened)
	}
	if u.hasSel || u.mouseDown || u.pendingQuote != "" || u.visual {
		t.Fatalf("ctrl+click started selection: hasSel=%v mouseDown=%v quote=%q visual=%v", u.hasSel, u.mouseDown, u.pendingQuote, u.visual)
	}
	up := mouseAt(u, keyMouseUp, lineIdx, col)
	up.ctrl = true
	u.handleKey(up)
	if u.hasSel || u.pendingQuote != "" {
		t.Fatalf("ctrl+click release created selection: %+v quote=%q", u.sel, u.pendingQuote)
	}

	// Plain click on a link remains selection, not navigation.
	plain := mouseAt(u, keyMouseDown, lineIdx, col)
	u.handleKey(plain)
	if len(opened) != 1 || !u.mouseDown || !u.hasSel {
		t.Fatalf("plain click changed behavior: opened=%v mouseDown=%v hasSel=%v", opened, u.mouseDown, u.hasSel)
	}
	u.handleKey(mouseAt(u, keyMouseUp, lineIdx, col))

	// Ctrl+click a link whose label differs from its target.
	guideLine := findTranscriptLine(u.transcriptLines(), "the guide")
	guideCol := linkColOfText(u.transcriptLines()[guideLine], "the guide")
	ge := mouseAt(u, keyMouseDown, guideLine, guideCol)
	ge.ctrl = true
	u.handleKey(ge)
	if len(opened) != 2 || opened[1] != "https://example.test/guide" {
		t.Fatalf("ctrl+click label opened %v", opened)
	}

	// Launcher failures surface as a transcript error and flash.
	u.openURL = func(string) error { return errors.New("launcher exploded") }
	u.handleKey(ge)
	if !logContains(u, "launcher exploded") || !strings.Contains(u.flash, "launcher exploded") {
		t.Fatalf("open failure not reported: flash=%q blocks=%+v", u.flash, u.log.blocks)
	}
}

func TestSGRMousePreservesCtrlModifier(t *testing.T) {
	ev := decodeSGRMouse("<16;7;3", 'M')
	if ev.kind != keyMouseDown || ev.col != 7 || ev.row != 3 || !ev.ctrl {
		t.Fatalf("ctrl press decoded = %+v", ev)
	}
	if got := decodeSGRMouse("<0;7;3", 'M'); got.ctrl {
		t.Fatalf("plain press marked ctrl: %+v", got)
	}
	if got := decodeSGRMouse("<16;7;3", 'm'); got.kind != keyMouseUp || !got.ctrl {
		t.Fatalf("ctrl release decoded = %+v", got)
	}
	if got := decodeSGRMouse("<48;7;3", 'M'); got.kind != keyMouseDrag || !got.ctrl {
		t.Fatalf("ctrl drag decoded = %+v", got)
	}
	if got := decodeSGRMouse("<64;7;3", 'M'); got.kind != keyWheelUp {
		t.Fatalf("wheel decoded = %+v", got)
	}
}

func TestOpenLinkSingleSelectionOpensImmediately(t *testing.T) {
	u := openLinkTestUI("Read [the guide](https://example.test/guide) now.")
	var opened []string
	u.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	lineIdx := findTranscriptLine(u.transcriptLines(), "the guide")
	selectWholeTranscriptLine(u, lineIdx)
	if u.pendingQuote == "" || !u.hasSel {
		t.Fatal("precondition: transcript selection was not established")
	}
	runOpenLinkThroughCommand(t, u)
	if len(opened) != 1 || opened[0] != "https://example.test/guide" {
		t.Fatalf("single-link /openlink opened %v", opened)
	}
	if u.linkChooser != nil {
		t.Fatal("single link should not open the picker")
	}
}

func TestOpenLinkMultipleSelectionUsesInteractivePicker(t *testing.T) {
	u := openLinkTestUI("First [one](https://one.test/a) then [two](https://two.test/b) end.")
	var opened []string
	u.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	lines := u.transcriptLines()
	lineIdx := findTranscriptLine(lines, "one")
	row := lines[lineIdx]
	// Select from the first link's label through the second link's URL.
	startCol := linkColOfText(row, "one")
	endCol := displayWidth(row.text) - 1
	dragTranscript(u, lineIdx, startCol, lineIdx, endCol)
	if u.pendingQuote == "" {
		t.Fatal("precondition: multi-link selection failed")
	}
	runOpenLinkThroughCommand(t, u)
	if len(opened) != 0 {
		t.Fatalf("multi-link /openlink opened immediately: %v", opened)
	}
	if u.linkChooser == nil {
		t.Fatal("multi-link /openlink did not open the picker")
	}
	if got := len(u.linkChooser.links); got != 2 {
		t.Fatalf("picker links = %d, want 2: %v", got, u.linkChooser.links)
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{
		translate("en", "picker.linkHeader", 2),
		translate("en", "picker.linkHint"),
		translate("en", "picker.range", 1, 2, 2),
		"https://one.test/a",
		"https://two.test/b",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("link picker frame missing %q:\n%s", want, plain)
		}
	}
	assertFrameShape(t, u)

	// Down then Enter opens the second link.
	u.handleKey(keyEvent{kind: keyDown})
	u.handleKey(keyEvent{kind: keyEnter})
	if len(opened) != 1 || opened[0] != "https://two.test/b" {
		t.Fatalf("down+enter opened %v", opened)
	}
	if u.linkChooser != nil {
		t.Fatal("Enter did not close the link picker")
	}
}

func TestOpenLinkPickerMouseClickAndCancel(t *testing.T) {
	u := openLinkTestUI("[one](https://one.test/a) [two](https://two.test/b)")
	var opened []string
	u.openURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}
	lineIdx := findTranscriptLine(u.transcriptLines(), "one")
	selectWholeTranscriptLine(u, lineIdx)
	runOpenLinkThroughCommand(t, u)
	if u.linkChooser == nil {
		t.Fatal("picker did not open")
	}
	if u.layout().logRows < 4 {
		t.Fatalf("test terminal too small: logRows=%d", u.layout().logRows)
	}
	// Header is screen row 1, item 0 is row 2, item 1 is row 3. Click item 1.
	eff := u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 3})
	if eff.kind != effectNone {
		t.Fatalf("picker click effect = %+v", eff)
	}
	if len(opened) != 1 || opened[0] != "https://two.test/b" {
		t.Fatalf("mouse click opened %v", opened)
	}
	if u.linkChooser != nil || u.mouseDown {
		t.Fatalf("click did not close picker cleanly: chooser=%v mouseDown=%v", u.linkChooser != nil, u.mouseDown)
	}
	// A stray release after click activation must not start transcript selection.
	u.handleKey(keyEvent{kind: keyMouseUp, col: 1, row: 3})
	if u.mouseDown {
		t.Fatal("stray release started selection")
	}

	// Clicking a header/footer row keeps the picker open; Esc cancels it.
	u2 := openLinkTestUI("[one](https://one.test/a) [two](https://two.test/b)")
	var opened2 []string
	u2.openURL = func(raw string) error {
		opened2 = append(opened2, raw)
		return nil
	}
	lineIdx = findTranscriptLine(u2.transcriptLines(), "one")
	selectWholeTranscriptLine(u2, lineIdx)
	runOpenLinkThroughCommand(t, u2)
	if u2.linkChooser == nil {
		t.Fatal("picker did not open")
	}
	rows := u2.layout().logRows
	u2.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	u2.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: rows})
	if u2.linkChooser == nil {
		t.Fatal("header/footer click closed the picker")
	}
	u2.handleKey(keyEvent{kind: keyEsc})
	if u2.linkChooser != nil {
		t.Fatal("Esc did not cancel link picker")
	}
	if len(opened2) != 0 {
		t.Fatalf("cancel opened links: %v", opened2)
	}
}

func TestOpenLinkNoSelectionNoLinksAndDedup(t *testing.T) {
	t.Run("no selection", func(t *testing.T) {
		u := openLinkTestUI("[docs](https://example.test/a)")
		called := 0
		u.openURL = func(string) error { called++; return nil }
		u.runOpenLink()
		if called != 0 || !logContains(u, translate("en", "cmd.openlink.noSelection")) {
			t.Fatalf("no-selection handling: called=%d log=%+v", called, u.log.blocks)
		}
	})
	t.Run("selection without links", func(t *testing.T) {
		u := selUI(80, 24, "plain text only")
		called := 0
		u.openURL = func(string) error { called++; return nil }
		selectWholeTranscriptLine(u, 0)
		u.runOpenLink()
		if called != 0 || !logContains(u, translate("en", "cmd.openlink.noLinks")) {
			t.Fatalf("no-link handling: called=%d log=%+v", called, u.log.blocks)
		}
	})
	t.Run("duplicate URL is one link", func(t *testing.T) {
		rows := renderMarkdown("[one](https://same.test/x) and [two](https://same.test/x)", 80)
		link := rows[0].links[0]
		sel := transcriptSelection{anchor: selPoint{line: 0, col: 0}, focus: selPoint{line: 0, col: displayWidth(rows[0].text) - 1}, lines: []string{rows[0].text}}
		links := selectionLinks(rows, sel)
		if len(links) != 1 || links[0] != "https://same.test/x" {
			t.Fatalf("dedup selectionLinks = %v (first link %+v)", links, link)
		}
	})
	t.Run("partial label overlap counts link", func(t *testing.T) {
		rows := renderMarkdown("[docs](https://partial.test/x)", 80)
		if len(rows[0].links) == 0 {
			t.Fatal("precondition: missing link region")
		}
		l := rows[0].links[0]
		sel := transcriptSelection{anchor: selPoint{line: 0, col: l.col + 1}, focus: selPoint{line: 0, col: l.col + 1}, lines: []string{rows[0].text}}
		links := selectionLinks(rows, sel)
		if len(links) != 1 || links[0] != "https://partial.test/x" {
			t.Fatalf("partial overlap links = %v", links)
		}
	})
}

func TestOpenLinkColonCommandAndClassicHint(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "draft")
	pressKey(u, keyEsc)
	eff := enterColon(t, u, "openlink")
	if eff.kind != effectCommand || eff.text != "/openlink" {
		t.Fatalf(":openlink effect = %+v", eff)
	}

	var out bytes.Buffer
	r := &repl{lang: "en", out: &out}
	quit, err := r.command("/openlink")
	if quit || err != nil {
		t.Fatalf("classic /openlink = quit %v err %v", quit, err)
	}
	if got, want := out.String(), messageFor("en", "cmd.openlink.classic")+"\n"; got != want {
		t.Fatalf("classic /openlink output = %q, want %q", got, want)
	}
	if strings.ContainsRune(out.String(), '\x1b') {
		t.Fatal("classic /openlink hint contains ESC")
	}
	if !strings.Contains(helpText, "/openlink") {
		t.Fatal("English /help does not mention /openlink")
	}
}

func TestOpenLinkLocaleCoverageAndPickerChrome(t *testing.T) {
	keys := []string{
		"slash.openlink", "cmd.openlink.classic", "cmd.openlink.noSelection",
		"cmd.openlink.noLinks", "cmd.openlink.failed", "cmd.openlink.opened",
		"picker.linkHeader", "picker.linkHint", "help.key.openLink",
		"help.openLink.desc", "help.note.openlink",
	}
	for _, code := range LanguageCodes() {
		for _, key := range keys {
			msg := messageFor(code, key)
			if msg == key || strings.TrimSpace(msg) == "" || strings.Contains(msg, "%!") {
				t.Errorf("%s: missing or malformed localized key %q: %q", code, key, msg)
			}
		}
		if help := messageFor(code, "cmd.help"); !strings.Contains(help, "/openlink") {
			t.Errorf("%s: cmd.help does not mention /openlink", code)
		}
		foundItem, foundNote := false, false
		for _, e := range helpCatalogFor(code) {
			if e.kind == helpRowItem && e.left == translate(code, "help.key.openLink") {
				foundItem = true
			}
			if e.kind == helpRowNote && e.left == translate(code, "help.note.openlink") {
				foundNote = true
			}
		}
		if !foundItem || !foundNote {
			t.Errorf("%s: ? help catalog missing openlink item/note (item=%v note=%v)", code, foundItem, foundNote)
		}
		u := newVimUI(160, 30, &logView{})
		u.setLanguage(code)
		u.startLinkChooser([]string{"https://one.test/a", "https://two.test/b"})
		plain := stripANSI(u.renderFrame())
		for _, want := range []string{
			translate(code, "picker.linkHeader", 2),
			translate(code, "picker.linkHint"),
			translate(code, "picker.range", 1, 2, 2),
			"https://one.test/a", "https://two.test/b",
		} {
			if !strings.Contains(plain, want) {
				t.Errorf("%s: link picker frame missing %q:\n%s", code, want, plain)
			}
		}
		assertFrameShape(t, u)
	}
}

func TestOpenURLArgvAndValidation(t *testing.T) {
	cases := []struct {
		goos string
		url  string
		want []string
	}{
		{"windows", "https://example.test/a?x=1&y=2", []string{"rundll32.exe", "url.dll,FileProtocolHandler", "https://example.test/a?x=1&y=2"}},
		{"darwin", "https://example.test/a", []string{"open", "https://example.test/a"}},
		{"linux", "http://example.test/a", []string{"xdg-open", "http://example.test/a"}},
		{"linux", "mailto:user@example.test", []string{"xdg-open", "mailto:user@example.test"}},
	}
	for _, tc := range cases {
		got, err := openURLArgvFor(tc.goos, tc.url)
		if err != nil {
			t.Fatalf("openURLArgvFor(%s, %q): %v", tc.goos, tc.url, err)
		}
		if strings.Join(got, "\x00") != strings.Join(tc.want, "\x00") {
			t.Fatalf("openURLArgvFor(%s, %q) = %v, want %v", tc.goos, tc.url, got, tc.want)
		}
	}
	for _, raw := range []string{
		"", "javascript:alert(1)", "data:text/html,hi", "file:///etc/passwd",
		"ftp://example.test/a", "vbscript:msgbox(1)", "http://", "https://example.test/\nnext",
		"https://example.test/\x1b[31m", "relative/path",
	} {
		if argv, err := openURLArgvFor("windows", raw); err == nil || len(argv) != 0 {
			t.Errorf("openURLArgvFor accepted unsafe URL %q: %v", raw, argv)
		}
		if err := openExternalURL(raw); err == nil {
			t.Errorf("openExternalURL accepted unsafe URL %q", raw)
		}
	}
}

func TestPickerFrameworkMouseClickNavigationAndTinyLayout(t *testing.T) {
	p := newPickerModel(20)
	p.clamp(8) // logRows=8 -> header + 6 items + footer
	if idx, ok := p.clickIndex(0, 8); ok {
		t.Fatalf("header click mapped to item %d", idx)
	}
	if idx, ok := p.clickIndex(7, 8); ok {
		t.Fatalf("footer click mapped to item %d", idx)
	}
	if idx, ok := p.clickIndex(1, 8); !ok || idx != 0 {
		t.Fatalf("first item click = %d, %v", idx, ok)
	}
	if idx, ok := p.clickIndex(6, 8); !ok || idx != 5 {
		t.Fatalf("last visible item click = %d, %v", idx, ok)
	}
	res := p.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 4}, 8)
	if !res.handled || !res.activate || p.selected != 2 {
		t.Fatalf("click result = %+v selected = %d, want item 2 activation", res, p.selected)
	}
	if res := p.handleKey(keyEvent{kind: keyMouseDrag, col: 1, row: 5}, 8); !res.handled || res.activate || res.cancel {
		t.Fatalf("drag was not swallowed: %+v", res)
	}
	if res := p.handleKey(keyEvent{kind: keyEsc}, 8); !res.handled || !res.cancel {
		t.Fatalf("Esc result = %+v", res)
	}
	// After scrolling, clicks map to the scrolled window.
	p = newPickerModel(20)
	p.selected = 10
	p.clamp(8) // visible 6 -> scroll 5
	if idx, ok := p.clickIndex(1, 8); !ok || idx != p.scroll {
		t.Fatalf("scrolled first item = %d, %v (scroll %d)", idx, ok, p.scroll)
	}
	if idx, ok := p.clickIndex(5, 8); !ok || idx != p.scroll+4 {
		t.Fatalf("scrolled bottom item = %d, %v", idx, ok)
	}
	// Tiny terminals show only item rows, no title/footer.
	tiny := newPickerModel(5)
	tiny.selected = 2
	tiny.scroll = 2
	tiny.clamp(2)
	if tiny.scroll != 2 {
		t.Fatalf("tiny scroll = %d, want 2", tiny.scroll)
	}
	if idx, ok := tiny.clickIndex(0, 2); !ok || idx != 2 {
		t.Fatalf("tiny row 0 = %d, %v", idx, ok)
	}
	if idx, ok := tiny.clickIndex(1, 2); !ok || idx != 3 {
		t.Fatalf("tiny row 1 = %d, %v", idx, ok)
	}
}

func TestChosPickerMouseClickSelectsSession(t *testing.T) {
	u := testUI(80, 24)
	u.setLanguage("en")
	sessions := []store.Session{{ID: "ses_a", Title: "Alpha"}, {ID: "ses_b", Title: "Beta"}}
	u.startChos(sessions, "ses_a")
	if u.layout().logRows < 4 {
		t.Fatalf("test terminal too small: logRows=%d", u.layout().logRows)
	}
	// Header is screen row 1, Alpha is row 2, Beta is row 3. Click Beta.
	eff := u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 3})
	if eff.kind != effectCommand || eff.text != "/use ses_b" {
		t.Fatalf("session click effect = %+v, want /use ses_b", eff)
	}
	if u.sessionChooser != nil {
		t.Fatal("session click did not close picker")
	}
	// Header/footer clicks are swallowed and keep the picker open.
	u.startChos(sessions, "ses_a")
	u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: 1})
	u.handleKey(keyEvent{kind: keyMouseDown, col: 1, row: u.layout().logRows})
	if u.sessionChooser == nil {
		t.Fatal("header/footer click closed the session picker")
	}
}
