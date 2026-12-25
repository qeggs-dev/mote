package clientcli

import (
	"bytes"
	"sort"
	"strings"
)

// Live Markdown tolerance for raw HTML at a chunk boundary.
//
// goldmark + the HTML5 parser are fine with incomplete Markdown syntax (an
// unclosed **, `, [, fence or table delimiter simply stays literal and becomes
// styled once its closer arrives). Raw HTML is different: an unterminated
// <script>/<style>/<svg>/<!-- comment can swallow every following character,
// and an unclosed formatting element (<a>, <b>, ...) triggers the HTML5
// adoption-agency algorithm, which clones the element and renders duplicated
// trailing rows. Both are legitimate at a live stream boundary, so the
// renderer escapes only the offending '<' of an opener that is still unclosed
// at the end of the current source. Once the closer arrives the source is
// balanced again and the normal styled path runs, so complete input is never
// altered and the live result always matches one-shot renderMarkdown on the
// same accumulated text.

var markdownHTMLVoidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// markdownHTMLFormattingElements is the HTML5 active-formatting-element set
// (the tags the adoption agency algorithm may reconstruct after a block ends).
var markdownHTMLFormattingElements = map[string]bool{
	"a": true, "b": true, "big": true, "code": true, "em": true,
	"font": true, "i": true, "nobr": true, "s": true, "small": true,
	"strike": true, "strong": true, "tt": true, "u": true,
}

// markdownHTMLRawContainers are elements whose unclosed form makes the HTML
// parser/sanitiser drop every following character (raw-text elements, foreign
// content and containers the sanitiser removes as a subtree).
var markdownHTMLRawContainers = map[string]bool{
	"script": true, "style": true, "textarea": true, "title": true,
	"xmp": true, "iframe": true, "noembed": true, "noframes": true,
	"plaintext": true, "noscript": true, "svg": true, "math": true,
	"template": true, "object": true, "applet": true, "canvas": true,
	"head": true, "video": true, "audio": true, "picture": true,
	"frameset": true,
}

// markdownHTMLScan is the result of scanning one Markdown segment for raw HTML
// tokens outside fenced/inline code. balanced is false when an element, raw
// container or comment is still open at the end of the segment. escapes lists
// the byte offsets of '<' bytes that tolerant live rendering should escape.
type markdownHTMLScan struct {
	balanced bool
	escapes  []int
}

func maskMarkdownByteRange(buf []byte, start, end int) {
	if start < 0 {
		start = 0
	}
	if end > len(buf) {
		end = len(buf)
	}
	for i := start; i < end; i++ {
		if buf[i] != '\n' {
			buf[i] = ' '
		}
	}
}

// maskInlineCodeSpans blanks matched code spans on one source line so '<'
// inside `inline code` is never mistaken for raw HTML.
func maskInlineCodeSpans(buf []byte, start, end int) {
	for i := start; i < end; {
		if buf[i] == '\\' {
			i += 2
			continue
		}
		if buf[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < end && buf[i+n] == '`' {
			n++
		}
		close := -1
		for j := i + n; j < end; {
			if buf[j] != '`' {
				j++
				continue
			}
			r := 0
			for j+r < end && buf[j+r] == '`' {
				r++
			}
			if r == n {
				close = j
				break
			}
			j += r
		}
		if close < 0 {
			i += n
			continue
		}
		maskMarkdownByteRange(buf, i, close+n)
		i = close + n
	}
}

// maskMarkdownCodeRegions returns a copy of source with fenced code blocks and
// inline code spans blanked out (same byte length, newlines preserved). The
// fence detection mirrors neutralizeLegacyTableDelimiters so both passes agree
// about what is literal code.
func maskMarkdownCodeRegions(source string) []byte {
	masked := []byte(source)
	lines := splitMDSourceLines(source)
	inFence := false
	var fence markdownFence
	for _, ln := range lines {
		line := source[ln.start:ln.end]
		if inFence {
			maskMarkdownByteRange(masked, ln.start, ln.end)
			if isMarkdownFenceClose(line, fence) {
				inFence = false
			}
			continue
		}
		if f, ok := parseMarkdownFenceOpen(line); ok {
			maskMarkdownByteRange(masked, ln.start, ln.end)
			inFence, fence = true, f
			continue
		}
		maskInlineCodeSpans(masked, ln.start, ln.end)
	}
	return masked
}

func asciiTagAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func asciiTagNameByte(b byte) bool {
	return asciiTagAlpha(b) || (b >= '0' && b <= '9') || b == '-'
}

func asciiTagSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// findHTMLClosingTag looks for </name ...> in the masked source starting at
// from. It is a byte scan over the already-lowercased tag name; raw container
// contents are never parsed as tags (HTML raw-text semantics).
func findHTMLClosingTag(s []byte, from int, name string) (start, end int) {
	for i := from; i+2+len(name) <= len(s); i++ {
		if s[i] != '<' || s[i+1] != '/' {
			continue
		}
		match := true
		for k := 0; k < len(name); k++ {
			if asciiLowerByte(s[i+2+k]) != name[k] {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		k := i + 2 + len(name)
		if k >= len(s) || (!asciiTagSpace(s[k]) && s[k] != '>') {
			continue
		}
		for k < len(s) && s[k] != '>' {
			k++
		}
		if k >= len(s) {
			return -1, -1
		}
		return i, k + 1
	}
	return -1, -1
}

// scanMarkdownRawHTML tokenises raw HTML outside code regions. It is used both
// for the cache's safe-freeze check (balanced) and for tolerant live rendering
// (escapes).
func scanMarkdownRawHTML(segment string) markdownHTMLScan {
	masked := maskMarkdownCodeRegions(segment)
	type openElement struct {
		name  string
		start int
	}
	var stack []openElement
	res := markdownHTMLScan{balanced: true}
	for i := 0; i < len(masked); {
		c := masked[i]
		if c == '\\' {
			i += 2
			continue
		}
		if c != '<' {
			i++
			continue
		}
		// Comment: ends at the first --> or consumes the whole remainder.
		if bytes.HasPrefix(masked[i:], []byte("<!--")) {
			close := bytes.Index(masked[i+4:], []byte("-->"))
			if close < 0 {
				res.balanced = false
				res.escapes = append(res.escapes, i)
				break
			}
			i += 4 + close + 3
			continue
		}
		if bytes.HasPrefix(masked[i:], []byte("<!")) || bytes.HasPrefix(masked[i:], []byte("<?")) {
			j := bytes.IndexByte(masked[i:], '>')
			if j < 0 {
				res.balanced = false
				break
			}
			i += j + 1
			continue
		}
		j := i + 1
		closing := false
		if j < len(masked) && masked[j] == '/' {
			closing = true
			j++
		}
		nameStart := j
		if j >= len(masked) || !asciiTagAlpha(masked[j]) {
			i++
			continue
		}
		for j < len(masked) && asciiTagNameByte(masked[j]) {
			j++
		}
		name := strings.ToLower(string(masked[nameStart:j]))
		if j < len(masked) && !asciiTagSpace(masked[j]) && masked[j] != '>' && masked[j] != '/' {
			// <https://...> or <user@host>: an autolink / literal text, not a tag.
			i++
			continue
		}
		k := j
		var quote byte
		for k < len(masked) {
			ch := masked[k]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				k++
				continue
			}
			if ch == '"' || ch == '\'' {
				quote = ch
				k++
				continue
			}
			if ch == '>' {
				break
			}
			k++
		}
		if k >= len(masked) {
			// Incomplete tag with no '>' at all; goldmark already treats it as
			// literal text (for example a trailing <span or <a href="...").
			i++
			continue
		}
		selfClose := k > i && masked[k-1] == '/'
		tagStart := i
		i = k + 1
		if closing {
			for s := len(stack) - 1; s >= 0; s-- {
				if stack[s].name == name {
					stack = stack[:s]
					break
				}
			}
			continue
		}
		if markdownHTMLVoidElements[name] {
			continue
		}
		if markdownHTMLRawContainers[name] {
			// HTML5 ignores a trailing slash on HTML elements (script/style keep
			// consuming until their end tag); only foreign svg/math honour it.
			if selfClose && (name == "svg" || name == "math") {
				continue
			}
			_, closeEnd := findHTMLClosingTag(masked, i, name)
			if closeEnd < 0 {
				res.balanced = false
				res.escapes = append(res.escapes, tagStart)
				break
			}
			i = closeEnd
			continue
		}
		stack = append(stack, openElement{name: name, start: tagStart})
	}
	if len(stack) > 0 {
		res.balanced = false
		for _, o := range stack {
			if markdownHTMLFormattingElements[o.name] {
				res.escapes = append(res.escapes, o.start)
			}
		}
	}
	return res
}

// tolerantMarkdownHTMLSource escapes the '<' of raw HTML openers that are
// still unterminated at the end of source. Closed input is returned byte for
// byte unchanged.
func tolerantMarkdownHTMLSource(source string) string {
	scan := scanMarkdownRawHTML(source)
	if len(scan.escapes) == 0 {
		return source
	}
	sort.Ints(scan.escapes)
	var b strings.Builder
	b.Grow(len(source) + len(scan.escapes)*3)
	prev := 0
	for _, at := range scan.escapes {
		if at < prev || at >= len(source) || source[at] != '<' {
			continue
		}
		b.WriteString(source[prev:at])
		b.WriteString("&lt;")
		prev = at + 1
	}
	b.WriteString(source[prev:])
	return b.String()
}
