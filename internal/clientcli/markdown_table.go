package clientcli

import (
	"strings"
	"unicode"
)

// mdTableAlign is the column alignment requested by a GFM delimiter cell.
type mdTableAlign int

const (
	mdAlignLeft mdTableAlign = iota
	mdAlignCenter
	mdAlignRight
)

// mdTableCell is one parsed table cell: inline Markdown spans before wrapping.
type mdTableCell struct {
	spans []mdSpan
}

// mdTable is a parsed GFM table. raw keeps the original Markdown lines so a
// terminal too narrow for even the minimum column widths can fall back to the
// source text without losing content.
type mdTable struct {
	header []mdTableCell
	aligns []mdTableAlign
	rows   [][]mdTableCell
	raw    []string
}

// markdownTableMinCol is the narrowest content width a column may be shrunk to
// before the table degrades. Two cells keep a wide CJK rune intact when the
// column is one char wide.
const markdownTableMinCol = 2

// markdownTablePipeEscaped reports whether the pipe at s[i] is escaped by an
// odd number of preceding backslashes.
func markdownTablePipeEscaped(s string, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && s[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

// hasMarkdownTablePipe reports whether s has a pipe that is not escaped.
func hasMarkdownTablePipe(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '|' {
			return true
		}
	}
	return false
}

// splitMarkdownTableRow splits a pipe-delimited table row into trimmed cells.
// Escaped pipes (\|) stay inside the cell and are never column separators. The
// optional leading/trailing outer pipes are removed. ok is false for blank
// lines and lines without any unescaped pipe.
func splitMarkdownTableRow(line string) ([]string, bool) {
	s := strings.TrimSpace(line)
	if s == "" || !hasMarkdownTablePipe(s) {
		return nil, false
	}
	if s[0] == '|' {
		s = s[1:]
	}
	if n := len(s); n > 0 && s[n-1] == '|' && !markdownTablePipeEscaped(s, n-1) {
		s = s[:n-1]
	}
	var cells []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			b.WriteByte(c)
			b.WriteByte(s[i+1])
			i++
			continue
		}
		if c == '|' {
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	cells = append(cells, strings.TrimSpace(b.String()))
	return cells, true
}

// parseMarkdownTableDelimiter validates the delimiter row (:--- left, :---:
// centre, ---: right, plain --- default-left; at least three dashes). Every
// cell must be valid and the column count is compared by the caller.
func parseMarkdownTableDelimiter(line string) ([]mdTableAlign, bool) {
	cells, ok := splitMarkdownTableRow(line)
	if !ok || len(cells) == 0 {
		return nil, false
	}
	aligns := make([]mdTableAlign, len(cells))
	for i, raw := range cells {
		c := strings.TrimSpace(raw)
		if c == "" {
			return nil, false
		}
		left, right := false, false
		if c[0] == ':' {
			left = true
			c = c[1:]
		}
		if len(c) > 0 && c[len(c)-1] == ':' {
			right = true
			c = c[:len(c)-1]
		}
		if len(c) < 3 {
			return nil, false
		}
		for j := 0; j < len(c); j++ {
			if c[j] != '-' {
				return nil, false
			}
		}
		switch {
		case left && right:
			aligns[i] = mdAlignCenter
		case right:
			aligns[i] = mdAlignRight
		default:
			aligns[i] = mdAlignLeft
		}
	}
	return aligns, true
}

// normalizeMarkdownTablePipes turns an escaped pipe inside an inline code span
// into a literal pipe, matching GFM (pipes must be escaped even in code spans,
// but the backslash is not shown there). Outside code spans the escape is left
// for parseMarkdownInline to handle.
func normalizeMarkdownTablePipes(s string) string {
	if !strings.Contains(s, "\\|") {
		return s
	}
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); {
		if rs[i] == '`' {
			run := countMarkdownRun(rs, i, '`')
			j := findMarkdownCodeClose(rs, i+run, run)
			if j >= 0 {
				b.WriteString(string(rs[i : i+run]))
				b.WriteString(strings.ReplaceAll(string(rs[i+run:j]), "\\|", "|"))
				b.WriteString(string(rs[j : j+run]))
				i = j + run
				continue
			}
		}
		b.WriteRune(rs[i])
		i++
	}
	return b.String()
}

func markdownTableCells(raw []string, n int, base mdStyle) []mdTableCell {
	cells := make([]mdTableCell, n)
	for c := 0; c < n; c++ {
		text := ""
		if c < len(raw) {
			text = raw[c]
		}
		cells[c] = mdTableCell{spans: parseMarkdownInline(normalizeMarkdownTablePipes(text), base, 0)}
	}
	return cells
}

// parseMarkdownTable recognises a GFM table starting at lines[start]: a header
// row with at least one unescaped pipe, a valid delimiter row with exactly the
// same number of columns, then zero or more body rows. Missing body cells are
// padded with empty cells and extra cells are ignored (GFM). next is the first
// line after the table.
func parseMarkdownTable(lines []string, start int) (table *mdTable, next int, ok bool) {
	if start+1 >= len(lines) {
		return nil, 0, false
	}
	headerRaw, ok := splitMarkdownTableRow(lines[start])
	if !ok {
		return nil, 0, false
	}
	aligns, ok := parseMarkdownTableDelimiter(lines[start+1])
	if !ok || len(aligns) != len(headerRaw) {
		return nil, 0, false
	}
	n := len(headerRaw)
	t := &mdTable{aligns: aligns, raw: []string{lines[start], lines[start+1]}}
	t.header = markdownTableCells(headerRaw, n, mdStyle{bold: true, color: 36})
	i := start + 2
	for ; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			break
		}
		if _, ok := parseMarkdownFenceOpen(line); ok {
			break
		}
		if _, _, ok := parseMarkdownHeading(line); ok {
			break
		}
		if _, _, ok := parseMarkdownQuote(line); ok {
			break
		}
		if _, ok := parseMarkdownListItem(line); ok {
			break
		}
		raw, ok := splitMarkdownTableRow(line)
		if !ok {
			break
		}
		t.rows = append(t.rows, markdownTableCells(raw, n, mdStyle{}))
		t.raw = append(t.raw, line)
	}
	return t, i, true
}

func markdownSpansPlain(spans []mdSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.text)
	}
	return b.String()
}

// markdownSpansStyled renders spans as SGR-ANSI. Every styled run closes its
// attributes before a different style or at the end, so a table border after a
// cell is never coloured by the cell's style.
func markdownSpansStyled(spans []mdSpan, useColor bool) string {
	var b strings.Builder
	active := false
	for _, sp := range spans {
		code := markdownStyleSGR(sp.style, useColor)
		if code != "" {
			if active {
				b.WriteString("\x1b[0m")
			}
			b.WriteString(code)
			active = true
		} else if active {
			b.WriteString("\x1b[0m")
			active = false
		}
		b.WriteString(sp.text)
	}
	if active {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

// mdCellRune is one display rune of a cell together with its inline style.
type mdCellRune struct {
	r  rune
	st mdStyle
}

func markdownCellRunes(spans []mdSpan) []mdCellRune {
	var out []mdCellRune
	for _, sp := range spans {
		for _, r := range sp.text {
			out = append(out, mdCellRune{r: r, st: sp.style})
		}
	}
	return out
}

type mdCellToken struct {
	runes []mdCellRune
	width int
	space bool
}

func markdownCellSpans(line []mdCellRune) []mdSpan {
	var spans []mdSpan
	for _, mr := range line {
		addMarkdownSpan(&spans, string(mr.r), mr.st)
	}
	return spans
}

// wrapMarkdownCell wraps one cell to width display cells. Latin words stay
// together where they fit, CJK runes and whitespace are break opportunities,
// and a token longer than the whole column is split by rune so no content is
// dropped. The returned slice always has at least one line (possibly empty).
func wrapMarkdownCell(spans []mdSpan, width int) [][]mdSpan {
	if width < 1 {
		width = 1
	}
	runes := markdownCellRunes(spans)
	if len(runes) == 0 {
		return [][]mdSpan{{}}
	}

	// Tokenise into whitespace, individual wide runes (CJK break points), and
	// runs of other runes (Latin words/punctuation) that should not split.
	var tokens []mdCellToken
	start := 0
	appendWord := func(end int) {
		if end <= start {
			return
		}
		w := 0
		for _, mr := range runes[start:end] {
			w += runeCellWidth(mr.r)
		}
		tokens = append(tokens, mdCellToken{runes: runes[start:end], width: w})
	}
	for i := 0; i < len(runes); i++ {
		rw := runeCellWidth(runes[i].r)
		switch {
		case unicode.IsSpace(runes[i].r):
			appendWord(i)
			tokens = append(tokens, mdCellToken{runes: runes[i : i+1], width: rw, space: true})
			start = i + 1
		case rw >= 2:
			appendWord(i)
			tokens = append(tokens, mdCellToken{runes: runes[i : i+1], width: rw})
			start = i + 1
		}
	}
	appendWord(len(runes))

	var lines [][]mdCellRune
	cur := make([]mdCellRune, 0, width)
	curW := 0
	flush := func() {
		for len(cur) > 0 && unicode.IsSpace(cur[len(cur)-1].r) {
			cur = cur[:len(cur)-1]
		}
		lines = append(lines, append([]mdCellRune(nil), cur...))
		cur = cur[:0]
		curW = 0
	}
	for _, tok := range tokens {
		if tok.space {
			if curW == 0 {
				continue
			}
			if curW+tok.width > width {
				flush()
				continue
			}
			cur = append(cur, tok.runes...)
			curW += tok.width
			continue
		}
		if tok.width <= width {
			if curW > 0 && curW+tok.width > width {
				flush()
			}
			cur = append(cur, tok.runes...)
			curW += tok.width
			if curW >= width {
				flush()
			}
			continue
		}
		// A token longer than the column: force a rune-level split.
		if curW > 0 {
			flush()
		}
		for _, mr := range tok.runes {
			rw := runeCellWidth(mr.r)
			if curW > 0 && curW+rw > width {
				flush()
			}
			cur = append(cur, mr)
			curW += rw
			if curW >= width {
				flush()
			}
		}
	}
	if len(cur) > 0 || len(lines) == 0 {
		flush()
	}
	out := make([][]mdSpan, len(lines))
	for i, line := range lines {
		out[i] = markdownCellSpans(line)
	}
	return out
}

// renderMarkdownCell pads one wrapped cell line to width using its column
// alignment. The plain and styled strings have identical visible text.
func renderMarkdownCell(spans []mdSpan, width int, align mdTableAlign, useColor bool) (plain, styled string) {
	plain = markdownSpansPlain(spans)
	left, right := markdownCellPadding(spans, width, align)
	plain = strings.Repeat(" ", left) + plain + strings.Repeat(" ", right)
	styled = strings.Repeat(" ", left) + markdownSpansStyled(spans, useColor) + strings.Repeat(" ", right)
	return plain, styled
}

// markdownCellPadding returns the left/right padding that aligns one wrapped
// cell line inside width display cells. Rendering and link hit regions share
// this calculation so their columns cannot drift apart.
func markdownCellPadding(spans []mdSpan, width int, align mdTableAlign) (left, right int) {
	plain := markdownSpansPlain(spans)
	pad := width - displayWidth(plain)
	if pad < 0 {
		pad = 0
	}
	left, right = 0, pad
	switch align {
	case mdAlignRight:
		left, right = pad, 0
	case mdAlignCenter:
		left = pad / 2
		right = pad - left
	}
	return left, right
}

// markdownSpanLinkRanges projects link-styled spans onto display cells starting
// at startCol. Adjacent runs of the same URL merge into one clickable region.
func markdownSpanLinkRanges(spans []mdSpan, startCol int) []renderedLink {
	var links []renderedLink
	cell := startCol
	for _, sp := range spans {
		for _, r := range sp.text {
			rw := runeCellWidth(r)
			if rw <= 0 {
				continue
			}
			if sp.style.link != "" {
				if n := len(links); n > 0 && links[n-1].url == sp.style.link && links[n-1].col+links[n-1].width == cell {
					links[n-1].width += rw
				} else {
					links = append(links, renderedLink{col: cell, width: rw, url: sp.style.link})
				}
			}
			cell += rw
		}
	}
	return links
}

func markdownBorderStyled(s string, useColor bool) string {
	code := markdownStyleSGR(mdStyle{dim: true}, useColor)
	if code == "" {
		return s
	}
	return code + s + "\x1b[0m"
}

// markdownTableRule builds a top, header-separator or bottom border.
func markdownTableRule(left, mid, right string, widths []int, useColor bool) renderedLog {
	var plain, styled strings.Builder
	plain.WriteString(left)
	styled.WriteString(markdownBorderStyled(left, useColor))
	for i, w := range widths {
		if i > 0 {
			plain.WriteString(mid)
			styled.WriteString(markdownBorderStyled(mid, useColor))
		}
		seg := strings.Repeat("─", w+2)
		plain.WriteString(seg)
		styled.WriteString(markdownBorderStyled(seg, useColor))
	}
	plain.WriteString(right)
	styled.WriteString(markdownBorderStyled(right, useColor))
	return renderedLog{text: plain.String(), styled: styled.String()}
}

// renderMarkdownTableRow draws one logical row in rowHeight physical lines:
// rowHeight is the maximum wrapped line count over its cells. Every physical
// line repeats all column borders, and empty/missing wrapped lines are padded
// with spaces so the right border stays aligned.
func renderMarkdownTableRow(cells []mdTableCell, widths []int, aligns []mdTableAlign, useColor bool) []renderedLog {
	n := len(widths)
	wrapped := make([][][]mdSpan, n)
	height := 1
	for c := 0; c < n; c++ {
		wrapped[c] = wrapMarkdownCell(cells[c].spans, widths[c])
		if len(wrapped[c]) > height {
			height = len(wrapped[c])
		}
	}
	out := make([]renderedLog, 0, height)
	for lineIdx := 0; lineIdx < height; lineIdx++ {
		var plain, styled strings.Builder
		var links []renderedLink
		col := 0
		for c := 0; c < n; c++ {
			var spans []mdSpan
			if lineIdx < len(wrapped[c]) {
				spans = wrapped[c][lineIdx]
			}
			p, s := renderMarkdownCell(spans, widths[c], aligns[c], useColor)
			if c == 0 {
				plain.WriteString("│ ")
				styled.WriteString(markdownBorderStyled("│ ", useColor))
				col += displayWidth("│ ")
			} else {
				plain.WriteString(" │ ")
				styled.WriteString(markdownBorderStyled(" │ ", useColor))
				col += displayWidth(" │ ")
			}
			left, _ := markdownCellPadding(spans, widths[c], aligns[c])
			links = append(links, markdownSpanLinkRanges(spans, col+left)...)
			plain.WriteString(p)
			styled.WriteString(s)
			col += displayWidth(p)
		}
		plain.WriteString(" │")
		styled.WriteString(markdownBorderStyled(" │", useColor))
		out = append(out, renderedLog{text: plain.String(), styled: styled.String(), links: links})
	}
	return out
}

// renderMarkdownTableFallback renders the original Markdown lines (wrapped to
// width) when too many columns would not even fit at the minimum column width.
// This keeps narrow terminals readable without any overflowing table line.
func renderMarkdownTableFallback(t *mdTable, width int, useColor bool) []renderedLog {
	var out []renderedLog
	for _, line := range t.raw {
		spans := []mdSpan{{text: strings.TrimRight(line, " \t"), style: mdStyle{}}}
		out = append(out, renderMarkdownLine(mdLine{spans: spans}, width, useColor)...)
	}
	return out
}

// renderMarkdownTable lays out a parsed table within width display cells.
// Natural column widths are reduced from the widest columns until the total
// (including the one-space padding and three border cells per column) fits;
// cells then wrap so every physical row stays within width. If even the
// minimum column width plus borders cannot fit, it degrades to wrapped source
// lines instead of emitting an overflowing table.
func renderMarkdownTable(t *mdTable, width int, useColor bool) []renderedLog {
	if width < 1 {
		width = 1
	}
	n := len(t.header)
	if n == 0 || len(t.aligns) != n {
		return nil
	}
	natural := make([]int, n)
	for c := 0; c < n; c++ {
		natural[c] = displayWidth(markdownSpansPlain(t.header[c].spans))
	}
	for _, row := range t.rows {
		for c := 0; c < n; c++ {
			if w := displayWidth(markdownSpansPlain(row[c].spans)); w > natural[c] {
				natural[c] = w
			}
		}
	}
	// Total table width = sum(column widths) + 2 padding + borders:
	// "│ " + col + " │ ... │" = sum(widths) + 3*n + 1.
	budget := width - (3*n + 1)
	widths := append([]int(nil), natural...)
	sum := 0
	for _, w := range widths {
		sum += w
	}
	if sum > budget {
		// Columns narrower than markdownTableMinCol already sit at their
		// natural width and are not shrunk further. If even that minimum
		// cannot fit, degrade instead of emitting an overflowing table.
		floor := 0
		for _, w := range widths {
			if w < markdownTableMinCol {
				floor += w
			} else {
				floor += markdownTableMinCol
			}
		}
		if budget < floor {
			return renderMarkdownTableFallback(t, width, useColor)
		}
		for sum > budget {
			widest := -1
			for c := 0; c < n; c++ {
				if widths[c] > markdownTableMinCol && (widest < 0 || widths[c] > widths[widest]) {
					widest = c
				}
			}
			if widest < 0 {
				return renderMarkdownTableFallback(t, width, useColor)
			}
			widths[widest]--
			sum--
		}
	}

	var out []renderedLog
	out = append(out, markdownTableRule("┌", "┬", "┐", widths, useColor))
	out = append(out, renderMarkdownTableRow(t.header, widths, t.aligns, useColor)...)
	out = append(out, markdownTableRule("├", "┼", "┤", widths, useColor))
	for _, row := range t.rows {
		out = append(out, renderMarkdownTableRow(row, widths, t.aligns, useColor)...)
	}
	out = append(out, markdownTableRule("└", "┴", "┘", widths, useColor))
	return out
}
