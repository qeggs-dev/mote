package clientcli

import (
	"fmt"
	"strings"
)

// renderToolEntry renders one dynamic tool block at the given terminal width.
// The collapsed form is a single summary line carrying only the number, tool
// name and description. Expanded form adds the full description, arguments and
// result (result capped at maxToolResultRunes). Nothing here auto-expands.
func renderToolEntry(e *toolEntry, width int) []renderedLog {
	if width < 1 {
		width = 1
	}
	out := []renderedLog{{text: truncateDisplay(toolEntryHeader(e), width), kind: logTool}}
	if !e.Expanded {
		return out
	}

	out = append(out, renderedLog{text: truncateDisplay("  描述:", width), kind: logMeta})
	fullDesc := strings.TrimSpace(e.Description)
	if fullDesc == "" {
		out = appendToolWrapped(out, "    ", "    ", toolNoDescription, logMeta, width)
	} else {
		out = appendToolWrapped(out, "    ", "    ", e.Description, logPlain, width)
	}

	out = append(out, renderedLog{text: truncateDisplay("  参数:", width), kind: logMeta})
	switch {
	case !e.HasCall:
		out = appendToolWrapped(out, "    ", "    ", "（未找到对应的 tool call）", logMeta, width)
	case !e.HasArgs || strings.TrimSpace(e.Args) == "":
		out = appendToolWrapped(out, "    ", "    ", "（无参数）", logMeta, width)
	default:
		out = appendToolWrapped(out, "    ", "    ", e.Args, logPlain, width)
	}

	out = append(out, renderedLog{text: truncateDisplay("  结果:", width), kind: logMeta})
	switch {
	case !e.HasResult:
		out = appendToolWrapped(out, "    ", "    ", "（未返回结果）", logMeta, width)
	case e.Result == "":
		out = appendToolWrapped(out, "    ", "    ", "（空结果）", logMeta, width)
	default:
		text := e.Result
		if rs := []rune(text); len(rs) > maxToolResultRunes {
			text = string(rs[:maxToolResultRunes]) + fmt.Sprintf("\n…（结果已截断：共 %d 字符，仅显示前 %d 字符）", len(rs), maxToolResultRunes)
		}
		out = appendToolWrapped(out, "    ", "    ", text, logPlain, width)
	}
	return out
}

// appendToolWrapped appends a block of arbitrary text underneath a tool
// section label. Every source line is wrapped to fit width after its 4-column
// indent and control bytes are neutralised; continuation rows keep the indent.
func appendToolWrapped(out []renderedLog, firstPrefix, contPrefix, text string, kind logKind, width int) []renderedLog {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, rawLine := range strings.Split(text, "\n") {
		clean := sanitizeDisplayLine(rawLine)
		for i, chunk := range wrapDisplay(clean, maxInt(1, width-displayWidth(firstPrefix))) {
			prefix := contPrefix
			if i == 0 {
				prefix = firstPrefix
			}
			if displayWidth(prefix) > width {
				prefix = ""
			}
			out = append(out, renderedLog{text: prefix + chunk, kind: kind})
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
