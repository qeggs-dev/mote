package clientcli

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	gh "github.com/yuin/goldmark/renderer/html"
	xhtml "golang.org/x/net/html"
)

// ---- Markdown -> HTML -> sanitised HTML tree ----
//
// The CLI interactive transcript is rendered through a real HTML middle layer:
//
//   escaped Markdown source
//     -> goldmark + GFM extension (renders HTML; WithUnsafe keeps inline HTML)
//     -> golang.org/x/net/html parser (real HTML5 tokenizer/tree builder)
//     -> whitelist sanitiser (drops dangerous elements/subtrees and all on*/
//        unsafe attributes, validates CSS/URLs and control bytes)
//     -> mdHTMLNode tree -> styled mdSpan/mdLine/mdTable -> ANSI renderedLog
//
// Raw HTML is never written to the terminal: the intermediate markup is only
// consumed by the sanitiser/converter, which emits plain text plus its own SGR.

const (
	mdHTMLMaxSourceBytes      = 1 << 20 // 1 MiB of Markdown per block
	mdHTMLMaxNodes            = 100000
	mdHTMLMaxDepth            = 64
	mdHTMLMaxAttrLen          = 4096
	mdHTMLMaxSubtreeTextBytes = 65536
)

func markdownGoldmark() goldmark.Markdown {
	// A fresh instance avoids sharing parser/renderer scratch state between
	// concurrent TUI renders. GFM supplies tables (with alignment), task lists,
	// strikethrough and autolinks; WithUnsafe lets raw inline/block HTML reach
	// our own sanitiser instead of being replaced by a "raw HTML omitted" note.
	return goldmark.New(
		goldmark.WithExtensions(extension.GFM),
		goldmark.WithRendererOptions(gh.WithUnsafe()),
	)
}

// truncateMarkdownSource enforces the length budget on a rune boundary and
// leaves a visible ellipsis so a model cannot force unbounded HTML parsing.
func truncateMarkdownSource(source string, maxBytes int) string {
	if len(source) <= maxBytes {
		return source
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(source[cut]) {
		cut--
	}
	return source[:cut] + "\n\n…"
}

// markdownHTMLBlockStart reports whether a trimmed line starts a raw HTML block
// (CommonMark HTML block types), and if so returns the terminator that ends it
// before a blank line (for comment/raw-text/foreign tags); an empty end means
// the block ends at the next blank line (type 6/7 block tags such as <div>).
func markdownHTMLBlockStart(trimmed string) (string, bool) {
	if trimmed == "" || trimmed[0] != '<' {
		return "", false
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "<!--"):
		return "-->", true
	case strings.HasPrefix(lower, "<![cdata["):
		return "]]>", true
	case strings.HasPrefix(lower, "<!") || strings.HasPrefix(lower, "<?"):
		return ">", true
	}
	rest := trimmed[1:]
	if strings.HasPrefix(rest, "/") {
		rest = rest[1:]
	}
	if rest == "" || !((rest[0] >= 'a' && rest[0] <= 'z') || (rest[0] >= 'A' && rest[0] <= 'Z')) {
		return "", false
	}
	name := make([]byte, 0, 12)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			name = append(name, c)
			continue
		}
		break
	}
	switch string(name) {
	case "pre", "script", "style", "textarea":
		return "</" + string(name) + ">", true
	}
	return "", true
}

func markdownEscapeLineStart(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return line
	}
	return line[:i] + "\\" + line[i:]
}

// neutralizeUnmatchedBackticksLine keeps the legacy line-oriented code-span
// rule: a backtick run with no same-length closer on its line is literal and
// must not pair with a backtick on a later line (CommonMark code spans may span
// soft line breaks). Escaping each unmatched backtick renders the same visible
// text while stopping goldmark from opening a multi-line code span.
func neutralizeUnmatchedBackticksLine(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var b strings.Builder
	b.Grow(len(line) + 4)
	for i := 0; i < len(line); {
		if line[i] == '\\' && i+1 < len(line) {
			b.WriteString(line[i : i+2])
			i += 2
			continue
		}
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		close := -1
		for j := i + n; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			r := 0
			for j+r < len(line) && line[j+r] == '`' {
				r++
			}
			if r == n {
				close = j
				break
			}
			j += r
		}
		if close >= 0 {
			b.WriteString(line[i : close+n])
			i = close + n
			continue
		}
		for k := 0; k < n; k++ {
			b.WriteString("\\`")
		}
		i += n
	}
	return b.String()
}

func markdownDelimiterLike(s string) bool {
	hasDash := false
	for _, r := range s {
		switch r {
		case '|', ':', '-', ' ', '\t':
			if r == '-' {
				hasDash = true
			}
		default:
			return false
		}
	}
	return hasDash
}

// neutralizeLegacyTableDelimiters keeps the CLI's documented stricter table
// delimiter rule (every cell has at least three dashes, and the delimiter has
// exactly the header column count) while goldmark is still the Markdown parser.
// Goldmark's GFM table parser accepts short delimiters and pads extra delimiter
// cells; escaping the first delimiter character makes goldmark render those
// rows as the legacy paragraph text (the backslash is consumed by Markdown) and
// leaves all valid GFM tables untouched. Fenced/indented code, blockquotes and
// raw HTML blocks are skipped so their literal text is never changed.
func neutralizeLegacyTableDelimiters(source string) string {
	lines := strings.Split(source, "\n")
	var fence markdownFence
	inFence := false
	inHTMLBlock := false
	htmlBlockEnd := ""
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if inFence {
			if isMarkdownFenceClose(line, fence) {
				inFence = false
			}
			continue
		}
		if f, ok := parseMarkdownFenceOpen(line); ok {
			inFence, fence = true, f
			continue
		}
		if inHTMLBlock {
			if htmlBlockEnd != "" {
				if strings.Contains(strings.ToLower(trimmed), htmlBlockEnd) {
					inHTMLBlock, htmlBlockEnd = false, ""
				}
				continue
			}
			if trimmed == "" {
				inHTMLBlock = false
			}
			continue
		}
		if end, ok := markdownHTMLBlockStart(trimmed); ok {
			inHTMLBlock = true
			htmlBlockEnd = end
			if end != "" && strings.Contains(strings.ToLower(trimmed), end) {
				inHTMLBlock, htmlBlockEnd = false, ""
			}
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, ">") {
			continue
		}
		// Do not rewrite indented code-block lines (4+ spaces).
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		if indent >= 4 {
			continue
		}
		// A delimiter row is made only of pipes, colons, dashes and spaces.
		// Any other line is ordinary Markdown/table body text: apply the
		// per-line backtick rule and never escape its leading character.
		if !markdownDelimiterLike(trimmed) {
			lines[i] = neutralizeUnmatchedBackticksLine(line)
			continue
		}
		if i == 0 {
			continue
		}
		prev := lines[i-1]
		prevTrimmed := strings.TrimSpace(prev)
		if prevTrimmed == "" || strings.HasPrefix(prevTrimmed, ">") {
			continue
		}
		header, headerOK := splitMarkdownTableRow(prev)
		if !headerOK {
			continue
		}
		if delim, ok := splitMarkdownTableRow(line); ok {
			if aligns, valid := parseMarkdownTableDelimiter(line); valid && len(aligns) == len(header) && len(delim) == len(header) {
				continue
			}
		}
		// Short/mismatched/junk delimiter: neutralise it so goldmark keeps the
		// legacy paragraph text (the Markdown backslash is not displayed).
		lines[i] = markdownEscapeLineStart(line)
	}
	return strings.Join(lines, "\n")
}

// markdownToHTML is the explicit Markdown -> HTML stage of the CLI renderer.
// It is separated so tests can assert the intermediate is genuine HTML.
func markdownToHTML(source string) (string, error) {
	source = truncateMarkdownSource(source, mdHTMLMaxSourceBytes)
	// Live streams can pause inside raw HTML. Escape raw-HTML openers that are
	// still unterminated at the end of the source so an in-flight <script>,
	// <style>, comment or formatting element cannot swallow or duplicate the
	// text that follows; balanced input is returned unchanged.
	source = tolerantMarkdownHTMLSource(source)
	source = neutralizeLegacyTableDelimiters(source)
	var out strings.Builder
	if err := markdownGoldmark().Convert([]byte(source), &out); err != nil {
		return "", err
	}
	return out.String(), nil
}

// ---- sanitised HTML tree ----

type mdHTMLNodeKind uint8

const (
	mdHTMLDocument mdHTMLNodeKind = iota
	mdHTMLElement
	mdHTMLText
)

// mdHTMLNode is a node of the sanitised HTML tree handed to the ANSI converter.
// Only allowlisted tags and attributes survive; text is already control-safe.
type mdHTMLNode struct {
	kind     mdHTMLNodeKind
	tag      string
	attrs    map[string]string
	text     string
	children []*mdHTMLNode
}

// markdownDroppedHTMLTags are omitted together with their entire subtree.
// script/style/iframe/object/embed/template and the other raw-text/foreign
// containers must never contribute text or markup. head would carry title,
// base, link and meta. Media tags are dropped because a terminal cannot play
// them and their fallbacks are not meaningful transcript text.
var markdownDroppedHTMLTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true, "embed": true,
	"template": true, "noscript": true, "noembed": true, "noframes": true,
	"xmp": true, "plaintext": true, "title": true, "textarea": true,
	"svg": true, "math": true, "canvas": true, "applet": true,
	"frame": true, "frameset": true, "head": true, "link": true, "meta": true,
	"base": true, "basefont": true, "bgsound": true, "param": true,
	"track": true, "source": true, "picture": true, "audio": true, "video": true,
}

// markdownVoidHTMLTags are allowed empty elements. input is special-cased:
// only the checkbox form emitted by GFM task lists / raw checkbox markup is kept
// (as a marker for list items); all other inputs are dropped.
var markdownVoidHTMLTags = map[string]bool{
	"br": true, "hr": true, "wbr": true, "input": true, "img": true,
}

type mdSanitizeState struct {
	nodes     int
	maxNodes  int
	truncated bool
}

func htmlAttrValue(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

// safeMarkdownHref allows only http(s) and mailto URLs. Dangerous schemes
// (javascript:, data:, vbscript:), relative URLs and any control characters
// are rejected, so the attribute is absent from the sanitised tree.
func safeMarkdownHref(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > mdHTMLMaxAttrLen {
		return "", false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return "", false
		}
	}
	lower := strings.ToLower(v)
	switch {
	case strings.HasPrefix(lower, "http://") && len(v) > len("http://"):
		return v, true
	case strings.HasPrefix(lower, "https://") && len(v) > len("https://"):
		return v, true
	case strings.HasPrefix(lower, "mailto:") && len(v) > len("mailto:"):
		return v, true
	}
	return "", false
}

// sanitizeHTMLText decodes/keeps printable text but neutralises every terminal
// control that can come from HTML character references (for example &#27;).
// Newlines are preserved as block line breaks; tabs expand to four spaces.
func sanitizeHTMLText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t':
			b.WriteString("    ")
		case r == '\r':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanitizeMarkdownHTMLAttrs keeps only the small attribute whitelist. All on*
// event attributes, unknown attributes and namespaced attributes are ignored.
func sanitizeMarkdownHTMLAttrs(tag string, attrs []xhtml.Attribute) map[string]string {
	var out map[string]string
	set := func(k, v string) {
		if out == nil {
			out = make(map[string]string, 4)
		}
		out[k] = v
	}
	for _, a := range attrs {
		if a.Namespace != "" {
			continue
		}
		key := strings.ToLower(a.Key)
		if key == "" || strings.HasPrefix(key, "on") {
			continue
		}
		val := a.Val
		switch key {
		case "style":
			if len(val) <= mdHTMLMaxStyleLen {
				if clean := sanitizeHTMLStyle(val); clean != "" {
					set("style", clean)
				}
			}
		case "href":
			if tag == "a" {
				if safe, ok := safeMarkdownHref(val); ok {
					set("href", safe)
				}
			}
		case "src":
			// Only http(s) image sources are kept, and only to display an alt-text
			// link label; the renderer never fetches an image.
			if tag == "img" {
				if safe, ok := safeMarkdownHref(val); ok {
					lower := strings.ToLower(safe)
					if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
						set("src", safe)
					}
				}
			}
		case "alt":
			if tag == "img" {
				alt := strings.TrimSpace(sanitizeDisplayLine(val))
				if alt != "" {
					set("alt", truncateDisplay(alt, 512))
				}
			}
		case "color", "bgcolor":
			if len(val) <= 64 {
				if _, _, ok := parseHTMLColor(val); ok {
					set(key, strings.TrimSpace(val))
				}
			}
		case "align":
			switch strings.ToLower(strings.TrimSpace(val)) {
			case "left", "center", "right":
				set("align", strings.ToLower(strings.TrimSpace(val)))
			}
		case "start":
			if tag == "ol" {
				if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= -1000000 && n <= 1000000 {
					set("start", strconv.Itoa(n))
				}
			}
		case "value":
			if tag == "li" {
				if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= -1000000 && n <= 1000000 {
					set("value", strconv.Itoa(n))
				}
			}
		case "type":
			if tag == "input" && strings.EqualFold(strings.TrimSpace(val), "checkbox") {
				set("type", "checkbox")
			}
		case "checked", "disabled":
			if tag == "input" {
				set(key, "")
			}
		}
	}
	return out
}

// sanitizeHTMLSubtreeText flattens an over-deep subtree iteratively (no
// recursion) into plain control-safe text, still skipping dangerous subtrees.
func sanitizeHTMLSubtreeText(n *xhtml.Node, state *mdSanitizeState) string {
	var b strings.Builder
	stack := make([]*xhtml.Node, 0, 32)
	for c := n.LastChild; c != nil; c = c.PrevSibling {
		stack = append(stack, c)
	}
	truncated := false
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch cur.Type {
		case xhtml.TextNode:
			if b.Len() >= mdHTMLMaxSubtreeTextBytes {
				truncated = true
				break
			}
			b.WriteString(sanitizeHTMLText(cur.Data))
		case xhtml.ElementNode:
			tag := strings.ToLower(cur.Data)
			if markdownDroppedHTMLTags[tag] {
				continue
			}
			if tag == "br" {
				b.WriteByte('\n')
				continue
			}
			for c := cur.LastChild; c != nil; c = c.PrevSibling {
				stack = append(stack, c)
			}
		}
	}
	if truncated {
		b.WriteString("…")
	}
	return b.String()
}

func (st *mdSanitizeState) appendSanitizedChildren(src *xhtml.Node, dst *mdHTMLNode, depth int) {
	for c := src.FirstChild; c != nil; c = c.NextSibling {
		if st.nodes >= st.maxNodes {
			st.truncated = true
			return
		}
		if node := st.sanitizeNode(c, depth); node != nil {
			dst.children = append(dst.children, node)
		}
	}
}

func (st *mdSanitizeState) sanitizeNode(n *xhtml.Node, depth int) *mdHTMLNode {
	switch n.Type {
	case xhtml.TextNode:
		text := sanitizeHTMLText(n.Data)
		if text == "" {
			return nil
		}
		st.nodes++
		return &mdHTMLNode{kind: mdHTMLText, text: text}
	case xhtml.DocumentNode:
		out := &mdHTMLNode{kind: mdHTMLDocument}
		st.appendSanitizedChildren(n, out, depth)
		return out
	case xhtml.ElementNode:
		tag := strings.ToLower(n.Data)
		if markdownDroppedHTMLTags[tag] {
			return nil
		}
		if tag == "input" && !strings.EqualFold(strings.TrimSpace(htmlAttrValue(n, "type")), "checkbox") {
			return nil
		}
		st.nodes++
		out := &mdHTMLNode{kind: mdHTMLElement, tag: tag, attrs: sanitizeMarkdownHTMLAttrs(tag, n.Attr)}
		if markdownVoidHTMLTags[tag] {
			return out
		}
		if depth >= mdHTMLMaxDepth {
			if text := sanitizeHTMLSubtreeText(n, st); text != "" {
				out.children = []*mdHTMLNode{{kind: mdHTMLText, text: text}}
			}
			return out
		}
		st.appendSanitizedChildren(n, out, depth+1)
		return out
	}
	return nil
}

// parseSanitizedMarkdownHTML parses the Markdown-generated HTML with the HTML5
// parser and returns the sanitised tree. It enforces node/depth/attribute budgets.
func parseSanitizedMarkdownHTML(markup string) *mdHTMLNode {
	doc, err := xhtml.Parse(strings.NewReader(markup))
	if err != nil || doc == nil {
		return &mdHTMLNode{kind: mdHTMLDocument}
	}
	st := &mdSanitizeState{maxNodes: mdHTMLMaxNodes}
	root := &mdHTMLNode{kind: mdHTMLDocument}
	st.appendSanitizedChildren(doc, root, 0)
	if st.truncated {
		root.children = append(root.children, &mdHTMLNode{kind: mdHTMLText, text: "…"})
	}
	return root
}
