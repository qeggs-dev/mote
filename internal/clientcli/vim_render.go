package clientcli

import (
	"fmt"
	"strings"
)

const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[2m"
	ansiRed     = "\x1b[31m"
	ansiCyan    = "\x1b[36m"
	ansiYellow  = "\x1b[33m"
	ansiMagenta = "\x1b[35m"
)

func ansi(code, s string) string {
	if code == "" || s == "" {
		return s
	}
	return code + s + ansiReset
}

func padRightDisplay(s string, width int) string {
	d := displayWidth(s)
	if d >= width {
		return truncateDisplay(s, width)
	}
	return s + strings.Repeat(" ", width-d)
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (u *vimUI) spinnerFrame() string {
	if len(spinnerFrames) == 0 {
		return "*"
	}
	if u.spin < 0 {
		return spinnerFrames[0]
	}
	return spinnerFrames[u.spin%len(spinnerFrames)]
}

func formatElapsed(d interface{ Seconds() float64 }) string {
	secs := d.Seconds()
	if secs < 0 {
		secs = 0
	}
	if secs < 10 {
		return fmt.Sprintf("%.1fs", secs)
	}
	return fmt.Sprintf("%.0fs", secs)
}

func (u *vimUI) isCommandDraft() bool {
	if u.colon {
		return true
	}
	t := strings.TrimLeft(u.buf.String(), " \t\n")
	return strings.HasPrefix(t, "/")
}

// activeBuffer is the text currently shown in the bottom input box: the colon
// command line while it is open, otherwise the normal chat draft.
func (u *vimUI) activeBuffer() *editBuffer {
	if u.colon {
		return &u.cmd
	}
	return &u.buf
}

// frameLayout describes the vertical split of the screen:
//
//	logRows transcript/shortcut rows
//	sugVisible "/" completion rows
//	1 top rule
//	inputVisible input rows
//	1 bottom rule
//	1 status line
type frameLayout struct {
	width, height int
	contentWidth  int
	rows          []promptRow
	cursorRow     int
	inputFirst    int
	inputVisible  int
	sugVisible    int
	topRuleRow    int
	inputStartRow int
	bottomRuleRow int
	statusRow     int
	logRows       int

	approvalDetail []string
	approvalPrompt []string
	approvalNote   []string
	// quoteLines are the pending-quote preview rows shown above the prompt
	// (empty when no quote is pending or a modal replaces the composer).
	quoteLines []string
}

func (u *vimUI) layout() frameLayout {
	w := u.width
	if w < 1 {
		w = 1
	}
	h := u.height
	if h < 6 {
		h = 6
	}
	cw := w - 2
	if cw < 1 {
		cw = 1
	}
	approvalMode := u.approval != nil
	var rows []promptRow
	var cur int
	if approvalMode {
		rows = promptRows(&u.approvalBuf, cw)
		cur = rowIndexForPos(rows, u.approvalBuf.pos)
	} else {
		buf := u.activeBuffer()
		rows = promptRows(buf, cw)
		cur = rowIndexForPos(rows, buf.pos)
	}

	sug := 0
	if !approvalMode && !u.showHelp && !u.colon && u.sessionChooser == nil && u.linkChooser == nil {
		matches := len(u.suggestionMatches())
		maxSug := h/2 - 1
		if maxSug > len(slashCommands) {
			maxSug = len(slashCommands)
		}
		if maxSug < 0 {
			maxSug = 0
		}
		if matches < maxSug {
			sug = matches
		} else {
			sug = maxSug
		}
	}

	avail := h - 3
	if avail < 2 {
		avail = 2
	}
	if sug > avail-2 {
		sug = avail - 2
	}
	if sug < 0 {
		sug = 0
	}
	avail -= sug

	maxInput := h / 3
	if maxInput > 8 {
		maxInput = 8
	}
	if maxInput < 1 {
		maxInput = 1
	}
	var detail, prompt, note []string
	before := 0
	if approvalMode {
		// The approval card replaces the prompt and takes most of the screen,
		// while leaving at least one transcript row and the fixed chrome.
		maxInput = h - 4
		if maxInput < 4 {
			maxInput = 4
		}
		if maxInput > avail-1 {
			maxInput = avail - 1
		}
		if maxInput < 1 {
			maxInput = 1
		}
		detail = u.approvalDetailLines(cw)
		prompt = wrapDisplay(u.t("approval.inputPrompt"), cw)
		if u.approvalNote != "" {
			note = wrapDisplay(u.approvalNote, cw)
		}
		// Keep at least the typed answer row visible on tiny terminals.
		for len(prompt)+len(note)+len(rows) > maxInput && len(prompt) > 0 {
			prompt = prompt[:len(prompt)-1]
		}
		for len(prompt)+len(note)+len(rows) > maxInput && len(note) > 0 {
			note = note[:len(note)-1]
		}
		budget := maxInput - len(prompt) - len(note) - len(rows)
		if budget < 0 {
			budget = 0
		}
		if len(detail) > budget {
			detail = detail[:budget]
		}
		before = len(detail) + len(prompt) + len(note)
	} else if maxInput > avail-1 {
		maxInput = avail - 1
	}
	if maxInput < 1 {
		maxInput = 1
	}
	// The pending quote preview lives in the input area with the prompt. It
	// gets at most a quarter-screen worth of rows (and always leaves one row
	// for the prompt); help, the chooser and approval cards hide it so their
	// layout is untouched, while the quote itself stays pending.
	var quoteLines []string
	if !approvalMode && !u.showHelp && u.sessionChooser == nil && u.linkChooser == nil && u.pendingQuote != "" {
		all := u.quotePreviewRows(cw)
		budget := maxInput - 1
		if budget > 4 {
			budget = 4
		}
		if budget > 0 && len(all) > 0 {
			if len(all) > budget {
				shown := append([]string(nil), all[:budget]...)
				if budget > 1 {
					shown[budget-1] = truncateDisplay(shown[budget-1], cw-1) + "…"
				}
				quoteLines = shown
			} else {
				quoteLines = all
			}
		}
	}
	iv := len(rows) + before + len(quoteLines)
	if iv > maxInput {
		iv = maxInput
	}
	if iv < 1 {
		iv = 1
	}
	logRows := avail - iv
	if logRows < 0 {
		logRows = 0
	}
	first := 0
	if !approvalMode {
		promptVisible := iv - len(quoteLines)
		if promptVisible < 0 {
			promptVisible = 0
		}
		if promptVisible < len(rows) {
			if cur >= promptVisible {
				first = cur - promptVisible + 1
			}
			if max := len(rows) - promptVisible; first > max {
				first = max
			}
			if first < 0 {
				first = 0
			}
		}
	}
	topRule := logRows + sug
	inputStart := topRule + 1
	bottomRule := inputStart + iv
	status := bottomRule + 1
	return frameLayout{
		width: w, height: h, contentWidth: cw, rows: rows, cursorRow: cur,
		inputFirst: first, inputVisible: iv, sugVisible: sug,
		topRuleRow: topRule, inputStartRow: inputStart, bottomRuleRow: bottomRule,
		statusRow: status, logRows: logRows,
		approvalDetail: detail, approvalPrompt: prompt, approvalNote: note,
		quoteLines: quoteLines,
	}
}

// innerWidth leaves the last terminal column unused so a full-width line plus a
// trailing EL (erase-to-end) can never erase its last character.
func innerWidth(w int) int {
	if w > 1 {
		return w - 1
	}
	return w
}

func styleLogLine(l renderedLog) string {
	if l.styled != "" {
		return l.styled
	}
	switch l.kind {
	case logUser:
		return ansi(ansiBold, l.text)
	case logError:
		return ansi(ansiRed, l.text)
	case logMeta:
		return ansi(ansiDim, l.text)
	case logTool:
		return ansi(ansiCyan, l.text)
	default:
		return l.text
	}
}

func (u *vimUI) approvalDetailLines(width int) []string {
	p := u.approval
	if p == nil {
		return nil
	}
	var out []string
	for _, line := range approvalPromptLinesLang(u.lang, p) {
		out = append(out, wrapDisplay(line, width)...)
	}
	return out
}

// frameContent renders the current UI state into exactly h terminal rows and
// the cursor state in effect at the end of the frame. It is the shared source
// of truth for the full renderFrame and for the incremental frameWriter.
func (u *vimUI) frameContent() ([]string, frameCursor) {
	w := u.width
	if w < 1 {
		w = 1
	}
	h := u.height
	if h < 6 {
		h = 6
	}
	lay := u.layout()
	inner := innerWidth(w)
	buf := u.activeBuffer()
	lines := make([]string, 0, h)

	if u.sessionChooser != nil {
		lines = append(lines, u.renderChosLines(lay, inner)...)
	} else if u.linkChooser != nil {
		lines = append(lines, u.renderLinkChooserLines(lay, inner)...)
	} else if u.showHelp {
		all := buildHelpLinesLang(u.lang, inner)
		maxScroll := len(all) - lay.logRows
		if maxScroll < 0 {
			maxScroll = 0
		}
		if u.helpScroll > maxScroll {
			u.helpScroll = maxScroll
		}
		if u.helpScroll < 0 {
			u.helpScroll = 0
		}
		start := u.helpScroll
		end := start + lay.logRows
		if end > len(all) {
			end = len(all)
		}
		if end > start {
			u.helpHint = u.t("help.hintRange", start+1, end, len(all))
		} else {
			u.helpHint = u.t("help.hintScroll")
		}
		for i := start; i < end; i++ {
			lines = append(lines, all[i].styled)
		}
		for len(lines) < lay.logRows {
			lines = append(lines, "")
		}
	} else {
		logLines := u.log.renderLines(inner)
		if u.live.active {
			logLines = append(logLines, u.renderLiveLines(inner)...)
		}
		total := len(logLines)
		maxS := total - lay.logRows
		if maxS < 0 {
			maxS = 0
		}
		if u.scroll > maxS {
			u.scroll = maxS
		}
		if u.scroll < 0 {
			u.scroll = 0
		}
		selLo, selHi := -1, -2
		if u.hasSel {
			if u.selectionMatches(logLines) {
				lo, hi := selectionEndpoints(u.sel)
				selLo, selHi = lo.line, hi.line
			} else {
				u.dropStaleSelection()
			}
		}
		start := total - lay.logRows - u.scroll
		if start < 0 {
			start = 0
		}
		end := start + lay.logRows
		if end > total {
			end = total
		}
		for i := start; i < end; i++ {
			styled := styleLogLine(logLines[i])
			if i >= selLo && i <= selHi {
				styled = u.selectionStyledLine(styled, logLines[i].text, i)
			}
			lines = append(lines, styled)
		}
		for len(lines) < lay.logRows {
			lines = append(lines, "")
		}
	}

	if lay.sugVisible > 0 {
		matches := u.suggestionMatches()
		capacity := lay.sugVisible
		offset := u.suggestionOffset(len(matches), capacity)
		shown := len(matches) - offset
		if shown > capacity {
			shown = capacity
		}
		moreBelow := offset+shown < len(matches)
		if moreBelow {
			if shown > 1 {
				// The last reserved row carries the "more" hint, as before.
				shown--
			} else {
				shown = 0
			}
		}
		for i := 0; i < shown; i++ {
			c := matches[offset+i]
			avail := inner - 2 - 10 - 1
			if avail < 0 {
				avail = 0
			}
			summary := truncateDisplay(c.summary, avail)
			lines = append(lines, "  "+ansi(ansiBold+ansiCyan, padRightDisplay(c.name, 10))+" "+ansi(ansiDim, summary))
		}
		if moreBelow {
			remaining := len(matches) - (offset + shown)
			msg := u.t("suggest.more", remaining)
			lines = append(lines, ansi(ansiDim, truncateDisplay(msg, inner)))
		}
	}

	// top rule
	lines = append(lines, ansi(ansiDim, strings.Repeat("─", inner)))

	if u.approval != nil {
		startLen := len(lines)
		appendIn := func(s string) bool {
			if len(lines)-startLen >= lay.inputVisible {
				return false
			}
			lines = append(lines, s)
			return true
		}
		for _, dl := range lay.approvalDetail {
			if !appendIn(ansi(ansiBold, dl)) {
				break
			}
		}
		for _, pl := range lay.approvalPrompt {
			if !appendIn(ansi(ansiYellow, pl)) {
				break
			}
		}
		for _, nl := range lay.approvalNote {
			if !appendIn(ansi(ansiYellow, nl)) {
				break
			}
		}
		for ri := 0; len(lines)-startLen < lay.inputVisible && ri < len(lay.rows); ri++ {
			row := lay.rows[ri]
			prefixStyled := "     "
			if ri == 0 {
				prefixStyled = ansi(ansiBold+ansiYellow, u.t("approval.promptPrefix")) + " "
			}
			raw := sanitizeDisplayLine(string(u.approvalBuf.text[row.start:row.end]))
			if !appendIn(prefixStyled + raw) {
				break
			}
		}
		for len(lines)-startLen < lay.inputVisible {
			lines = append(lines, "")
		}
	} else {
		empty := len(buf.text) == 0
		placeholder := ""
		switch {
		case u.sessionChooser != nil || u.linkChooser != nil:
			// The picker owns input; do not show the normal typing hint under it.
			placeholder = ""
		case u.busy:
			placeholder = u.t("placeholder.busy")
		case u.colon:
			placeholder = u.t("placeholder.colon")
		case u.mode == modeNormal:
			placeholder = u.t("placeholder.normal")
		default:
			placeholder = u.t("placeholder.insert")
		}
		for qi, ql := range lay.quoteLines {
			style := ansi(ansiYellow, ql)
			if qi > 0 {
				style = ansi(ansiDim, ql)
			}
			lines = append(lines, style)
		}
		promptVisible := lay.inputVisible - len(lay.quoteLines)
		for i := 0; i < promptVisible; i++ {
			ri := lay.inputFirst + i
			if ri >= len(lay.rows) {
				lines = append(lines, "")
				continue
			}
			row := lay.rows[ri]
			prefix := "  "
			prefixStyled := prefix
			switch {
			case row.start == 0 && u.colon:
				prefix = ": "
				prefixStyled = ansi(ansiBold+ansiYellow, ":") + " "
			case row.start == 0:
				prefix = "❯ "
				prefixStyled = ansi(ansiBold+ansiCyan, "❯") + " "
			case i == 0 && lay.inputFirst > 0:
				prefix = "↥ "
				prefixStyled = ansi(ansiDim, "↥") + " "
			}
			if empty {
				if i == 0 {
					phWidth := inner - 2
					if phWidth < 0 {
						phWidth = 0
					}
					lines = append(lines, prefixStyled+ansi(ansiDim, truncateDisplay(placeholder, phWidth)))
				} else {
					lines = append(lines, "")
				}
				continue
			}
			raw := sanitizeDisplayLine(string(buf.text[row.start:row.end]))
			lines = append(lines, prefixStyled+raw)
		}
	}

	// bottom rule
	lines = append(lines, ansi(ansiDim, strings.Repeat("─", inner)))
	lines = append(lines, u.statusLine(inner))

	for len(lines) < h {
		lines = append(lines, "")
	}
	if len(lines) > h {
		lines = lines[:h]
	}

	curRowView := lay.cursorRow - lay.inputFirst
	if curRowView < 0 {
		curRowView = 0
	}
	if curRowView >= lay.inputVisible {
		curRowView = lay.inputVisible - 1
	}
	rowOnScreen := lay.inputStartRow + len(lay.quoteLines) + curRowView
	colOnScreen := 2 + cursorX(buf, lay.rows, lay.cursorRow)
	if u.approval != nil {
		rowOnScreen += len(lay.approvalDetail) + len(lay.approvalPrompt) + len(lay.approvalNote)
		colOnScreen = displayWidth(u.t("approval.promptPrefix")+" ") + cursorX(&u.approvalBuf, lay.rows, lay.cursorRow)
	}

	cur := frameCursor{
		row:    rowOnScreen,
		col:    colOnScreen,
		hidden: (u.busy && u.approval == nil) || u.showHelp || u.sessionChooser != nil || u.linkChooser != nil || u.visual,
	}
	return lines, cur
}

// renderFrame paints every row from the top-left and positions the cursor at
// the end. It never emits a trailing newline on the last row, so it cannot
// scroll the screen by accident. Tests and full redraws use it directly; the
// interactive loop uses frameWriter for row-level incremental output.
func (u *vimUI) renderFrame() string {
	lines, cur := u.frameContent()
	return assembleFullFrame(lines, cur)
}

func (u *vimUI) statusLine(w int) string {
	if w < 1 {
		return ""
	}
	if u.sessionChooser != nil {
		return u.chosStatusLine(w)
	}
	if u.linkChooser != nil {
		return u.linkStatusLine(w)
	}
	if u.approval != nil {
		return u.approvalStatusLine(w)
	}
	badge := "● " + u.mode.badge(u.lang)
	badgeColor := "[1;36m"
	if u.mode == modeNormal {
		badgeColor = "[1;35m"
	}
	if u.visual {
		badge = "● " + u.t("badge.visual")
		badgeColor = "[1;33m"
	}
	route := "CHAT"
	routeColor := ansiCyan
	if u.isCommandDraft() {
		route = "COMMAND"
		routeColor = ansiYellow
	}
	leftPlain := badge + " › " + route
	if displayWidth(leftPlain)+2+3 > w {
		return ansi(badgeColor, truncateDisplay(badge, w))
	}
	leftStyled := ansi(badgeColor, badge) + ansi(ansiDim, " › ") + ansi(routeColor, route)

	buf := u.activeBuffer()
	line, total := buf.lineNumber()
	col := buf.col()
	rights := []string{
		fmt.Sprintf("Ln %d/%d · Col %d", line, total, col),
		fmt.Sprintf("Ln %d/%d", line, total),
		fmt.Sprintf("%d:%d", line, col),
	}

	var candidates []string
	hintColor := ansiDim
	switch {
	case u.visual:
		candidates = []string{
			u.t("hint.select1"),
			u.t("hint.select2"),
			u.t("hint.select3"),
			u.t("hint.selectTiny"),
		}
		hintColor = ansiYellow
	case u.showHelp:
		candidates = []string{u.helpHint, u.t("help.scrollMore"), u.t("help.scrollShort"), u.t("help.scrollTiny")}
	case u.busy:
		candidates = []string{u.t("status.thinking", u.spinnerFrame(), formatElapsed(u.elapsed()), u.t("hint.interrupt"))}
		hintColor = ansiCyan
	case u.flash != "":
		candidates = []string{u.flash}
		hintColor = ansiYellow
	case u.pendingQuote != "":
		candidates = []string{
			u.t("hint.quote1"),
			u.t("hint.quote2"),
			u.t("hint.quote3"),
		}
		hintColor = ansiYellow
	case u.scroll > 0:
		candidates = []string{
			u.t("status.scrollBack", u.scroll),
			u.t("status.scrolledBack"),
		}
	case u.colon:
		candidates = []string{
			u.t("hint.colon1"),
			u.t("hint.colon2"),
			u.t("hint.colon3"),
		}
	case u.mode == modeInsert && u.isCommandDraft():
		candidates = []string{
			u.t("hint.insertSlash1"),
			u.t("hint.insertSlash2"),
			u.t("hint.insertSlash3"),
		}
	case u.mode == modeInsert:
		candidates = []string{
			u.t("hint.insert1"),
			u.t("hint.insert2"),
			u.t("hint.insert3"),
			u.t("hint.insert4"),
		}
	default:
		candidates = []string{
			u.t("hint.normal1"),
			u.t("hint.normal2"),
			u.t("hint.normal3"),
			u.t("hint.normal4"),
		}
	}

	right := rights[len(rights)-1]
	hint := ""
	chosen := false
	for _, r := range rights {
		avail := w - displayWidth(leftPlain) - 2 - displayWidth(r) - 1
		if avail < 1 {
			continue
		}
		for _, cand := range candidates {
			if displayWidth(cand) <= avail {
				right, hint, chosen = r, cand, true
				break
			}
		}
		if chosen {
			break
		}
	}
	if !chosen {
		avail := w - displayWidth(leftPlain) - 2 - displayWidth(right) - 1
		if avail > 0 && len(candidates) > 0 {
			hint = truncateDisplay(candidates[0], avail)
		}
	}

	gap := w - displayWidth(leftPlain) - 2 - displayWidth(hint) - displayWidth(right)
	if gap < 0 {
		gap = 0
	}
	return leftStyled + "  " + ansi(hintColor, hint) + strings.Repeat(" ", gap) + ansi(ansiDim, right)
}

// approvalStatusLine clearly labels the approval input mode in the status row.
func (u *vimUI) approvalStatusLine(w int) string {
	badge := u.t("approval.badge")
	badgeColor := ansiBold + ansiYellow
	right := u.t("approve.rejectHint")
	if u.approvalBusy {
		right = u.t("approval.submitting")
	}
	if displayWidth(badge)+2+displayWidth(right) > w {
		return ansi(badgeColor, truncateDisplay(badge, w))
	}
	avail := w - displayWidth(badge) - 2 - displayWidth(right)
	hint := ""
	if avail > 0 {
		candidates := []string{u.t("approval.hintWaiting"), u.t("approval.hintSubmitEsc"), u.t("approval.hintSubmit")}
		for _, c := range candidates {
			if displayWidth(c) <= avail {
				hint = c
				break
			}
		}
		if hint == "" {
			hint = truncateDisplay(candidates[0], avail)
		}
	}
	gap := w - displayWidth(badge) - 2 - displayWidth(hint) - displayWidth(right)
	if gap < 0 {
		gap = 0
	}
	return ansi(badgeColor, badge) + "  " + ansi(ansiDim, hint) + strings.Repeat(" ", gap) + ansi(ansiDim, right)
}
