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
	text     string
	kind     logKind
	tool     *toolEntry // non-nil for folded/expanded interactive tool entries
	markdown string     // non-empty: sanitised Markdown source, rendered on demand
}

// logView is the scrollable transcript: one sanitised logical line per block.
// Lines are wrapped only when rendered, so terminal resizes reflow the text.
type logView struct {
	blocks []logBlock
	// lang localizes tool-entry chrome (labels, truncation notes). Empty falls
	// back to English so a bare logView works in tests.
	lang string

	// rev is bumped on every mutation that can change rendered rows (block
	// append/truncate, tool expand/collapse, language change). renderLines
	// caches the rendered rows for (width, rev) so a streaming frame does not
	// re-parse the immutable committed transcript on every live delta.
	rev         int
	cacheValid  bool
	cacheRev    int
	cacheWidth  int
	cacheRows   []renderedLog
	cacheHits   int
	cacheMisses int
	mdParses    int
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
	l.rev++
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
		case isNewSessionNotice(trimmed):
			kind = logMeta
		case strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "tokens]"):
			kind = logMeta
		}
		l.blocks = append(l.blocks, logBlock{text: sanitizeDisplayLine(line), kind: kind})
	}
	l.rev++
}

// appendMarkdown stores sanitised Markdown source for assistant/model text.
// The source is rendered to SGR-ANSI only at render time (so resizing re-wraps
// correctly), and the stored source never contains raw ESC/control bytes.
func (l *logView) appendMarkdown(text string) {
	source := sanitizeMarkdownSource(text)
	if strings.TrimSpace(source) == "" {
		return
	}
	l.blocks = append(l.blocks, logBlock{markdown: source, kind: logPlain})
	l.rev++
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
	text   string // plain visible text (no ANSI); widths are computed from this
	styled string // optional renderer-generated SGR-ANSI version of text
	kind   logKind
	// links records clickable URL regions in display cells. col is a 0-based
	// cell offset into text and width counts display cells, so a wide rune or
	// wrapped URL can still be hit-tested precisely.
	links []renderedLink
}

// renderedLink is one clickable link region on a rendered transcript row.
type renderedLink struct {
	col   int
	width int
	url   string
}

func (l *logView) renderLines(width int) []renderedLog {
	if width < 1 {
		width = 1
	}
	if l.cacheValid && l.cacheWidth == width && l.cacheRev == l.rev {
		l.cacheHits++
		return l.cacheRows
	}
	l.cacheMisses++
	out := make([]renderedLog, 0, len(l.blocks))
	for _, b := range l.blocks {
		if b.tool != nil {
			out = append(out, renderToolEntryLang(l.lang, b.tool, width)...)
			continue
		}
		if b.markdown != "" {
			l.mdParses++
			out = append(out, renderMarkdown(b.markdown, width)...)
			continue
		}
		for _, line := range wrapDisplay(b.text, width) {
			out = append(out, renderedLog{text: line, kind: b.kind})
		}
	}
	l.cacheRows, l.cacheWidth, l.cacheRev, l.cacheValid = out, width, l.rev, true
	return out
}

// appendToolEntry adds a dynamic tool entry. Its rendered text follows the
// entry's Expanded flag, so :expand/:collapse update it in place.
func (l *logView) appendToolEntry(e *toolEntry) {
	if e == nil {
		return
	}
	l.blocks = append(l.blocks, logBlock{tool: e, kind: logTool})
	l.rev++
}

func (l *logView) clear() {
	l.blocks = nil
	l.rev++
}
