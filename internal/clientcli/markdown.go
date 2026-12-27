package clientcli

import (
	"os"
	"strconv"
	"strings"
	"unicode"
)

// mdStyle is the SGR attribute set the Markdown renderer emits. It covers the
// practical ANSI character-format set: bold(1), dim(2), italic(3), underline
// (4, optionally 4:2 double / 4:3 curly), slow/rapid blink(5/6), reverse(7),
// conceal(8), strike(9) and overline(53), plus 16-colour, 256-colour and
// TrueColor foreground/background and underline colour. Colour fields are
// suppressed when NO_COLOR is set; structural attributes stay. color is the
// legacy direct SGR parameter (31..36 etc) still used by the old helper parser;
// HTML-derived styles use fg instead.
type mdStyle struct {
	bold           bool
	italic         bool
	underline      bool
	underlineKind  uint8 // 0/1 single (4), 2 double (4:2), 3 curly/wavy (4:3)
	strike         bool
	dim            bool
	blink          bool
	rapidBlink     bool
	reverse        bool
	conceal        bool
	overline       bool
	color          int // legacy 30..37/90..97 parameter; 0 means default foreground
	fg             mdColor
	bg             mdColor
	underlineColor mdColor
	// link is the sanitized URL target for runs inside an anchor/link. It is
	// metadata only: SGR generation ignores it, while rendering records the
	// display-cell regions so Ctrl+click and /openlink can hit-test links even
	// when the visible label is not the URL.
	link string
}

type mdSpan struct {
	text  string
	style mdStyle
}

// mdLine is one Markdown block line before width-aware wrapping. A rule line
// expands to a full-width horizontal separator.
type mdLine struct {
	spans []mdSpan
	rule  bool
}

func markdownColorEnabled() bool { return os.Getenv("NO_COLOR") == "" }

// sanitizeMarkdownSource neutralises raw ESC, C0/C1 controls and expands tabs
// line by line before any Markdown parsing. The renderer only ever adds its own
// SGR sequences after this point.
func sanitizeMarkdownSource(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = sanitizeDisplayLine(line)
	}
	return strings.Join(lines, "\n")
}

// renderMarkdown converts a sanitised Markdown block into ANSI-styled rows.
// Each renderedLog keeps the visible text separately from the styled string so
// all width calculations stay plain-text based and ANSI sequences can never
// affect wrapping, scroll lengths or alignment.
func renderMarkdown(source string, width int) []renderedLog {
	return renderMarkdownWithColor(source, width, markdownColorEnabled())
}

func renderMarkdownWithColor(source string, width int, useColor bool) []renderedLog {
	if width < 1 {
		width = 1
	}
	source = sanitizeMarkdownSource(source)
	// The interactive TUI path is a real pipeline: Markdown -> HTML (goldmark
	// + GFM, Unsafe raw HTML enabled) -> HTML parser/sanitiser -> styled spans
	// -> ANSI renderedLog rows. The raw ANSI/pipe path never calls this.
	rows := renderMarkdownViaHTML(source, width, useColor)
	if len(rows) == 0 {
		rows = append(rows, renderedLog{})
	}
	return rows
}

func headingMarkdownStyle(level int) mdStyle {
	st := mdStyle{bold: true}
	switch level {
	case 1:
		st.underline = true
		st.color = 36
	case 2:
		st.color = 36
	case 3:
		st.color = 35
	}
	return st
}

type markdownFence struct {
	ch byte
	n  int
}

func parseMarkdownFenceOpen(line string) (markdownFence, bool) {
	s := strings.TrimLeft(line, " ")
	if len(s) < 3 {
		return markdownFence{}, false
	}
	c := s[0]
	if c != '`' && c != '~' {
		return markdownFence{}, false
	}
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	if n < 3 {
		return markdownFence{}, false
	}
	if c == '`' && strings.ContainsRune(s[n:], '`') {
		return markdownFence{}, false
	}
	return markdownFence{ch: c, n: n}, true
}

func isMarkdownFenceClose(line string, f markdownFence) bool {
	s := strings.TrimSpace(line)
	n := 0
	for n < len(s) && s[n] == f.ch {
		n++
	}
	return n >= f.n && strings.TrimSpace(s[n:]) == ""
}

func isMarkdownRule(line string) bool {
	s := strings.TrimSpace(line)
	if len(s) < 3 {
		return false
	}
	c := s[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	count := 0
	for _, r := range s {
		if r == ' ' || r == '\t' {
			continue
		}
		if r != rune(c) {
			return false
		}
		count++
	}
	return count >= 3
}

func parseMarkdownHeading(line string) (int, string, bool) {
	s := strings.TrimLeft(line, " ")
	n := 0
	for n < len(s) && s[n] == '#' {
		n++
	}
	if n < 1 || n > 6 {
		return 0, "", false
	}
	if n < len(s) && s[n] != ' ' && s[n] != '\t' {
		return 0, "", false
	}
	return n, strings.TrimSpace(s[n:]), true
}

func parseMarkdownQuote(line string) (int, string, bool) {
	s := strings.TrimLeft(line, " ")
	depth := 0
	for len(s) > 0 && s[0] == '>' {
		depth++
		s = s[1:]
		if len(s) > 0 && s[0] == ' ' {
			s = s[1:]
		}
		s = strings.TrimLeft(s, " ")
	}
	if depth == 0 {
		return 0, "", false
	}
	return depth, strings.TrimSpace(s), true
}

type markdownListItem struct {
	indent int
	marker string
	body   string
}

func parseMarkdownListItem(line string) (markdownListItem, bool) {
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
	}
	rest := line[i:]
	if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && (rest[1] == ' ' || rest[1] == '\t') {
		body := strings.TrimLeft(rest[1:], " \t")
		marker := "• "
		if strings.HasPrefix(body, "[ ] ") {
			marker = "☐ "
			body = body[4:]
		} else if strings.HasPrefix(body, "[x] ") || strings.HasPrefix(body, "[X] ") {
			marker = "☑ "
			body = body[4:]
		}
		return markdownListItem{indent: i, marker: marker, body: body}, true
	}
	j := 0
	for j < len(rest) && j < 9 && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j > 0 && j+1 < len(rest) && (rest[j] == '.' || rest[j] == ')') && (rest[j+1] == ' ' || rest[j+1] == '\t') {
		marker := rest[:j+1] + " "
		body := strings.TrimLeft(rest[j+1:], " \t")
		return markdownListItem{indent: i, marker: marker, body: body}, true
	}
	return markdownListItem{}, false
}

// ---- inline Markdown ----

func parseMarkdownInline(text string, base mdStyle, depth int) []mdSpan {
	return parseMarkdownInlineRunes([]rune(text), base, depth)
}

func isMarkdownEscapable(r rune) bool {
	switch r {
	case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '>', '|', '~', '<':
		return true
	}
	return false
}

func isMarkdownInlineSpecial(r rune) bool {
	switch r {
	case '\\', '`', '*', '_', '[', '!', '<', '~':
		return true
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func addMarkdownSpan(dst *[]mdSpan, text string, st mdStyle) {
	if text == "" {
		return
	}
	if n := len(*dst); n > 0 && (*dst)[n-1].style == st {
		(*dst)[n-1].text += text
		return
	}
	*dst = append(*dst, mdSpan{text: text, style: st})
}

func countMarkdownRun(s []rune, i int, ch rune) int {
	n := 0
	for i+n < len(s) && s[i+n] == ch {
		n++
	}
	return n
}

func findMarkdownCodeClose(s []rune, start, run int) int {
	for j := start; j < len(s); {
		if s[j] != '`' {
			j++
			continue
		}
		r := countMarkdownRun(s, j, '`')
		if r == run {
			return j
		}
		j += r
	}
	return -1
}

func findMarkdownEmphasisClose(s []rune, start int, ch rune, run int) int {
	for j := start; j < len(s); {
		if s[j] == '`' {
			r := countMarkdownRun(s, j, '`')
			if inner := findMarkdownCodeClose(s, j+r, r); inner >= 0 {
				j = inner + r
			} else {
				j += r
			}
			continue
		}
		if s[j] == '\\' {
			j += 2
			continue
		}
		if s[j] == ch {
			r := countMarkdownRun(s, j, ch)
			if r == run {
				prevOK := j > start && !unicode.IsSpace(s[j-1])
				nextOK := true
				if ch == '_' && j+run < len(s) {
					nextOK = !isWordRune(s[j+run])
				}
				if prevOK && nextOK {
					return j
				}
			}
			j += r
			continue
		}
		j++
	}
	return -1
}

func tryMarkdownEmphasis(s []rune, i int, ch rune, base mdStyle, depth int, out *[]mdSpan) (int, bool) {
	run := countMarkdownRun(s, i, ch)
	if run < 1 || run > 3 {
		return 0, false
	}
	if i+run >= len(s) || unicode.IsSpace(s[i+run]) {
		return 0, false
	}
	if ch == '_' && i > 0 && isWordRune(s[i-1]) {
		return 0, false
	}
	close := findMarkdownEmphasisClose(s, i+run, ch, run)
	if close < 0 {
		return 0, false
	}
	st := base
	switch run {
	case 1:
		st.italic = true
	case 2:
		st.bold = true
	case 3:
		st.bold = true
		st.italic = true
	}
	*out = append(*out, parseMarkdownInlineRunes(s[i+run:close], st, depth+1)...)
	return close + run, true
}

func findMarkdownRune(s []rune, from int, target rune) int {
	for i := from; i < len(s); i++ {
		if s[i] == target {
			return i
		}
	}
	return -1
}

// parseMarkdownLinkAt parses [text](url) starting at the '[' index. It returns
// the index of the closing ']' of the text, the URL and the index just after
// the closing ')'.
func parseMarkdownLinkAt(s []rune, open int) (textEnd int, url string, next int, ok bool) {
	if open >= len(s) || s[open] != '[' {
		return 0, "", 0, false
	}
	depth := 1
	j := open + 1
	for j < len(s) {
		if s[j] == '\\' {
			j += 2
			continue
		}
		if s[j] == '[' {
			depth++
		} else if s[j] == ']' {
			depth--
			if depth == 0 {
				break
			}
		}
		j++
	}
	if j >= len(s) || j+1 >= len(s) || s[j+1] != '(' {
		return 0, "", 0, false
	}
	k := j + 2
	pdepth := 1
	for k < len(s) {
		if s[k] == '\\' {
			k += 2
			continue
		}
		if s[k] == '(' {
			pdepth++
		} else if s[k] == ')' {
			pdepth--
			if pdepth == 0 {
				break
			}
		}
		k++
	}
	if k >= len(s) {
		return 0, "", 0, false
	}
	url = strings.TrimSpace(string(s[j+2 : k]))
	if strings.HasPrefix(url, "<") && strings.HasSuffix(url, ">") {
		url = url[1 : len(url)-1]
	}
	return j, url, k + 1, true
}

func parseMarkdownInlineRunes(s []rune, base mdStyle, depth int) []mdSpan {
	if depth > 16 {
		return []mdSpan{{text: string(s), style: base}}
	}
	var spans []mdSpan
	for i := 0; i < len(s); {
		r := s[i]
		switch {
		case r == '\\' && i+1 < len(s) && isMarkdownEscapable(s[i+1]):
			addMarkdownSpan(&spans, string(s[i+1]), base)
			i += 2
		case r == '`':
			k := countMarkdownRun(s, i, '`')
			j := findMarkdownCodeClose(s, i+k, k)
			if j >= 0 {
				content := string(s[i+k : j])
				content = strings.ReplaceAll(content, "\n", " ")
				if len(content) >= 2 && content[0] == ' ' && content[len(content)-1] == ' ' && strings.TrimSpace(content) != "" {
					content = content[1 : len(content)-1]
				}
				st := base
				st.color = 36
				addMarkdownSpan(&spans, content, st)
				i = j + k
			} else {
				addMarkdownSpan(&spans, string(s[i:i+k]), base)
				i += k
			}
		case r == '[' || (r == '!' && i+1 < len(s) && s[i+1] == '['):
			open := i
			if r == '!' {
				open = i + 1
			}
			textEnd, url, next, ok := parseMarkdownLinkAt(s, open)
			if !ok {
				addMarkdownSpan(&spans, string(r), base)
				i++
				continue
			}
			linkStyle := base
			linkStyle.underline = true
			linkStyle.color = 36
			linkStyle.link = url
			plainText := string(s[open+1 : textEnd])
			inner := parseMarkdownInlineRunes(s[open+1:textEnd], linkStyle, depth+1)
			if len(inner) == 0 && url != "" {
				inner = []mdSpan{{text: url, style: linkStyle}}
			}
			spans = append(spans, inner...)
			if url != "" && url != plainText {
				addMarkdownSpan(&spans, " (", base)
				addMarkdownSpan(&spans, url, linkStyle)
				addMarkdownSpan(&spans, ")", base)
			}
			i = next
		case r == '<':
			if j := findMarkdownRune(s, i+1, '>'); j > i+1 {
				inner := string(s[i+1 : j])
				if !strings.ContainsAny(inner, " \t<>") && (strings.Contains(inner, "://") || strings.Contains(inner, "@")) {
					st := base
					st.underline = true
					st.color = 36
					st.link = inner
					addMarkdownSpan(&spans, inner, st)
					i = j + 1
					continue
				}
			}
			addMarkdownSpan(&spans, "<", base)
			i++
		case r == '~' && i+1 < len(s) && s[i+1] == '~':
			if j := findMarkdownEmphasisClose(s, i+2, '~', 2); j >= 0 {
				st := base
				st.strike = true
				spans = append(spans, parseMarkdownInlineRunes(s[i+2:j], st, depth+1)...)
				i = j + 2
			} else {
				addMarkdownSpan(&spans, "~~", base)
				i += 2
			}
		case r == '*' || r == '_':
			if next, ok := tryMarkdownEmphasis(s, i, r, base, depth, &spans); ok {
				i = next
				continue
			}
			// Keep the whole unmatched delimiter run literal so its tail cannot
			// accidentally open a different emphasis span later on the line.
			run := countMarkdownRun(s, i, r)
			addMarkdownSpan(&spans, string(s[i:i+run]), base)
			i += run
		default:
			start := i
			i++
			for i < len(s) && !isMarkdownInlineSpecial(s[i]) {
				i++
			}
			addMarkdownSpan(&spans, string(s[start:i]), base)
		}
	}
	return spans
}

// ---- styled wrapping ----

func markdownStyleSGR(st mdStyle, useColor bool) string {
	var parts []string
	if st.bold {
		parts = append(parts, "1")
	}
	if st.dim {
		parts = append(parts, "2")
	}
	if st.italic {
		parts = append(parts, "3")
	}
	if st.underline {
		switch st.underlineKind {
		case 2:
			parts = append(parts, "4:2")
		case 3:
			parts = append(parts, "4:3")
		default:
			parts = append(parts, "4")
		}
	}
	if st.blink {
		parts = append(parts, "5")
	}
	if st.rapidBlink {
		parts = append(parts, "6")
	}
	if st.reverse {
		parts = append(parts, "7")
	}
	if st.conceal {
		parts = append(parts, "8")
	}
	if st.strike {
		parts = append(parts, "9")
	}
	if st.overline {
		parts = append(parts, "53")
	}
	if useColor {
		if st.fg.kind != mdColorNone {
			if s := st.fg.foregroundSGR(); s != "" {
				parts = append(parts, s)
			}
		} else if st.color != 0 {
			parts = append(parts, strconv.Itoa(st.color))
		}
		if st.bg.kind != mdColorNone {
			if s := st.bg.backgroundSGR(); s != "" {
				parts = append(parts, s)
			}
		}
		if st.underline && st.underlineColor.kind != mdColorNone {
			if s := st.underlineColor.underlineColorSGR(); s != "" {
				parts = append(parts, s)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// renderMarkdownLine wraps a styled line by visible rune cell width. Styles
// are re-opened after each wrap boundary and explicitly reset at line end, so
// every renderedLog.text is plain text while styled carries only our own SGR.
func renderMarkdownLine(line mdLine, width int, useColor bool) []renderedLog {
	if width < 1 {
		width = 1
	}
	if line.rule {
		plain := strings.Repeat("─", width)
		styled := markdownStyleSGR(mdStyle{dim: true}, useColor) + plain + "\x1b[0m"
		return []renderedLog{{text: plain, styled: styled}}
	}
	var out []renderedLog
	var plainB, styledB strings.Builder
	var links []renderedLink
	curW := 0
	styleActive := false
	curStyle := mdStyle{}
	flush := func() {
		if styleActive {
			styledB.WriteString("\x1b[0m")
			styleActive = false
		}
		row := renderedLog{text: plainB.String(), styled: styledB.String()}
		if len(links) > 0 {
			row.links = links
			links = nil
		}
		out = append(out, row)
		plainB.Reset()
		styledB.Reset()
		curW = 0
		curStyle = mdStyle{}
	}
	for _, sp := range line.spans {
		for _, r := range sp.text {
			rw := runeCellWidth(r)
			if curW > 0 && curW+rw > width {
				flush()
			}
			if !styleActive || curStyle != sp.style {
				if styleActive {
					styledB.WriteString("\x1b[0m")
				}
				if code := markdownStyleSGR(sp.style, useColor); code != "" {
					styledB.WriteString(code)
					styleActive = true
				} else {
					styleActive = false
				}
				curStyle = sp.style
			}
			if sp.style.link != "" && rw > 0 {
				if n := len(links); n > 0 && links[n-1].url == sp.style.link && links[n-1].col+links[n-1].width == curW {
					links[n-1].width += rw
				} else {
					links = append(links, renderedLink{col: curW, width: rw, url: sp.style.link})
				}
			}
			plainB.WriteRune(r)
			styledB.WriteRune(r)
			curW += rw
			if curW >= width {
				flush()
			}
		}
	}
	if plainB.Len() > 0 || styledB.Len() > 0 {
		flush()
	}
	if len(out) == 0 {
		out = append(out, renderedLog{})
	}
	return out
}
