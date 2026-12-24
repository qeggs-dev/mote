package clientcli

import (
	"strings"
	"unicode"
)

// editBuffer is the prompt editor's text plus a rune cursor position. Keeping
// the whole prompt in one rune slice makes multiline editing, word motions and
// undo snapshots straightforward.
type editBuffer struct {
	text []rune
	pos  int
}

func newEditBuffer() editBuffer { return editBuffer{} }

func editBufferFromString(s string) editBuffer {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	t := []rune(s)
	return editBuffer{text: t, pos: len(t)}
}

func (b *editBuffer) clone() editBuffer {
	return editBuffer{text: append([]rune(nil), b.text...), pos: b.pos}
}

func (b *editBuffer) String() string { return string(b.text) }

func (b *editBuffer) setText(s string) {
	*b = editBufferFromString(s)
}

func (b *editBuffer) clamp() {
	if b.pos < 0 {
		b.pos = 0
	}
	if b.pos > len(b.text) {
		b.pos = len(b.text)
	}
}

func (b *editBuffer) insertRune(r rune) {
	if b.pos < 0 {
		b.pos = 0
	}
	if b.pos > len(b.text) {
		b.pos = len(b.text)
	}
	b.text = append(b.text, 0)
	copy(b.text[b.pos+1:], b.text[b.pos:])
	b.text[b.pos] = r
	b.pos++
}

func (b *editBuffer) insertText(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	rs := []rune(s)
	if len(rs) == 0 {
		return
	}
	tail := append([]rune(nil), b.text[b.pos:]...)
	b.text = append(b.text[:b.pos], rs...)
	b.text = append(b.text, tail...)
	b.pos += len(rs)
}

// backspace deletes the rune before the cursor, joining lines at column zero.
func (b *editBuffer) backspace() bool {
	if b.pos <= 0 {
		return false
	}
	b.text = append(b.text[:b.pos-1], b.text[b.pos:]...)
	b.pos--
	return true
}

// deleteForward deletes the rune at the cursor, joining the next line at EOL.
func (b *editBuffer) deleteForward() bool {
	if b.pos >= len(b.text) {
		return false
	}
	b.text = append(b.text[:b.pos], b.text[b.pos+1:]...)
	return true
}

func (b *editBuffer) moveLeft() bool {
	if b.pos <= 0 {
		return false
	}
	b.pos--
	return true
}

func (b *editBuffer) moveRight() bool {
	if b.pos >= len(b.text) {
		return false
	}
	b.pos++
	return true
}

// lineBounds returns the rune bounds of the logical line containing pos. The
// newline that ends the line is not part of the bounds.
func lineBounds(text []rune, pos int) (start, end int) {
	if pos < 0 {
		pos = 0
	}
	if pos > len(text) {
		pos = len(text)
	}
	start = pos
	for start > 0 && text[start-1] != '\n' {
		start--
	}
	end = pos
	for end < len(text) && text[end] != '\n' {
		end++
	}
	return start, end
}

func (b *editBuffer) lineBounds() (start, end int) {
	return lineBounds(b.text, b.pos)
}

func (b *editBuffer) home() { b.pos, _ = b.lineBounds() }

func (b *editBuffer) end() { _, b.pos = b.lineBounds() }

func (b *editBuffer) firstNonBlank() {
	start, end := b.lineBounds()
	i := start
	for i < end && (b.text[i] == ' ' || b.text[i] == '\t') {
		i++
	}
	b.pos = i
}

// lineNumber returns the 1-based logical line of the cursor and the total
// number of logical lines.
func (b *editBuffer) lineNumber() (line, total int) {
	line, total = 1, 1
	for i, r := range b.text {
		if r == '\n' {
			total++
			if i < b.pos {
				line++
			}
		}
	}
	return line, total
}

func (b *editBuffer) col() int {
	start, _ := b.lineBounds()
	return b.pos - start + 1
}

// deleteRange removes text[start:end] and returns the deleted runes.
func (b *editBuffer) deleteRange(start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(b.text) {
		end = len(b.text)
	}
	if start >= end {
		return ""
	}
	cut := string(b.text[start:end])
	b.text = append(b.text[:start], b.text[end:]...)
	b.pos = start
	return cut
}

// deleteToLineEnd is Ctrl+K: delete from the cursor to the end of the logical
// line (not including the newline).
func (b *editBuffer) deleteToLineEnd() string {
	_, end := b.lineBounds()
	return b.deleteRange(b.pos, end)
}

// deleteToLineStart is Ctrl+U. At column zero it removes the previous line and
// its newline, allowing a repeated Ctrl+U to clear across lines.
func (b *editBuffer) deleteToLineStart() string {
	start, _ := b.lineBounds()
	if b.pos > start {
		return b.deleteRange(start, b.pos)
	}
	if start == 0 {
		return ""
	}
	prevStart := start - 1
	for prevStart > 0 && b.text[prevStart-1] != '\n' {
		prevStart--
	}
	return b.deleteRange(prevStart, b.pos)
}

// deleteWordBack is Ctrl+W: delete back to the previous whitespace, crossing
// line boundaries. Punctuation stays attached to the word.
func (b *editBuffer) deleteWordBack() string {
	i := b.pos
	for i > 0 && unicode.IsSpace(b.text[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(b.text[i-1]) {
		i--
	}
	return b.deleteRange(i, b.pos)
}

// deleteWordForward is Alt+D: delete through the end of the word at or after
// the cursor. It is also used by the normal-mode "dw" operator.
func (b *editBuffer) deleteWordForward() string {
	n := len(b.text)
	i := b.pos
	for i < n && wordClass(b.text[i]) == 0 {
		i++
	}
	if i < n {
		c := wordClass(b.text[i])
		for i < n && wordClass(b.text[i]) == c {
			i++
		}
	}
	return b.deleteRange(b.pos, i)
}

func wordClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
		return 1
	}
	return 2
}

// nextWord is Vim's w: move to the start of the next word.
func nextWord(text []rune, pos int) int {
	n := len(text)
	i := pos
	if i >= n {
		return n
	}
	if c := wordClass(text[i]); c != 0 {
		for i < n && wordClass(text[i]) == c {
			i++
		}
	}
	for i < n && wordClass(text[i]) == 0 {
		i++
	}
	return i
}

// wordEnd is Vim's e: move to the last rune of the current or next word.
func wordEnd(text []rune, pos int) int {
	n := len(text)
	if n == 0 {
		return 0
	}
	i := pos
	if i < n {
		i++
	}
	for i < n && wordClass(text[i]) == 0 {
		i++
	}
	if i >= n {
		return n - 1
	}
	c := wordClass(text[i])
	for i+1 < n && wordClass(text[i+1]) == c {
		i++
	}
	return i
}

// prevWord is Vim's b: move to the start of the previous word.
func prevWord(text []rune, pos int) int {
	i := pos
	if i <= 0 {
		return 0
	}
	i--
	for i > 0 && wordClass(text[i]) == 0 {
		i--
	}
	if wordClass(text[i]) == 0 {
		return 0
	}
	c := wordClass(text[i])
	for i > 0 && wordClass(text[i-1]) == c {
		i--
	}
	return i
}

// promptRow is a visible, wrapped segment of the prompt. start and end are
// absolute rune offsets into editBuffer.text; the newline that ends a logical
// line is not included in any row.
type promptRow struct {
	start, end int
}

// promptRows wraps the prompt for rendering. contentWidth is the number of
// columns available for text (after the two-column prompt prefix). One column
// is kept free so a block cursor can sit after the last character of a line.
func promptRows(b *editBuffer, contentWidth int) []promptRow {
	wrapWidth := contentWidth - 1
	if wrapWidth < 1 {
		wrapWidth = 1
	}
	text := b.text
	rows := make([]promptRow, 0, 4)
	lineStart := 0
	for {
		lineEnd := lineStart
		for lineEnd < len(text) && text[lineEnd] != '\n' {
			lineEnd++
		}
		if lineStart == lineEnd {
			rows = append(rows, promptRow{lineStart, lineStart})
		} else {
			start := lineStart
			for start < lineEnd {
				w := 0
				i := start
				for i < lineEnd {
					cw := runeCellWidth(text[i])
					if i > start && w+cw > wrapWidth {
						break
					}
					w += cw
					i++
					if w >= wrapWidth {
						break
					}
				}
				rows = append(rows, promptRow{start, i})
				start = i
			}
		}
		if lineEnd >= len(text) {
			break
		}
		lineStart = lineEnd + 1
	}
	return rows
}

// rowIndexForPos returns the wrapped row containing pos. When pos is exactly on
// a wrap boundary or a newline, the later row is chosen (the cursor sits at the
// start of the next visual row); at the end of a logical line the last row is
// chosen.
func rowIndexForPos(rows []promptRow, pos int) int {
	idx := 0
	for i := range rows {
		if rows[i].start <= pos {
			idx = i
		} else {
			break
		}
	}
	return idx
}

// cursorX returns the 0-based display column of the cursor inside its row.
func cursorX(b *editBuffer, rows []promptRow, idx int) int {
	if idx < 0 || idx >= len(rows) {
		return 0
	}
	r := rows[idx]
	if b.pos <= r.start {
		return 0
	}
	end := b.pos
	if end > r.end {
		end = r.end
	}
	return displayWidth(string(b.text[r.start:end]))
}

// moveVisual moves the cursor one wrapped row up or down. goalX is the desired
// column (-1 means "derive it from the current cursor"). It returns the new row
// index and the goal column to keep for repeated motion.
func moveVisual(b *editBuffer, rows []promptRow, idx, dir, goalX int) (newIdx, newGoal int, moved bool) {
	target := idx + dir
	if target < 0 || target >= len(rows) {
		return idx, goalX, false
	}
	if goalX < 0 {
		goalX = cursorX(b, rows, idx)
	}
	r := rows[target]
	pos := r.end
	w := 0
	for i := r.start; i < r.end; i++ {
		cw := runeCellWidth(b.text[i])
		if w+cw > goalX {
			pos = i
			break
		}
		w += cw
	}
	b.pos = pos
	return target, goalX, true
}
