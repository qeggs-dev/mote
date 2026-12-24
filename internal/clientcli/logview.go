package clientcli

import "strings"

// logKind classifies one transcript line for colouring.
type logKind int

const (
	logPlain logKind = iota
	logUser
	logError
	logMeta
	logTool
)

type logBlock struct {
	text string
	kind logKind
	tool *toolEntry // non-nil for folded/expanded interactive tool entries
}

// logView is the scrollable transcript: one sanitised logical line per block.
// Lines are wrapped only when rendered, so terminal resizes reflow the text.
type logView struct {
	blocks []logBlock
}

func (l *logView) append(text string, kind logKind) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		l.blocks = append(l.blocks, logBlock{text: sanitizeDisplayLine(line), kind: kind})
	}
}

// appendOutput appends command / assistant / tool output, picking a subtle
// style for tool lines and turn summaries. Untrusted bytes are sanitised.
func (l *logView) appendOutput(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		kind := logPlain
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "→ "), strings.HasPrefix(trimmed, "← "):
			kind = logTool
		case strings.HasPrefix(trimmed, "(new session "):
			kind = logMeta
		case strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "tokens]"):
			kind = logMeta
		}
		l.blocks = append(l.blocks, logBlock{text: sanitizeDisplayLine(line), kind: kind})
	}
}

// appendUser echoes a submitted prompt or command above the answer. Every line
// after the first is indented to line up under the prompt glyph.
func (l *logView) appendUser(text string) {
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	if len(lines) == 0 {
		return
	}
	lines[0] = "❯ " + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = "  " + lines[i]
	}
	l.append(strings.Join(lines, "\n"), logUser)
}

type renderedLog struct {
	text string
	kind logKind
}

func (l *logView) renderLines(width int) []renderedLog {
	if width < 1 {
		width = 1
	}
	out := make([]renderedLog, 0, len(l.blocks))
	for _, b := range l.blocks {
		if b.tool != nil {
			out = append(out, renderToolEntry(b.tool, width)...)
			continue
		}
		for _, line := range wrapDisplay(b.text, width) {
			out = append(out, renderedLog{text: line, kind: b.kind})
		}
	}
	return out
}

// appendToolEntry adds a dynamic tool entry. Its rendered text follows the
// entry's Expanded flag, so :expand/:collapse update it in place.
func (l *logView) appendToolEntry(e *toolEntry) {
	if e == nil {
		return
	}
	l.blocks = append(l.blocks, logBlock{tool: e, kind: logTool})
}

func (l *logView) clear() { l.blocks = nil }
