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
	if !approvalMode && !u.showHelp && !u.colon {
		matches := len(slashMatches(u.buf.String()))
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
		prompt = wrapDisplay(approvalInputPrompt, cw)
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
	iv := len(rows) + before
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
	if !approvalMode && iv < len(rows) {
		if cur >= iv {
			first = cur - iv + 1
		}
		if max := len(rows) - iv; first > max {
			first = max
		}
		if first < 0 {
			first = 0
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

var helpRawLines = []string{
	`快捷键 Shortcuts（按任意键关闭）`,
	` Enter 发送 · Shift+Enter/Ctrl+J/\ + Enter 换行 · Tab 补全 / 命令`,
	` ↑/↓ 多行移动/历史 · Ctrl+P/N 历史 · PgUp/PgDn 滚动 · ? 帮助`,
	` Esc 进 NORMAL/中断 · Ctrl+C 清空再按退出/中断 · Ctrl+D 删字符/两次退出`,
	` Ctrl+A/E 行首尾 · Ctrl+K/U/W 删除 · Ctrl+Y 粘贴 · Ctrl+S 暂存 · Ctrl+←/→ 词移动`,
	``,
	`NORMAL 模态（Esc 进入，i/a 返回 INSERT）`,
	` h j k l 移动 · 0 ^ $ 行首尾 · w b e 词 · gg/G 首末行 · x X D dd 删除`,
	` i a I A o O 插入 · C S cc s 修改 · r 替换 · yy p P 复制粘贴 · u 撤销`,
	` / 插入斜杠进入 INSERT · Enter 发送 · Ctrl+J/Shift+Enter 换行`,
	``,
	`NORMAL 命令：按 : 进入命令输入（Enter 执行 · Esc 取消 · ↑/↓ 历史）`,
	` :sessions :new [title] :use ID :history :export [file] :config :status :version`,
	` :help :quit :tools :expand <N|all> :collapse <N|all> :toggle <N|all>`,
	` 工具条目默认显示 [编号] 工具名 · description；用 :expand 展开参数/结果`,
	` 以 / 开头 = 斜杠命令（Tab 补全），其他文本发给 Agent · 更多见 docs/cli.md`,
	` 审批待处理时输入框变为审批输入：输入 y/yes 或 n/no（不分大小写）· Enter 提交 · Esc/Ctrl+C 取消本轮`,
}

const approvalInputPrompt = "审批模式 · 输入 y/yes 批准 或 n/no 拒绝（不分大小写）· Enter 提交 · Esc/Ctrl+C 取消本轮"

func (u *vimUI) approvalDetailLines(width int) []string {
	p := u.approval
	if p == nil {
		return nil
	}
	var out []string
	for _, line := range approvalPromptLines(p) {
		out = append(out, wrapDisplay(line, width)...)
	}
	return out
}

func (u *vimUI) helpDisplayLines(width int) []string {
	var out []string
	for _, raw := range helpRawLines {
		out = append(out, wrapDisplay(raw, width)...)
	}
	return out
}

// renderFrame paints every row from the top-left and positions the cursor at
// the end. It never emits a trailing newline on the last row, so it cannot
// scroll the screen by accident.
func (u *vimUI) renderFrame() string {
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

	if u.showHelp {
		help := u.helpDisplayLines(inner)
		if len(help) > lay.logRows {
			if lay.logRows > 0 {
				help = append([]string(nil), help[:lay.logRows]...)
				help[lay.logRows-1] = "… 其余键位见 docs/cli.md"
			} else {
				help = nil
			}
		}
		for i := 0; i < lay.logRows; i++ {
			switch {
			case i < len(help) && i == 0:
				lines = append(lines, ansi(ansiBold+ansiCyan, help[i]))
			case i < len(help):
				lines = append(lines, help[i])
			default:
				lines = append(lines, "")
			}
		}
	} else {
		logLines := u.log.renderLines(inner)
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
		start := total - lay.logRows - u.scroll
		if start < 0 {
			start = 0
		}
		end := start + lay.logRows
		if end > total {
			end = total
		}
		for i := start; i < end; i++ {
			lines = append(lines, styleLogLine(logLines[i]))
		}
		for len(lines) < lay.logRows {
			lines = append(lines, "")
		}
	}

	if lay.sugVisible > 0 {
		matches := slashMatches(buf.String())
		shown := lay.sugVisible
		if shown > len(matches) {
			shown = len(matches)
		}
		for i := 0; i < shown; i++ {
			if i == shown-1 && len(matches) > shown {
				msg := fmt.Sprintf("  … 还有 %d 个 · 继续输入筛选 / Tab 补全", len(matches)-(shown-1))
				lines = append(lines, ansi(ansiDim, truncateDisplay(msg, inner)))
				continue
			}
			c := matches[i]
			avail := inner - 2 - 10 - 1
			if avail < 0 {
				avail = 0
			}
			summary := truncateDisplay(c.summary, avail)
			lines = append(lines, "  "+ansi(ansiBold+ansiCyan, padRightDisplay(c.name, 10))+" "+ansi(ansiDim, summary))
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
				prefixStyled = ansi(ansiBold+ansiYellow, "审批>") + " "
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
		case u.busy:
			placeholder = "等待回复中…（Esc 或 Ctrl+C 中断）"
		case u.colon:
			placeholder = "输入 : 命令 · help sessions new use history export tools… · Enter 执行 · Esc 取消"
		case u.mode == modeNormal:
			placeholder = "NORMAL：按 i 或 a 回到 INSERT · : 命令 · ? 查看快捷键"
		default:
			placeholder = "输入消息，或 / 使用命令 · Enter 发送 · Esc NORMAL · ? for shortcuts"
		}
		for i := 0; i < lay.inputVisible; i++ {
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
	rowOnScreen := lay.inputStartRow + curRowView
	colOnScreen := 2 + cursorX(buf, lay.rows, lay.cursorRow)
	if u.approval != nil {
		rowOnScreen += len(lay.approvalDetail) + len(lay.approvalPrompt) + len(lay.approvalNote)
		colOnScreen = displayWidth("审批> ") + cursorX(&u.approvalBuf, lay.rows, lay.cursorRow)
	}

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
	if (u.busy && u.approval == nil) || u.showHelp {
		b.WriteString("\x1b[?25l")
	} else {
		fmt.Fprintf(&b, "\x1b[%d;%dH\x1b[?25h", rowOnScreen+1, colOnScreen+1)
	}
	return b.String()
}

func (u *vimUI) statusLine(w int) string {
	if w < 1 {
		return ""
	}
	if u.approval != nil {
		return u.approvalStatusLine(w)
	}
	badge := "● " + u.mode.badge()
	badgeColor := "[1;36m"
	if u.mode == modeNormal {
		badgeColor = "[1;35m"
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
	case u.showHelp:
		candidates = []string{"任意键关闭快捷键面板"}
	case u.busy:
		candidates = []string{fmt.Sprintf("%s Thinking… %s · %s", u.spinnerFrame(), formatElapsed(u.elapsed()), busyHint)}
		hintColor = ansiCyan
	case u.flash != "":
		candidates = []string{u.flash}
		hintColor = ansiYellow
	case u.scroll > 0:
		candidates = []string{
			fmt.Sprintf("↥ 回溯 %d 行 · PgDn 返回最新", u.scroll),
			"↥ 已回溯",
		}
	case u.colon:
		candidates = []string{
			"Enter 执行 : 命令 · Esc 取消 · ↑/↓ 历史 · :help 看命令列表",
			"Enter 执行 · Esc 取消 · ↑/↓ 历史",
			"Enter 执行 · Esc 取消",
		}
	case u.mode == modeInsert && u.isCommandDraft():
		candidates = []string{
			"Enter 执行 / 命令 · Ctrl+J 换行 · Tab 补全 · Esc NORMAL",
			"Enter 执行 · Tab 补全 · Esc NORMAL",
			"Enter 执行",
		}
	case u.mode == modeInsert:
		candidates = []string{
			"Enter 发送 · Ctrl+J 换行 · Esc NORMAL · ? for shortcuts",
			"Enter 发送 · Ctrl+J 换行 · ? for shortcuts",
			"Enter 发送 · Ctrl+J 换行",
			"Enter 发送",
		}
	default:
		candidates = []string{
			"i/a 输入 · Enter 发送 · h/j/k/l 移动 · ? for shortcuts",
			"i/a 输入 · Enter 发送 · ? for shortcuts",
			"i/a 输入 · Enter 发送",
			"i 输入",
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
	badge := "● 审批模式 · APPROVAL"
	badgeColor := ansiBold + ansiYellow
	right := "y/yes 批准 · n/no 拒绝"
	if u.approvalBusy {
		right = "提交审批中…"
	}
	if displayWidth(badge)+2+displayWidth(right) > w {
		return ansi(badgeColor, truncateDisplay(badge, w))
	}
	avail := w - displayWidth(badge) - 2 - displayWidth(right)
	hint := ""
	if avail > 0 {
		candidates := []string{"等待用户决定 · Enter 提交 · Esc/Ctrl+C 取消本轮", "Enter 提交 · Esc 取消", "Enter 提交"}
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
