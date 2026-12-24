package clientcli

import "strings"

type helpRowKind int

const (
	helpRowSection helpRowKind = iota
	helpRowItem
	helpRowNote
	helpRowRule
)

type helpEntry struct {
	kind  helpRowKind
	left  string
	right string
}

// helpCatalog is the single source for the interactive "?" overlay. Items use
// short key labels in the left column and readable descriptions on the right.
var helpCatalog = []helpEntry{
	{kind: helpRowSection, left: "输入 · INSERT", right: "直接打字；Enter 发送；以 / 开头执行命令"},
	{kind: helpRowItem, left: "Enter", right: "发送；以 / 开头执行命令"},
	{kind: helpRowItem, left: "Ctrl+J / \\ + Enter", right: "换行（Shift+Enter 需终端支持）"},
	{kind: helpRowItem, left: "Tab", right: "补全 / 命令；重复 Tab 轮换匹配"},
	{kind: helpRowItem, left: "↑ ↓ · Ctrl+P/N", right: "多行移动；首末行翻历史"},
	{kind: helpRowItem, left: "Esc", right: "空闲：进 NORMAL；运行中：中断回复"},
	{kind: helpRowItem, left: "Ctrl+C", right: "有输入：清空；空输入连按两次退出；运行中中断"},
	{kind: helpRowItem, left: "Ctrl+D", right: "删除光标后字符；空输入连按两次退出"},
	{kind: helpRowItem, left: "Ctrl+A/E", right: "行首 / 行尾"},
	{kind: helpRowItem, left: "Ctrl+K/U/W", right: "删到行尾 / 行首 / 前一个词"},
	{kind: helpRowItem, left: "Ctrl+Y · Ctrl+S", right: "粘贴最近删除内容 · 暂存或恢复输入"},
	{kind: helpRowItem, left: "Ctrl+←/→", right: "按词移动"},
	{kind: helpRowItem, left: "PgUp/PgDn · ?", right: "滚动记录 · 开关本帮助"},
	{kind: helpRowRule, left: "", right: ""},
	{kind: helpRowSection, left: "NORMAL 模态", right: "Esc 进入；i 或 a 返回 INSERT"},
	{kind: helpRowItem, left: "i a I A o O", right: "插入：光标前/后、行首/尾、下方/上方新行"},
	{kind: helpRowItem, left: "h j k l · 方向键", right: "移动"},
	{kind: helpRowItem, left: "0 ^ $ · w b e · gg G", right: "行首/非空行首/行尾 · 词移动 · 首末行"},
	{kind: helpRowItem, left: "x X · D · dd", right: "删字符 · 删到行尾 · 删整行"},
	{kind: helpRowItem, left: "yy · p/P · u", right: "复制行 · 下方/上方粘贴 · 撤销"},
	{kind: helpRowItem, left: "C S cc s · r · J", right: "修改 · 替换 · 合并行"},
	{kind: helpRowItem, left: "/", right: "进入 INSERT 并插入斜杠"},
	{kind: helpRowItem, left: ":", right: "打开命令输入（Enter 执行 · Esc 取消 · ↑↓ 历史）"},
	{kind: helpRowRule, left: "", right: ""},
	{kind: helpRowSection, left: "NORMAL 命令", right: "按 : 进入；Enter 执行 · Esc 取消 · ↑↓ 历史"},
	{kind: helpRowNote, left: ":sessions  :new [title]  :use ID  :history  :export [file]", right: ""},
	{kind: helpRowNote, left: ":config  :status  :version  :help  :quit  :tools", right: ""},
	{kind: helpRowNote, left: ":expand <N|all>  :collapse <N|all>  :toggle <N|all>", right: ""},
	{kind: helpRowNote, left: "工具默认只显示描述；用 :expand N 展开参数与结果", right: ""},
	{kind: helpRowRule, left: "", right: ""},
	{kind: helpRowSection, left: "审批", right: "y/yes 批准 · n/no 拒绝（不分大小写）· Enter 提交 · Esc/Ctrl+C 取消"},
	{kind: helpRowNote, left: "完整键位与终端差异：docs/cli.md", right: ""},
}

type helpLine struct {
	plain  string
	styled string
}

const helpHeaderText = "快捷键 Shortcuts  ·  ↑↓ / PgUp PgDn 滚动帮助  ·  Esc/Enter/q 关闭"

// buildHelpLines lays the catalog out for the current terminal width. Keys
// occupy a fixed left column (when there is room), descriptions wrap with a
// hanging indent, and section headers/rules separate the groups visually.
func buildHelpLines(width int) []helpLine {
	if width < 1 {
		width = 1
	}
	keyWidth := 0
	for _, e := range helpCatalog {
		if e.kind == helpRowItem {
			if w := displayWidth(e.left); w > keyWidth {
				keyWidth = w
			}
		}
	}
	if keyWidth > 26 {
		keyWidth = 26
	}
	// On narrow terminals use one column instead of squeezing descriptions.
	if width < 58 || keyWidth == 0 {
		keyWidth = 0
	}

	var out []helpLine
	header := helpHeaderText
	if displayWidth(header) > width {
		header = truncateDisplay(helpHeaderText, width)
	}
	out = append(out, helpLine{plain: header, styled: ansi(ansiBold+ansiCyan, header)})
	out = append(out, helpLine{plain: strings.Repeat("─", width), styled: ansi(ansiDim, strings.Repeat("─", width))})

	for _, e := range helpCatalog {
		switch e.kind {
		case helpRowSection:
			body := e.left
			if e.right != "" {
				body += "  ·  " + e.right
			}
			bodyWidth := width - 2
			if bodyWidth < 1 {
				bodyWidth = 1
			}
			for i, line := range wrapDisplay(body, bodyWidth) {
				if i == 0 {
					line = "▸ " + line
				} else {
					line = "  " + line
				}
				out = append(out, helpLine{plain: line, styled: ansi(ansiBold+ansiCyan, line)})
			}
		case helpRowRule:
			out = append(out, helpLine{plain: strings.Repeat("─", width), styled: ansi(ansiDim, strings.Repeat("─", width))})
		case helpRowNote:
			for _, line := range wrapDisplay("  "+e.left, width) {
				out = append(out, helpLine{plain: line, styled: ansi(ansiDim, line)})
			}
		case helpRowItem:
			if keyWidth == 0 {
				one := "  " + e.left + " — " + e.right
				for _, line := range wrapDisplay(one, width) {
					out = append(out, helpLine{plain: line, styled: line})
				}
				continue
			}
			descWidth := width - 2 - keyWidth - 2
			if descWidth < 12 {
				descWidth = 12
			}
			descLines := wrapDisplay(e.right, descWidth)
			key := padRightDisplay(e.left, keyWidth)
			for i, d := range descLines {
				if i == 0 {
					out = append(out, helpLine{
						plain:  "  " + key + "  " + d,
						styled: "  " + ansi(ansiBold+ansiYellow, key) + "  " + d,
					})
				} else {
					line := "  " + strings.Repeat(" ", keyWidth) + "  " + d
					out = append(out, helpLine{plain: line, styled: line})
				}
			}
		}
	}
	return out
}

func (u *vimUI) helpDisplayLines(width int) []string {
	lines := buildHelpLines(width)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, line.plain)
	}
	return out
}

// handleHelpKey implements scrolling in the open help panel. Scroll keys stay
// inside the panel; other keys close it (matching the "any key closes" habit).
func (u *vimUI) handleHelpKey(ev keyEvent) {
	rows := u.layout().logRows
	total := len(buildHelpLines(innerWidth(u.width)))
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	page := rows - 1
	if page < 1 {
		page = 1
	}
	scroll := u.helpScroll
	closePanel := false
	switch ev.kind {
	case keyPageDown:
		scroll += page
	case keyPageUp:
		scroll -= page
	case keyDown:
		scroll++
	case keyUp:
		scroll--
	case keyHome:
		scroll = 0
	case keyEnd:
		scroll = maxScroll
	case keyRune:
		switch ev.r {
		case 'j':
			scroll++
		case 'k':
			scroll--
		case 'g':
			scroll = 0
		case 'G':
			scroll = maxScroll
		case ' ':
			scroll += page
		case 'q', '?', 'Q':
			closePanel = true
		default:
			closePanel = true
		}
	default:
		closePanel = true
	}
	if closePanel {
		u.showHelp = false
		u.helpScroll = 0
		return
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	u.helpScroll = scroll
}
