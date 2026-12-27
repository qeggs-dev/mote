package clientcli

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// selPoint is a position in the rendered transcript. line indexes the wrapped
// transcript lines (committed log + streaming live block) at the current
// width; col is a 0-based display-cell offset on that line.
type selPoint struct {
	line int
	col  int
}

// transcriptSelection is an inclusive cell range: every cell between anchor
// and focus is selected. lines snapshots the plain text of the rendered lines
// in the range (lo..hi at the time of selection): before a frame paints the
// highlight or a confirmation reads the text, the snapshot is compared with
// the freshly rendered lines so a stale selection (resize reflow, streaming
// rewrite, replaced transcript) is dropped instead of marking the wrong cells.
type transcriptSelection struct {
	anchor, focus selPoint
	lines         []string
}

// selectionEndpoints returns anchor/focus in reading order. Both are inclusive.
func selectionEndpoints(s transcriptSelection) (selPoint, selPoint) {
	a, b := s.anchor, s.focus
	if b.line < a.line || (b.line == a.line && b.col < a.col) {
		a, b = b, a
	}
	return a, b
}

// transcriptLines returns the wrapped transcript lines the TUI would show:
// committed log entries followed by the transient streaming block when active.
func (u *vimUI) transcriptLines() []renderedLog {
	width := innerWidth(u.width)
	lines := u.log.renderLines(width)
	if u.live.active {
		lines = append(lines, u.renderLiveLines(width)...)
	}
	return lines
}

// transcriptWindow returns the visible [start,end) slice of total rendered
// lines for a transcript area of rows rows and a backward scroll offset.
func transcriptWindow(total, rows, scroll int) (start, end int) {
	if rows < 0 {
		rows = 0
	}
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	start = total - rows - scroll
	if start < 0 {
		start = 0
	}
	end = start + rows
	if end > total {
		end = total
	}
	return start, end
}

// selectionMatches reports whether the snapshot selection still describes the
// same visible text in lines.
func (u *vimUI) selectionMatches(lines []renderedLog) bool {
	if !u.hasSel {
		return false
	}
	a, b := selectionEndpoints(u.sel)
	if a.line < 0 || b.line >= len(lines) || len(u.sel.lines) != b.line-a.line+1 {
		return false
	}
	for i := a.line; i <= b.line; i++ {
		if lines[i].text != u.sel.lines[i-a.line] {
			return false
		}
	}
	return true
}

// snapshotSelection records the plain text of the selected rendered lines. It
// returns false (and drops the selection) if the endpoints are out of range.
func (u *vimUI) snapshotSelection(lines []renderedLog) bool {
	if !u.hasSel {
		return false
	}
	a, b := selectionEndpoints(u.sel)
	if a.line < 0 || b.line >= len(lines) {
		u.hasSel = false
		return false
	}
	snap := make([]string, b.line-a.line+1)
	for i := a.line; i <= b.line; i++ {
		snap[i-a.line] = lines[i].text
	}
	u.sel.lines = snap
	return true
}

// clearSelectionState drops the visible selection, any mouse drag and keyboard
// visual mode. It does not touch pendingQuote.
func (u *vimUI) clearSelectionState() {
	u.hasSel = false
	u.sel = transcriptSelection{}
	u.mouseDown = false
	u.visual = false
	u.selGoalX = -1
}

// clearPendingQuote clears the quote and the selection highlight together.
func (u *vimUI) clearPendingQuote() {
	u.pendingQuote = ""
	u.clearSelectionState()
}

// dropStaleSelection is called when the rendered transcript no longer matches
// the selection snapshot. An unconfirmed selection is cancelled; a confirmed
// quote keeps its immutable text but loses the stale highlight.
func (u *vimUI) dropStaleSelection() {
	if u.pendingQuote == "" {
		u.clearPendingQuote()
		return
	}
	u.clearSelectionState()
}

// cursorStops returns the display cells where a keyboard cursor may sit on a
// line: the first cell of every positive-width rune (plus 0 for an empty
// line). Zero-width marks belong to their base rune and never get a stop.
func cursorStops(text string) []int {
	stops := []int{0}
	cell := 0
	for _, r := range text {
		w := runeCellWidth(r)
		if w <= 0 {
			continue
		}
		if cell > stops[len(stops)-1] {
			stops = append(stops, cell)
		}
		cell += w
	}
	return stops
}

// stopAtOrBefore returns the cursor stop at or before target.
func stopAtOrBefore(stops []int, target int) int {
	if target <= stops[0] {
		return stops[0]
	}
	for i := len(stops) - 1; i >= 0; i-- {
		if stops[i] <= target {
			return stops[i]
		}
	}
	return stops[0]
}

// selectionCellAt maps a 0-based terminal cell on a plain line to a cursor
// stop (the leading cell of the rune covering it), so a wide character is
// never split by a mouse anchor/focus.
func selectionCellAt(text string, cell int) int {
	stops := cursorStops(text)
	width := displayWidth(text)
	if width <= 0 {
		return 0
	}
	if cell < 0 {
		cell = 0
	}
	if cell > width-1 {
		cell = width - 1
	}
	return stopAtOrBefore(stops, cell)
}

// lastNonSpaceStop returns the leading cell of the last non-space rune, used
// as the initial keyboard selection cursor so the most recent answer's final
// character is selected first. All-space/empty lines fall back to cell 0.
func lastNonSpaceStop(text string) int {
	last := 0
	cell := 0
	for _, r := range text {
		w := runeCellWidth(r)
		if w > 0 {
			if !unicode.IsSpace(r) {
				last = cell
			}
			cell += w
		}
	}
	return last
}

// lastStop returns the leading cell of the last rune on the line (the Home/End
// "end"), or 0 for an empty line.
func lastStop(text string) int {
	stops := cursorStops(text)
	return stops[len(stops)-1]
}

// selectionTextFor projects the inclusive selection onto the visible plain
// text: line breaks join wrapped rows, trailing spaces/tabs of each row are
// trimmed, leading/trailing blank rows are dropped (interior blank lines are
// kept) and wide runes are included whole because selection is cell overlap
// based. The result contains no ANSI.
func selectionTextFor(lines []renderedLog, s transcriptSelection) string {
	a, b := selectionEndpoints(s)
	if a.line < 0 || b.line >= len(lines) {
		return ""
	}
	var out []string
	for i := a.line; i <= b.line; i++ {
		text := lines[i].text
		width := displayWidth(text)
		startCell := 0
		endCell := width
		if i == a.line {
			startCell = a.col
		}
		if i == b.line {
			endCell = b.col + 1
		}
		if startCell < 0 {
			startCell = 0
		}
		if endCell > width {
			endCell = width
		}
		var sb strings.Builder
		cell := 0
		lastIncluded := startCell == 0 && endCell > 0
		for _, r := range text {
			w := runeCellWidth(r)
			if w <= 0 {
				if lastIncluded {
					sb.WriteRune(r)
				}
				continue
			}
			include := cell < endCell && cell+w > startCell
			if include {
				sb.WriteRune(r)
			}
			lastIncluded = include
			cell += w
		}
		out = append(out, strings.TrimRight(sb.String(), " \t"))
	}
	for len(out) > 0 && out[0] == "" {
		out = out[1:]
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// formatQuoteText mirrors DSH's formatQuoteText: normalize CRLF/CR to LF and
// prefix every input line (including blank ones) with "> ".
func formatQuoteText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = "> " + line
	}
	return strings.Join(lines, "\n")
}

// combineQuotedMessage is the DSH prompt join: one converted blockquote, then
// a blank line and the user's trimmed text when there is any. A quote without
// typed text is valid and is sent on its own.
func combineQuotedMessage(quote, typed string) string {
	typed = strings.TrimSpace(typed)
	switch {
	case quote == "":
		return typed
	case typed == "":
		return quote
	default:
		return quote + "\n\n" + typed
	}
}

// ansiTokenEnd returns the end offset of the escape sequence starting at i
// (styled text produced by the renderers only contains SGR CSI sequences, but
// other standard forms are skipped safely so they are never measured as text).
func ansiTokenEnd(s string, i int) int {
	n := len(s)
	if i >= n || s[i] != 0x1b {
		return i + 1
	}
	j := i + 1
	if j >= n {
		return n
	}
	switch s[j] {
	case '[':
		j++
		for j < n && !(s[j] >= 0x40 && s[j] <= 0x7e) {
			j++
		}
		if j < n {
			j++
		}
		return j
	case ']', 'P', '^', '_':
		j++
		for j < n {
			if s[j] == 0x07 {
				return j + 1
			}
			if s[j] == 0x1b && j+1 < n && s[j+1] == '\\' {
				return j + 2
			}
			j++
		}
		return n
	case 'O':
		if j+1 < n {
			return j + 2
		}
		return n
	default:
		return j + 1
	}
}

// updateSGRFlags tracks the original SGR bold/underline/reverse state so the
// cursor overlay can restore it exactly after a cell it temporarily restyled.
func updateSGRFlags(seq string, bold, underline, reverse *bool) {
	if len(seq) < 3 || seq[0] != 0x1b || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return
	}
	body := seq[2 : len(seq)-1]
	if body == "" {
		*bold, *underline, *reverse = false, false, false
		return
	}
	for _, part := range strings.Split(body, ";") {
		p := part
		if k := strings.IndexByte(p, ':'); k >= 0 {
			p = p[:k]
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			continue
		}
		switch n {
		case 0:
			*bold, *underline, *reverse = false, false, false
		case 1:
			*bold = true
		case 22:
			*bold = false
		case 4, 21:
			*underline = true
		case 24:
			*underline = false
		case 7:
			*reverse = true
		case 27:
			*reverse = false
		}
	}
}

func writeReverseState(b *strings.Builder, reverse bool) {
	if reverse {
		b.WriteString("\x1b[7m")
	} else {
		b.WriteString("\x1b[27m")
	}
}

// highlightLine adds reverse-video selection to the cells in
// [startCell,endCell) without removing or reordering any existing SGR
// sequence. A cursorCell >= 0 also gets bold+underline so the keyboard
// selection cursor stands out from the rest of the range. After every
// overlaid rune the original reverse/bold/underline state is restored.
func highlightLine(styled string, startCell, endCell, cursorCell int) string {
	if startCell < 0 {
		startCell = 0
	}
	if endCell <= startCell && cursorCell < 0 {
		return styled
	}
	var b strings.Builder
	b.Grow(len(styled) + 16)
	cell := 0
	lastState := 0
	bold, underline, reverse := false, false, false
	for i := 0; i < len(styled); {
		if styled[i] == 0x1b {
			j := ansiTokenEnd(styled, i)
			if j <= i {
				j = i + 1
			}
			seq := styled[i:j]
			b.WriteString(seq)
			updateSGRFlags(seq, &bold, &underline, &reverse)
			i = j
			continue
		}
		r, size := utf8.DecodeRuneInString(styled[i:])
		if size <= 0 {
			size = 1
		}
		w := runeCellWidth(r)
		state := lastState
		if w > 0 {
			state = 0
			if cell < endCell && cell+w > startCell {
				state = 1
			}
			if cursorCell >= 0 && cursorCell >= cell && cursorCell < cell+w {
				state = 2
			}
			cell += w
			lastState = state
		} else if state == 0 && cell >= startCell && cell < endCell {
			state = 1
		}
		switch state {
		case 1:
			b.WriteString("\x1b[7m")
			b.WriteRune(r)
			writeReverseState(&b, reverse)
		case 2:
			b.WriteString("\x1b[7m\x1b[1m\x1b[4m")
			b.WriteRune(r)
			writeReverseState(&b, reverse)
			if bold {
				b.WriteString("\x1b[1m")
			} else {
				b.WriteString("\x1b[22m")
			}
			if underline {
				b.WriteString("\x1b[4m")
			} else {
				b.WriteString("\x1b[24m")
			}
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// quotePreviewRows returns the localized heading followed by the wrapped
// Markdown blockquote that will be sent. layout() caps the rows it shows.
func (u *vimUI) quotePreviewRows(width int) []string {
	if u.pendingQuote == "" || width < 1 {
		return nil
	}
	rows := []string{truncateDisplay(u.t("quote.previewLabel"), width)}
	for _, line := range wrapDisplay(u.pendingQuote, width) {
		rows = append(rows, line)
	}
	return rows
}

// isSelectionMouse reports whether ev is one of the left-button selection
// mouse events decoded by decodeSGRMouse.
func isSelectionMouse(ev keyEvent) bool {
	return ev.kind == keyMouseDown || ev.kind == keyMouseDrag || ev.kind == keyMouseUp
}

// selectionStyledLine returns one rendered transcript line with the current
// selection overlay applied. The keyboard cursor (and the moving focus while
// a mouse drag is in progress) gets the stronger cursor style.
func (u *vimUI) selectionStyledLine(styled, text string, line int) string {
	lo, hi := selectionEndpoints(u.sel)
	width := displayWidth(text)
	startCell, endCell := 0, width
	if line == lo.line {
		startCell = lo.col
	}
	if line == hi.line {
		endCell = hi.col + 1
	}
	if startCell < 0 {
		startCell = 0
	}
	if startCell > width {
		startCell = width
	}
	if endCell < 0 {
		endCell = 0
	}
	if endCell > width {
		endCell = width
	}
	cursor := -1
	if (u.visual || u.mouseDown) && line == u.sel.focus.line {
		cursor = u.sel.focus.col
	}
	if width == 0 && cursor >= 0 {
		// An empty line has no rune to reverse; paint a one-cell reverse cursor
		// block instead so the keyboard selection cursor stays visible there.
		return styled + "\x1b[7m\x1b[1m\x1b[4m \x1b[27m\x1b[22m\x1b[24m"
	}
	return highlightLine(styled, startCell, endCell, cursor)
}

// handleMouseKey owns left-button press/drag/release over the visible
// transcript. A press starts a new anchor (and clears the previous quote), a
// drag moves the focus, and release confirms the quote. A press outside the
// transcript, or a click inside it, clears the pending selection. Wheel events
// never reach this handler.
func (u *vimUI) handleMouseKey(ev keyEvent) {
	lines := u.transcriptLines()
	lay := u.layout()
	rows := lay.logRows
	inner := innerWidth(u.width)
	total := len(lines)
	start, end := transcriptWindow(total, rows, u.scroll)

	switch ev.kind {
	case keyMouseDown:
		u.mouseDown = false
		row := ev.row - 1
		col := ev.col - 1
		if total == 0 || row < 0 || row >= rows || col < 0 || col >= inner {
			u.pressOutsideTranscript()
			return
		}
		line := start + row
		if line < 0 || line >= total || line >= end {
			u.pressOutsideTranscript()
			return
		}
		if ev.ctrl {
			if url, ok := renderedLinkAt(lines[line], col); ok {
				u.openLinkURL(url)
				return
			}
		}
		// Drop the old highlight/visual mode but keep the pending quote text
		// (and its preview rows) until release replaces or clears it. Keeping the
		// preview during the drag also keeps the transcript layout stable.
		u.clearSelectionState()
		p := selectionCellAt(lines[line].text, col)
		u.sel = transcriptSelection{anchor: selPoint{line: line, col: p}, focus: selPoint{line: line, col: p}}
		u.hasSel = true
		u.mouseDown = true
		u.selGoalX = -1
		u.snapshotSelection(lines)
		u.flash = ""

	case keyMouseDrag:
		if !u.mouseDown {
			return
		}
		if !u.hasSel || !u.selectionMatches(lines) {
			u.clearSelectionState()
			return
		}
		if total == 0 || rows <= 0 {
			u.clearSelectionState()
			return
		}
		row := ev.row - 1
		col := ev.col - 1
		if row < 0 {
			row = 0
		}
		if row >= rows {
			row = rows - 1
		}
		line := start + row
		if line >= total {
			line = total - 1
		}
		if line < 0 {
			line = 0
		}
		u.sel.focus = selPoint{line: line, col: selectionCellAt(lines[line].text, col)}
		u.selGoalX = -1
		u.snapshotSelection(lines)

	case keyMouseUp:
		if !u.mouseDown {
			return
		}
		u.mouseDown = false
		if !u.hasSel || !u.selectionMatches(lines) {
			u.clearPendingQuote()
			return
		}
		a, b := selectionEndpoints(u.sel)
		if a == b {
			// A plain click clears the pending selection.
			u.clearPendingQuote()
			return
		}
		text := selectionTextFor(lines, u.sel)
		if text == "" {
			u.clearPendingQuote()
			return
		}
		u.pendingQuote = formatQuoteText(text)
		u.visual = false
		u.selGoalX = -1
		u.hasSel = true
		u.snapshotSelection(lines)
		u.flash = ""
	}
}

// pressOutsideTranscript is a left-button press on chrome (input, rules,
// status, suggestions) or on transcript padding below the last line: it is
// never a text selection and clears any pending selection/quote.
func (u *vimUI) pressOutsideTranscript() {
	u.clearPendingQuote()
}

// beginVisualSelection implements NORMAL "v": enter keyboard transcript
// selection mode with the anchor on the last non-empty visible line's final
// character. The prompt draft and NORMAL mode are untouched.
func (u *vimUI) beginVisualSelection() {
	lines := u.transcriptLines()
	total := len(lines)
	fallback := -1
	for i := total - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i].text) != "" {
			fallback = i
			break
		}
	}
	if fallback < 0 {
		u.flash = u.t("flash.quoteEmpty")
		return
	}
	// A new selection replaces the old one before the visible window is used
	// for the initial cursor, so its preview rows no longer shrink the view.
	u.clearPendingQuote()
	rows := u.layout().logRows
	start, end := transcriptWindow(total, rows, u.scroll)
	line := -1
	for i := end - 1; i >= start; i-- {
		if strings.TrimSpace(lines[i].text) != "" {
			line = i
			break
		}
	}
	if line < 0 {
		line = fallback
	}
	col := lastNonSpaceStop(lines[line].text)
	u.sel = transcriptSelection{anchor: selPoint{line: line, col: col}, focus: selPoint{line: line, col: col}}
	u.hasSel = true
	u.snapshotSelection(lines)
	u.visual = true
	u.mouseDown = false
	u.selGoalX = -1
	u.flash = ""
}

// revealVisualCursor adjusts the backward scroll so the keyboard selection
// cursor stays inside the transcript window.
func (u *vimUI) revealVisualCursor(lines []renderedLog) {
	total := len(lines)
	if total == 0 {
		return
	}
	rows := u.layout().logRows
	if rows <= 0 {
		return
	}
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if u.scroll > maxScroll {
		u.scroll = maxScroll
	}
	if u.scroll < 0 {
		u.scroll = 0
	}
	start := total - rows - u.scroll
	if start < 0 {
		start = 0
	}
	focus := u.sel.focus.line
	if focus < start {
		u.scroll += start - focus
	} else if focus >= start+rows {
		u.scroll -= focus - (start + rows - 1)
	}
	if u.scroll < 0 {
		u.scroll = 0
	}
	if u.scroll > maxScroll {
		u.scroll = maxScroll
	}
}

func (u *vimUI) setVisualFocus(line, col int, lines []renderedLog) {
	total := len(lines)
	if total == 0 {
		return
	}
	if line < 0 {
		line = 0
	}
	if line >= total {
		line = total - 1
	}
	col = stopAtOrBefore(cursorStops(lines[line].text), col)
	u.sel.focus = selPoint{line: line, col: col}
	u.snapshotSelection(lines)
	u.revealVisualCursor(lines)
}

func (u *vimUI) moveVisualHorizontal(dir int, lines []renderedLog) {
	f := u.sel.focus
	if f.line < 0 || f.line >= len(lines) {
		return
	}
	stops := cursorStops(lines[f.line].text)
	idx := 0
	for i, c := range stops {
		if c == f.col {
			idx = i
			break
		}
	}
	next := idx + dir
	if next < 0 || next >= len(stops) {
		return
	}
	u.selGoalX = -1
	u.setVisualFocus(f.line, stops[next], lines)
}

func (u *vimUI) moveVisualVertical(dir int, lines []renderedLog) {
	f := u.sel.focus
	if u.selGoalX < 0 {
		u.selGoalX = f.col
	}
	line := f.line + dir
	if line < 0 || line >= len(lines) {
		return
	}
	u.setVisualFocus(line, stopAtOrBefore(cursorStops(lines[line].text), u.selGoalX), lines)
}

func (u *vimUI) visualPageStep() int {
	rows := u.layout().logRows
	if rows <= 1 {
		return 1
	}
	return rows - 1
}

func (u *vimUI) moveVisualPage(delta int, lines []renderedLog) {
	f := u.sel.focus
	if u.selGoalX < 0 {
		u.selGoalX = f.col
	}
	// Scroll the viewport by the same amount and move the cursor with it, so
	// PageUp/PageDown (and the wheel in visual mode) both scroll and move.
	rows := u.layout().logRows
	maxScroll := len(lines) - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	u.scroll -= delta
	if u.scroll < 0 {
		u.scroll = 0
	}
	if u.scroll > maxScroll {
		u.scroll = maxScroll
	}
	line := f.line + delta
	if line < 0 {
		line = 0
	}
	if line >= len(lines) {
		line = len(lines) - 1
	}
	u.setVisualFocus(line, stopAtOrBefore(cursorStops(lines[line].text), u.selGoalX), lines)
}

func (u *vimUI) cancelVisualSelection() {
	u.clearSelectionState()
	u.flash = u.t("flash.quoteCancelled")
}

func (u *vimUI) confirmVisualSelection(lines []renderedLog) cliEffect {
	text := selectionTextFor(lines, u.sel)
	if text == "" {
		u.flash = u.t("flash.quoteEmpty")
		return cliEffect{}
	}
	u.pendingQuote = formatQuoteText(text)
	u.visual = false
	u.mouseDown = false
	u.hasSel = true
	u.selGoalX = -1
	u.mode = modeInsert
	u.pending = ""
	u.goalX = -1
	u.flash = ""
	return cliEffect{}
}

// handleVisualKey owns the keyboard while NORMAL "v" transcript selection is
// active. Only selection movements, Enter/y (confirm), Esc/Ctrl+C and v
// (cancel) are handled; every other key is ignored so the prompt draft cannot
// be edited or submitted by accident.
func (u *vimUI) handleVisualKey(ev keyEvent) cliEffect {
	lines := u.transcriptLines()
	if !u.hasSel || !u.selectionMatches(lines) {
		u.dropStaleSelection()
		return cliEffect{}
	}
	total := len(lines)
	switch ev.kind {
	case keyEsc:
		u.cancelVisualSelection()
		return cliEffect{}
	case keyEnter:
		return u.confirmVisualSelection(lines)
	case keyLeft:
		u.moveVisualHorizontal(-1, lines)
	case keyRight:
		u.moveVisualHorizontal(1, lines)
	case keyUp:
		u.moveVisualVertical(-1, lines)
	case keyDown:
		u.moveVisualVertical(1, lines)
	case keyHome:
		u.selGoalX = -1
		u.setVisualFocus(u.sel.focus.line, 0, lines)
	case keyEnd:
		u.selGoalX = -1
		u.setVisualFocus(u.sel.focus.line, lastStop(lines[u.sel.focus.line].text), lines)
	case keyPageUp:
		u.moveVisualPage(-u.visualPageStep(), lines)
	case keyPageDown:
		u.moveVisualPage(u.visualPageStep(), lines)
	case keyWheelUp:
		u.moveVisualPage(-wheelScrollStep, lines)
	case keyWheelDown:
		u.moveVisualPage(wheelScrollStep, lines)
	case keyCtrl:
		if ev.r == 'c' {
			u.cancelVisualSelection()
		}
	case keyRune:
		switch ev.r {
		case 'h':
			u.moveVisualHorizontal(-1, lines)
		case 'l':
			u.moveVisualHorizontal(1, lines)
		case 'k':
			u.moveVisualVertical(-1, lines)
		case 'j':
			u.moveVisualVertical(1, lines)
		case '0':
			u.selGoalX = -1
			u.setVisualFocus(u.sel.focus.line, 0, lines)
		case '$':
			u.selGoalX = -1
			u.setVisualFocus(u.sel.focus.line, lastStop(lines[u.sel.focus.line].text), lines)
		case 'g':
			u.selGoalX = -1
			u.setVisualFocus(0, 0, lines)
		case 'G':
			u.selGoalX = -1
			u.setVisualFocus(total-1, 0, lines)
		case 'y':
			return u.confirmVisualSelection(lines)
		case 'v':
			u.clearSelectionState()
			u.flash = ""
		}
	}
	return cliEffect{}
}
