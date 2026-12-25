package clientcli

import "strings"

// renderToolEntry renders one dynamic tool block at the given terminal width in
// the default (English) language. Callers that know the CLI language use
// renderToolEntryLang.
func renderToolEntry(e *toolEntry, width int) []renderedLog {
	return renderToolEntryLang(DefaultLanguage, e, width)
}

// renderToolEntryLang renders one dynamic tool block at the given terminal
// width. The collapsed form is a single summary line carrying only the number,
// tool name and description. Expanded form adds the full description, arguments
// and result (result capped at maxToolResultRunes). Nothing here auto-expands.
func renderToolEntryLang(lang string, e *toolEntry, width int) []renderedLog {
	if width < 1 {
		width = 1
	}
	tr := func(key string, args ...any) string { return translate(lang, key, args...) }
	out := []renderedLog{{text: truncateDisplay(toolEntryHeader(lang, e), width), kind: logTool}}
	if !e.Expanded {
		return out
	}

	out = append(out, renderedLog{text: truncateDisplay(tr("tool.label.description"), width), kind: logMeta})
	fullDesc := strings.TrimSpace(e.Description)
	if fullDesc == "" {
		out = appendToolWrapped(out, "    ", "    ", tr("tool.noDescription"), logMeta, width)
	} else {
		out = appendToolWrapped(out, "    ", "    ", e.Description, logPlain, width)
	}

	out = append(out, renderedLog{text: truncateDisplay(tr("tool.label.arguments"), width), kind: logMeta})
	switch {
	case !e.HasCall:
		out = appendToolWrapped(out, "    ", "    ", tr("tool.missingCall"), logMeta, width)
	case !e.HasArgs || strings.TrimSpace(e.Args) == "":
		out = appendToolWrapped(out, "    ", "    ", tr("tool.noArguments"), logMeta, width)
	default:
		out = appendToolWrapped(out, "    ", "    ", e.Args, logPlain, width)
	}

	out = append(out, renderedLog{text: truncateDisplay(tr("tool.label.result"), width), kind: logMeta})
	switch {
	case !e.HasResult:
		out = appendToolWrapped(out, "    ", "    ", tr("tool.noResult"), logMeta, width)
	case e.Result == "":
		out = appendToolWrapped(out, "    ", "    ", tr("tool.emptyResult"), logMeta, width)
	default:
		text := e.Result
		if rs := []rune(text); len(rs) > maxToolResultRunes {
			text = string(rs[:maxToolResultRunes]) + tr("tool.truncated", len(rs), maxToolResultRunes)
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
