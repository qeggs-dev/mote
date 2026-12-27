package clientcli

import (
	"net/url"
	"strconv"
	"strings"
)

// ---- sanitised HTML tree -> styled spans / tables -> ANSI rows ----

// markdownHTMLBlockTags are the elements that participate in block layout.
// Everything else is phrasing content and is collected into an implicit
// paragraph when it appears directly in a flow. Unknown elements are handled
// transparently: their children keep flowing (and their style attributes, if
// any, still apply), so safe unknown tags degrade to their visible content.
var markdownHTMLBlockTags = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true,
	"body": true, "center": true, "dd": true, "details": true, "dialog": true,
	"dir": true, "div": true, "dl": true, "dt": true, "fieldset": true,
	"figcaption": true, "figure": true, "footer": true, "form": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"header": true, "hgroup": true, "hr": true, "html": true, "legend": true,
	"li": true, "main": true, "menu": true, "nav": true, "ol": true, "p": true,
	"pre": true, "section": true, "summary": true, "table": true,
	"tbody": true, "td": true, "tfoot": true, "th": true, "thead": true,
	"tr": true, "ul": true,
}

// renderMarkdownViaHTML runs the complete middle-layer pipeline for one block.
func renderMarkdownViaHTML(source string, width int, useColor bool) []renderedLog {
	markup, err := markdownToHTML(source)
	if err != nil {
		return renderMarkdownHTMLErrorFallback(source, width, useColor)
	}
	root := parseSanitizedMarkdownHTML(markup)
	r := &mdHTMLRenderer{width: width, useColor: useColor}
	return r.renderRoot(root)
}

// renderMarkdownHTMLErrorFallback is only a safety net if goldmark ever returns
// an error (the renderer writes to a strings.Builder, so this is theoretical).
// It still emits plain-width-safe rows and never forwards raw markup.
func renderMarkdownHTMLErrorFallback(source string, width int, useColor bool) []renderedLog {
	var out []renderedLog
	for _, line := range strings.Split(source, "\n") {
		out = append(out, renderMarkdownLine(mdLine{spans: []mdSpan{{text: strings.TrimRight(line, " \t")}}}, width, useColor)...)
	}
	return out
}

type mdHTMLRenderer struct {
	width    int
	useColor bool
}

// markdownOverlayStyle merges an overlay onto inherited base attributes. It is
// used for block-level heading/list defaults; inline tags mutate the copied
// value directly. Colours set by the overlay win over inherited colours.
func markdownOverlayStyle(base, over mdStyle) mdStyle {
	st := base
	st.bold = st.bold || over.bold
	st.dim = st.dim || over.dim
	st.italic = st.italic || over.italic
	if over.underline {
		st.underline = true
	}
	if over.underlineKind != 0 {
		st.underlineKind = over.underlineKind
	}
	st.strike = st.strike || over.strike
	st.blink = st.blink || over.blink
	st.rapidBlink = st.rapidBlink || over.rapidBlink
	st.reverse = st.reverse || over.reverse
	st.conceal = st.conceal || over.conceal
	st.overline = st.overline || over.overline
	if over.color != 0 {
		st.color = over.color
		st.fg = mdColor{}
	}
	if over.fg.kind != mdColorNone {
		st.fg = over.fg
		st.color = 0
	}
	if over.bg.kind != mdColorNone {
		st.bg = over.bg
	}
	if over.underlineColor.kind != mdColorNone {
		st.underlineColor = over.underlineColor
	}
	return st
}

func markdownHeadingHTMLStyle(base mdStyle, level int) mdStyle {
	st := base
	st.bold = true
	switch level {
	case 1:
		st.underline = true
		st.fg = mdBasicColor(6)
		st.color = 0
	case 2:
		st.fg = mdBasicColor(6)
		st.color = 0
	case 3:
		st.fg = mdBasicColor(5)
		st.color = 0
	}
	return st
}

func markdownHTMLContainsBlock(n *mdHTMLNode, depth int) bool {
	if n == nil || depth > mdHTMLMaxDepth {
		return false
	}
	if n.kind == mdHTMLElement && markdownHTMLBlockTags[n.tag] {
		return true
	}
	if n.kind == mdHTMLText {
		return false
	}
	for _, c := range n.children {
		if markdownHTMLContainsBlock(c, depth+1) {
			return true
		}
	}
	return false
}

func markdownHTMLOnlyWhitespace(s string) bool {
	return strings.TrimSpace(s) == ""
}

// appendMarkdownBlockRows separates top-level blocks with one blank row. That
// matches the previous line-oriented renderer's blank-line behaviour between a
// table/paragraph and the next block without inserting leading/trailing blanks.
func appendMarkdownBlockRows(out, rows []renderedLog) []renderedLog {
	if len(rows) == 0 {
		return out
	}
	if len(out) > 0 {
		out = append(out, renderedLog{})
	}
	return append(out, rows...)
}

func (r *mdHTMLRenderer) renderRoot(root *mdHTMLNode) []renderedLog {
	if root == nil {
		return nil
	}
	if root.kind == mdHTMLDocument {
		return r.renderFlowChildren(root.children, mdStyle{})
	}
	return r.renderBlockElement(root, mdStyle{})
}

// renderFlowChildren lays out a flow of block and inline nodes. Maximal runs of
// inline nodes become implicit paragraph lines; block elements are rendered on
// their own and separated by a blank row.
func (r *mdHTMLRenderer) renderFlowChildren(children []*mdHTMLNode, base mdStyle) []renderedLog {
	var out []renderedLog
	var group []*mdHTMLNode
	flush := func() {
		if len(group) == 0 {
			return
		}
		rows := r.renderInlineNodes(group, base)
		group = nil
		if len(rows) > 0 {
			out = appendMarkdownBlockRows(out, rows)
		}
	}
	for _, n := range children {
		if n == nil {
			continue
		}
		switch n.kind {
		case mdHTMLText:
			if markdownHTMLOnlyWhitespace(n.text) {
				if len(group) > 0 {
					group = append(group, n)
				}
				continue
			}
			group = append(group, n)
		case mdHTMLDocument:
			flush()
			out = appendMarkdownBlockRows(out, r.renderFlowChildren(n.children, base))
		case mdHTMLElement:
			if markdownHTMLBlockTags[n.tag] {
				flush()
				out = appendMarkdownBlockRows(out, r.renderBlockElement(n, base))
				continue
			}
			if markdownHTMLContainsBlock(n, 0) {
				// Unknown/transparent container with block descendants: keep the
				// block structure instead of flattening it inline.
				flush()
				st := applyMarkdownHTMLAttrs(base, n.attrs)
				out = appendMarkdownBlockRows(out, r.renderFlowChildren(n.children, st))
				continue
			}
			group = append(group, n)
		}
	}
	flush()
	return out
}

func (r *mdHTMLRenderer) renderBlockElement(n *mdHTMLNode, base mdStyle) []renderedLog {
	switch n.tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(n.tag[1] - '0')
		st := markdownHeadingHTMLStyle(base, level)
		st = applyMarkdownHTMLAttrs(st, n.attrs)
		return r.renderInlineNodes(n.children, st)
	case "p":
		st := applyMarkdownHTMLAttrs(base, n.attrs)
		return r.renderInlineNodes(n.children, st)
	case "blockquote":
		st := applyMarkdownHTMLAttrs(base, n.attrs)
		st.dim = true
		if r.width <= 2 {
			// A quote bar does not fit; degrade to dimmed text at full width so
			// no transcript row can ever exceed the terminal width.
			return r.renderFlowChildren(n.children, st)
		}
		sub := *r
		sub.width = r.width - 2
		rows := sub.renderFlowChildren(n.children, st)
		return prefixMarkdownRenderedRows(rows, "│ ", mdStyle{dim: true, fg: mdBasicColor(6)}, r.useColor)
	case "ul", "ol":
		return r.renderListChildren(n, base, 0)
	case "pre":
		return r.renderPreElement(n, base)
	case "hr":
		return renderMarkdownLine(mdLine{rule: true}, r.width, r.useColor)
	case "table":
		return r.renderTableElement(n, base)
	default:
		st := applyMarkdownHTMLAttrs(base, n.attrs)
		if n.tag == "dt" || n.tag == "summary" {
			st.bold = true
		}
		return r.renderFlowChildren(n.children, st)
	}
}

// ---- inline rendering ----

type mdInlineBuilder struct {
	lines   [][]mdSpan
	cur     []mdSpan
	afterBR bool // a <br> was just emitted; swallow the newline goldmark adds after it
}

func (b *mdInlineBuilder) trimCurRight() {
	for len(b.cur) > 0 {
		last := &b.cur[len(b.cur)-1]
		trimmed := strings.TrimRight(last.text, " \t")
		if trimmed == "" {
			b.cur = b.cur[:len(b.cur)-1]
			continue
		}
		last.text = trimmed
		return
	}
}

func (b *mdInlineBuilder) breakLine() {
	b.afterBR = false
	b.trimCurRight()
	b.lines = append(b.lines, b.cur)
	b.cur = nil
}

// breakElementLine handles <br>: goldmark renders a hard break as "<br>\n", so
// the newline immediately after the element is formatting, not a second break.
func (b *mdInlineBuilder) breakElementLine() {
	b.trimCurRight()
	b.lines = append(b.lines, b.cur)
	b.cur = nil
	b.afterBR = true
}

func (b *mdInlineBuilder) addText(text string, st mdStyle) {
	if text == "" {
		return
	}
	if b.afterBR {
		if strings.HasPrefix(text, "\n") {
			text = text[1:]
		}
		b.afterBR = false
	}
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '\n' {
			continue
		}
		if i > start {
			addMarkdownSpan(&b.cur, text[start:i], st)
		}
		b.breakLine()
		start = i + 1
	}
	if start < len(text) {
		addMarkdownSpan(&b.cur, text[start:], st)
	}
}

// finish appends the final (possibly empty) line and returns all lines.
// Consecutive newlines from &lt;br&gt;/source soft breaks are preserved as empty
// lines; paragraph edge trimming happens in trimMarkdownBlankLines.
func (b *mdInlineBuilder) finish() [][]mdSpan {
	b.trimCurRight()
	if len(b.cur) > 0 || len(b.lines) == 0 {
		b.lines = append(b.lines, b.cur)
	}
	b.cur = nil
	return b.lines
}

func markdownSpansBlank(spans []mdSpan) bool {
	for _, sp := range spans {
		if strings.TrimSpace(sp.text) != "" {
			return false
		}
	}
	return true
}

func trimMarkdownBlankLines(lines [][]mdSpan) [][]mdSpan {
	start := 0
	for start < len(lines) && markdownSpansBlank(lines[start]) {
		start++
	}
	end := len(lines)
	for end > start && markdownSpansBlank(lines[end-1]) {
		end--
	}
	if start >= end {
		return nil
	}
	return lines[start:end]
}

func (r *mdHTMLRenderer) renderInlineNodes(nodes []*mdHTMLNode, base mdStyle) []renderedLog {
	var b mdInlineBuilder
	for _, n := range nodes {
		r.walkInline(n, base, 0, &b)
	}
	lines := trimMarkdownBlankLines(b.finish())
	if len(lines) == 0 {
		return nil
	}
	var out []renderedLog
	for _, spans := range lines {
		out = append(out, renderMarkdownLine(mdLine{spans: spans}, r.width, r.useColor)...)
	}
	return out
}

// markdownHTMLPlainText extracts the visible label of an inline subtree for
// autolink duplicate suppression ("https://x" vs [docs](https://x)).
func markdownHTMLPlainText(n *mdHTMLNode) string {
	var b strings.Builder
	var walk func(*mdHTMLNode)
	walk = func(x *mdHTMLNode) {
		if x == nil {
			return
		}
		switch x.kind {
		case mdHTMLText:
			b.WriteString(x.text)
		case mdHTMLElement:
			switch x.tag {
			case "br":
				b.WriteByte(' ')
			case "input", "img":
			default:
				for _, c := range x.children {
					walk(c)
				}
			}
		}
	}
	walk(n)
	return strings.TrimSpace(strings.ReplaceAll(b.String(), "\n", " "))
}

// markdownHTMLDisplayURL decodes goldmark's percent-encoding for display only
// (for example a CJK path stays human-readable in the transcript). The decoded
// text is control-safe and is never used as a URL target.
func markdownHTMLDisplayURL(href string) string {
	if !strings.Contains(href, "%") {
		return href
	}
	if decoded, err := url.PathUnescape(href); err == nil {
		return sanitizeDisplayLine(decoded)
	}
	return href
}

// walkInline converts one phrasing node into styled spans. Nested tags simply
// copy the inherited style, set/clear the relevant attributes (and apply any
// whitelisted style attribute), then recurse; returning restores the parent
// automatically because styles are absolute values, not terminal state.
func (r *mdHTMLRenderer) walkInline(n *mdHTMLNode, base mdStyle, depth int, b *mdInlineBuilder) {
	if n == nil {
		return
	}
	if depth > mdHTMLMaxDepth+8 {
		if n.kind == mdHTMLText {
			b.addText(n.text, base)
		}
		return
	}
	switch n.kind {
	case mdHTMLText:
		b.addText(n.text, base)
	case mdHTMLDocument:
		for _, c := range n.children {
			r.walkInline(c, base, depth+1, b)
		}
	case mdHTMLElement:
		tag := n.tag
		if tag == "br" {
			b.breakElementLine()
			return
		}
		if tag == "wbr" || tag == "input" {
			return
		}
		if tag == "img" {
			// Images are never fetched or emitted; degrade to their safe alt text,
			// styled like a link when the image source is an allowed http(s) URL.
			src := n.attrs["src"]
			alt := n.attrs["alt"]
			if alt == "" {
				alt = src
			}
			if alt == "" {
				return
			}
			st := base
			if src != "" {
				st.underline = true
				if st.fg.kind == mdColorNone && st.color == 0 {
					st.fg = mdBasicColor(6)
				}
				if safe, ok := safeMarkdownHref(src); ok {
					st.link = safe
				}
			}
			b.addText(alt, st)
			if src != "" {
				displayURL := markdownHTMLDisplayURL(src)
				if alt != src && alt != displayURL {
					b.addText(" (", base)
					b.addText(sanitizeHTMLText(displayURL), st)
					b.addText(")", base)
				}
			}
			return
		}
		st := base
		switch tag {
		case "b", "strong":
			st.bold = true
		case "i", "em", "cite", "var", "dfn":
			st.italic = true
		case "u", "ins":
			st.underline = true
		case "s", "del", "strike":
			st.strike = true
		case "code":
			st.fg = mdBasicColor(6)
			st.color = 0
		case "kbd":
			st.bold = true
		case "mark":
			st.bold = true
			st.fg = mdBasicColor(0)
			st.bg = mdBasicColor(3)
		case "small":
			st.dim = true
		case "big":
			st.bold = true
		case "blink":
			st.blink = true
		case "a":
			if href := n.attrs["href"]; href != "" {
				st.underline = true
				if st.fg.kind == mdColorNone && st.color == 0 {
					st.fg = mdBasicColor(6)
				}
				if safe, ok := safeMarkdownHref(href); ok {
					st.link = safe
				}
			}
		}
		st = applyMarkdownHTMLAttrs(st, n.attrs)
		if tag == "a" {
			if href := n.attrs["href"]; href != "" {
				for _, c := range n.children {
					r.walkInline(c, st, depth+1, b)
				}
				plain := markdownHTMLPlainText(n)
				displayURL := markdownHTMLDisplayURL(href)
				showURL := plain != href && plain != displayURL
				if strings.HasPrefix(strings.ToLower(displayURL), "mailto:") && plain == displayURL[len("mailto:"):] {
					showURL = false
				}
				if showURL {
					b.addText(" (", base)
					b.addText(sanitizeHTMLText(displayURL), st)
					b.addText(")", base)
				}
				return
			}
		}
		for _, c := range n.children {
			r.walkInline(c, st, depth+1, b)
		}
	}
}

// ---- prefix helpers for quotes / list items ----

// prefixMarkdownRenderedRows prepends prefix to every non-empty row. A styled
// prefix (quote bar) is wrapped in its own SGR sequence and reset before the
// row's own styled content, so its colour never bleeds into the row text.
func prefixMarkdownRenderedRows(rows []renderedLog, prefix string, prefixStyle mdStyle, useColor bool) []renderedLog {
	if prefix == "" {
		return rows
	}
	code := markdownStyleSGR(prefixStyle, useColor)
	for i := range rows {
		row := &rows[i]
		if row.text == "" {
			continue
		}
		if code != "" {
			row.styled = code + prefix + "\x1b[0m" + row.styled
		} else if row.styled != "" {
			row.styled = prefix + row.styled
		}
		row.text = prefix + row.text
		shiftRenderedLinks(row, displayWidth(prefix))
	}
	return rows
}

// prefixMarkdownItemRows gives the first non-empty row indent+marker and the
// continuation rows a plain hanging indent of the same width.
func prefixMarkdownItemRows(rows []renderedLog, firstPrefix, contPrefix string, markerStyle mdStyle, useColor bool) []renderedLog {
	code := markdownStyleSGR(markerStyle, useColor)
	first := true
	for i := range rows {
		row := &rows[i]
		if row.text == "" {
			continue
		}
		if first {
			first = false
			switch {
			case code != "":
				row.styled = code + firstPrefix + "\x1b[0m" + row.styled
			case row.styled != "":
				row.styled = firstPrefix + row.styled
			}
			row.text = firstPrefix + row.text
			shiftRenderedLinks(row, displayWidth(firstPrefix))
			continue
		}
		if contPrefix != "" {
			row.text = contPrefix + row.text
			if row.styled != "" {
				row.styled = contPrefix + row.styled
			}
			shiftRenderedLinks(row, displayWidth(contPrefix))
		}
	}
	return rows
}

// shiftRenderedLinks moves a row's clickable regions right by delta display
// cells. The slice is cloned so prefixed copies never mutate cached rows.
func shiftRenderedLinks(row *renderedLog, delta int) {
	if len(row.links) == 0 || delta == 0 {
		return
	}
	shifted := make([]renderedLink, len(row.links))
	for i, l := range row.links {
		l.col += delta
		shifted[i] = l
	}
	row.links = shifted
}

func markdownMarkerOnlyRow(prefix string, markerStyle mdStyle, useColor bool) renderedLog {
	code := markdownStyleSGR(markerStyle, useColor)
	styled := prefix
	if code != "" {
		styled = code + prefix + "\x1b[0m"
	}
	return renderedLog{text: prefix, styled: styled}
}

// ---- lists ----

func markdownHTMLTaskCheckbox(n *mdHTMLNode, depth int) (found, checked bool) {
	if n == nil || depth > mdHTMLMaxDepth {
		return false, false
	}
	if n.kind == mdHTMLElement && n.tag == "input" {
		if strings.EqualFold(n.attrs["type"], "checkbox") {
			_, checked := n.attrs["checked"]
			return true, checked
		}
		return false, false
	}
	if n.kind == mdHTMLText {
		return false, false
	}
	for _, c := range n.children {
		if c.kind == mdHTMLElement && (c.tag == "ul" || c.tag == "ol") {
			continue
		}
		if f, ch := markdownHTMLTaskCheckbox(c, depth+1); f {
			return true, ch
		}
	}
	return false, false
}

// trimMarkdownHTMLLeadingSpace removes the single separator space goldmark puts
// after a task-list checkbox. It walks actual text nodes in document order; the
// sanitised tree is freshly built for each render so mutating it is safe.
func trimMarkdownHTMLLeadingSpace(n *mdHTMLNode) bool {
	if n == nil {
		return false
	}
	if n.kind == mdHTMLText {
		trimmed := strings.TrimLeft(n.text, " \t\n\r")
		n.text = trimmed
		return trimmed != ""
	}
	if n.kind == mdHTMLElement && (n.tag == "ul" || n.tag == "ol") {
		return false
	}
	for _, c := range n.children {
		if trimMarkdownHTMLLeadingSpace(c) {
			return true
		}
	}
	return false
}

// renderListChildren renders one ul/ol. indent is the number of spaces before
// this list's markers (sum of ancestor marker widths). Each item's content is
// laid out at width minus prefix and then prefixed, giving a hanging indent.
func (r *mdHTMLRenderer) renderListChildren(list *mdHTMLNode, base mdStyle, indent int) []renderedLog {
	if list == nil || r.width < 1 {
		return nil
	}
	base = applyMarkdownHTMLAttrs(base, list.attrs)
	ordered := list.tag == "ol"
	number := 1
	if ordered {
		if s, ok := list.attrs["start"]; ok {
			if n, err := strconv.Atoi(s); err == nil {
				number = n
			}
		}
	}
	markerStyle := mdStyle{bold: true, fg: mdBasicColor(6)}
	var out []renderedLog
	for _, li := range list.children {
		if li == nil || li.kind != mdHTMLElement || li.tag != "li" {
			continue
		}
		itemBase := applyMarkdownHTMLAttrs(base, li.attrs)
		marker := "• "
		if ordered {
			if v, ok := li.attrs["value"]; ok {
				if n, err := strconv.Atoi(v); err == nil {
					number = n
				}
			}
			marker = strconv.Itoa(number) + ". "
			number++
		} else if task, checked := markdownHTMLTaskCheckbox(li, 0); task {
			trimMarkdownHTMLLeadingSpace(li)
			if checked {
				marker = "☑ "
			} else {
				marker = "☐ "
			}
		}
		markerWidth := displayWidth(marker)
		// Degrade gracefully when indent+marker cannot coexist with content:
		// wrap the marker to its own row(s) and lay content out at full width.
		narrow := indent+markerWidth >= r.width
		if indent >= r.width {
			indent = 0
		}
		first := true
		var itemRows []renderedLog
		emitMarkerRow := func() {
			prefix := strings.Repeat(" ", indent) + marker
			if narrow {
				itemRows = append(itemRows, renderMarkdownLine(mdLine{spans: []mdSpan{{text: prefix, style: markerStyle}}}, r.width, r.useColor)...)
			} else {
				itemRows = append(itemRows, markdownMarkerOnlyRow(prefix, markerStyle, r.useColor))
			}
		}
		flushSegment := func(seg []*mdHTMLNode) {
			if len(seg) == 0 {
				return
			}
			sub := *r
			if narrow {
				sub.width = r.width
			} else {
				sub.width = r.width - indent - markerWidth
				if sub.width < 1 {
					sub.width = 1
				}
			}
			rows := sub.renderFlowChildren(seg, itemBase)
			if len(rows) == 0 {
				return
			}
			if narrow {
				if first {
					emitMarkerRow()
					first = false
				}
				itemRows = append(itemRows, rows...)
				return
			}
			if first {
				rows = prefixMarkdownItemRows(rows, strings.Repeat(" ", indent)+marker, strings.Repeat(" ", indent+markerWidth), markerStyle, r.useColor)
				first = false
			} else {
				rows = prefixMarkdownRenderedRows(rows, strings.Repeat(" ", indent+markerWidth), mdStyle{}, r.useColor)
			}
			itemRows = append(itemRows, rows...)
		}
		var seg []*mdHTMLNode
		for _, c := range li.children {
			if c != nil && c.kind == mdHTMLElement && (c.tag == "ul" || c.tag == "ol") {
				flushSegment(seg)
				seg = nil
				if first {
					emitMarkerRow()
					first = false
				}
				nestedIndent := indent + markerWidth
				if narrow {
					nestedIndent = 0
				}
				itemRows = append(itemRows, r.renderListChildren(c, itemBase, nestedIndent)...)
				continue
			}
			seg = append(seg, c)
		}
		flushSegment(seg)
		if first {
			emitMarkerRow()
		}
		out = append(out, itemRows...)
	}
	return out
}

// ---- fenced / preformatted code ----

func markdownHTMLPreText(n *mdHTMLNode) string {
	var b strings.Builder
	var walk func(*mdHTMLNode)
	walk = func(x *mdHTMLNode) {
		if x == nil {
			return
		}
		switch x.kind {
		case mdHTMLText:
			b.WriteString(x.text)
		case mdHTMLElement:
			switch x.tag {
			case "br":
				b.WriteByte('\n')
			case "input", "img":
			default:
				for _, c := range x.children {
					walk(c)
				}
			}
		}
	}
	walk(n)
	return b.String()
}

func markdownHTMLFindTag(n *mdHTMLNode, tag string, depth int) *mdHTMLNode {
	if n == nil || depth > mdHTMLMaxDepth {
		return nil
	}
	if n.kind == mdHTMLElement && n.tag == tag {
		return n
	}
	if n.kind == mdHTMLText {
		return nil
	}
	for _, c := range n.children {
		if found := markdownHTMLFindTag(c, tag, depth+1); found != nil {
			return found
		}
	}
	return nil
}

// renderPreElement renders fenced/indented code and raw &lt;pre&gt; blocks. All
// code text keeps its literal indentation and spaces; HTML inside a fenced block
// arrived here as escaped text, so it is displayed literally and never parsed.
func (r *mdHTMLRenderer) renderPreElement(n *mdHTMLNode, base mdStyle) []renderedLog {
	st := base
	st.fg = mdBasicColor(6)
	st.color = 0
	st = applyMarkdownHTMLAttrs(st, n.attrs)
	if code := markdownHTMLFindTag(n, "code", 0); code != nil {
		st = applyMarkdownHTMLAttrs(st, code.attrs)
	}
	raw := markdownHTMLPreText(n)
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	if strings.HasSuffix(raw, "\n") {
		raw = raw[:len(raw)-1]
	}
	if raw == "" {
		if strings.TrimSuffix(markdownHTMLPreText(n), "\n") == "" && markdownHTMLPreText(n) != "" {
			return []renderedLog{{}}
		}
		return nil
	}
	lines := strings.Split(raw, "\n")
	out := make([]renderedLog, 0, len(lines))
	for _, line := range lines {
		out = append(out, renderMarkdownLine(mdLine{spans: []mdSpan{{text: line, style: st}}}, r.width, r.useColor)...)
	}
	return out
}

// ---- GFM / HTML tables ----

type mdHTMLTableRow struct {
	base   mdStyle
	header bool
	cells  []*mdHTMLNode
}

func markdownHTMLCollectTableRows(n *mdHTMLNode, inHead bool, base mdStyle, depth int, rows *[]mdHTMLTableRow) {
	if n == nil || depth > mdHTMLMaxDepth {
		return
	}
	for _, c := range n.children {
		if c == nil || c.kind != mdHTMLElement {
			continue
		}
		switch c.tag {
		case "thead":
			markdownHTMLCollectTableRows(c, true, applyMarkdownHTMLAttrs(base, c.attrs), depth+1, rows)
		case "tbody", "tfoot":
			markdownHTMLCollectTableRows(c, false, applyMarkdownHTMLAttrs(base, c.attrs), depth+1, rows)
		case "tr":
			rowBase := applyMarkdownHTMLAttrs(base, c.attrs)
			row := mdHTMLTableRow{base: rowBase, header: inHead}
			for _, cell := range c.children {
				if cell != nil && cell.kind == mdHTMLElement && (cell.tag == "th" || cell.tag == "td") {
					row.cells = append(row.cells, cell)
					if cell.tag == "th" {
						row.header = true
					}
				}
			}
			if len(row.cells) > 0 {
				*rows = append(*rows, row)
			}
		default:
			if c.tag == "table" {
				continue // nested table is not part of this table
			}
		}
	}
}

func trimMarkdownSpansSpace(spans []mdSpan) []mdSpan {
	// Left trim.
	for len(spans) > 0 {
		t := strings.TrimLeft(spans[0].text, " \t")
		if t == "" {
			spans = spans[1:]
			continue
		}
		spans[0].text = t
		break
	}
	// Right trim.
	for len(spans) > 0 {
		last := &spans[len(spans)-1]
		t := strings.TrimRight(last.text, " \t")
		if t == "" {
			spans = spans[:len(spans)-1]
			continue
		}
		last.text = t
		break
	}
	return spans
}

// inlineCellSpans renders an HTML table cell to spans. Line breaks and block
// children inside a cell are flattened to single spaces because the table
// layout wraps cells itself with wrapMarkdownCell (rowHeight-aware).
func (r *mdHTMLRenderer) inlineCellSpans(cell *mdHTMLNode, base mdStyle) []mdSpan {
	if cell == nil {
		return nil
	}
	var b mdInlineBuilder
	for _, c := range cell.children {
		r.walkInline(c, base, 0, &b)
	}
	lines := b.finish()
	var spans []mdSpan
	for _, line := range lines {
		line = trimMarkdownSpansSpace(line)
		if len(line) == 0 {
			continue
		}
		if len(spans) > 0 {
			addMarkdownSpan(&spans, " ", mdStyle{})
		}
		for _, sp := range line {
			addMarkdownSpan(&spans, sp.text, sp.style)
		}
	}
	return spans
}

func markdownHTMLTableCellAlign(n *mdHTMLNode) (mdTableAlign, bool) {
	if n == nil || n.attrs == nil {
		return mdAlignLeft, false
	}
	if a, ok := n.attrs["align"]; ok {
		switch a {
		case "center":
			return mdAlignCenter, true
		case "right":
			return mdAlignRight, true
		case "left":
			return mdAlignLeft, true
		}
	}
	if style, ok := n.attrs["style"]; ok {
		for _, decl := range strings.Split(style, ";") {
			decl = strings.TrimSpace(decl)
			colon := strings.IndexByte(decl, ':')
			if colon <= 0 {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(decl[:colon]), "text-align") {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(decl[colon+1:])) {
			case "center":
				return mdAlignCenter, true
			case "right", "end":
				return mdAlignRight, true
			case "left", "start":
				return mdAlignLeft, true
			}
		}
	}
	return mdAlignLeft, false
}

func markdownHTMLTableFallbackRows(header []mdTableCell, rows [][]mdTableCell, aligns []mdTableAlign) []string {
	line := func(cells []mdTableCell) string {
		parts := make([]string, len(cells))
		for i, c := range cells {
			parts[i] = markdownSpansPlain(c.spans)
		}
		return "| " + strings.Join(parts, " | ") + " |"
	}
	raw := []string{line(header)}
	delim := make([]string, len(aligns))
	for i, a := range aligns {
		switch a {
		case mdAlignCenter:
			delim[i] = ":---:"
		case mdAlignRight:
			delim[i] = "---:"
		default:
			delim[i] = "---"
		}
	}
	raw = append(raw, "| "+strings.Join(delim, " | ")+" |")
	for _, row := range rows {
		raw = append(raw, line(row))
	}
	return raw
}

// renderTableElement converts the HTML table (GFM or raw HTML) to mdTable and
// reuses the existing width-aware box-drawing/rowHeight layout. Alignment comes
// from goldmark's style="text-align:..." cells or a legacy align attribute.
func (r *mdHTMLRenderer) renderTableElement(table *mdHTMLNode, base mdStyle) []renderedLog {
	tableBase := applyMarkdownHTMLAttrs(base, table.attrs)
	var htmlRows []mdHTMLTableRow
	markdownHTMLCollectTableRows(table, false, tableBase, 0, &htmlRows)
	if len(htmlRows) == 0 {
		return nil
	}
	n := len(htmlRows[0].cells)
	if n == 0 {
		return nil
	}
	t := &mdTable{aligns: make([]mdTableAlign, n)}
	hdrRow := htmlRows[0]
	// Header defaults: bold plus cyan unless the table/row already supplied a
	// colour or the header cell's own style overrides it later.
	hdrDefault := mdStyle{bold: true}
	if hdrRow.base.fg.kind == mdColorNone && hdrRow.base.color == 0 {
		hdrDefault.fg = mdBasicColor(6)
	}
	hdrBase := markdownOverlayStyle(hdrRow.base, hdrDefault)
	t.header = make([]mdTableCell, n)
	for c := 0; c < n; c++ {
		hdrCell := hdrRow.cells[c]
		cellBase := applyMarkdownHTMLAttrs(hdrBase, hdrCell.attrs)
		t.header[c] = mdTableCell{spans: r.inlineCellSpans(hdrCell, cellBase)}
		if a, ok := markdownHTMLTableCellAlign(hdrCell); ok {
			t.aligns[c] = a
		}
	}
	for ri := 1; ri < len(htmlRows); ri++ {
		row := htmlRows[ri]
		cells := make([]mdTableCell, n)
		for c := 0; c < n; c++ {
			if c >= len(row.cells) {
				continue
			}
			cell := row.cells[c]
			cellBase := applyMarkdownHTMLAttrs(row.base, cell.attrs)
			cells[c] = mdTableCell{spans: r.inlineCellSpans(cell, cellBase)}
			if _, ok := markdownHTMLTableCellAlign(hdrRow.cells[c]); !ok {
				if a, ok2 := markdownHTMLTableCellAlign(cell); ok2 && ri == 1 {
					t.aligns[c] = a
				}
			}
		}
		t.rows = append(t.rows, cells)
	}
	t.raw = markdownHTMLTableFallbackRows(t.header, t.rows, t.aligns)
	return renderMarkdownTable(t, r.width, r.useColor)
}
