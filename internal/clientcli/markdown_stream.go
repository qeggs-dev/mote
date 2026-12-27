package clientcli

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// markdownStreamCache renders the live (in-flight) assistant Markdown
// incrementally.
//
// The live document is split into a frozen prefix and a volatile tail. The
// frozen prefix is made of top-level blocks that are provably self-contained:
// they end at a blank line, the next block starts at column zero (so a list,
// indented code, blockquote or fenced/HTML block cannot continue across the
// boundary) and the prefix carries no unbalanced raw HTML or link reference
// definitions. Only then is the prefix output independent of any future text.
// Everything after that boundary is the tail and is re-rendered from scratch
// on every update: open tables (column widths and row heights depend on every
// row), paragraphs that a following setext underline could turn into a
// heading, an unclosed fence, an open HTML block, unclosed emphasis/links, or
// any other construct that can still rewrite earlier rows.
//
// When new text makes a deeper boundary safe, only the newly frozen slice is
// rendered once and appended to the cached prefix rows. A rollback (the new
// source no longer starts with the frozen bytes) discards the prefix. The
// cache key is (sanitized source prefix, width, useColor).
type markdownStreamStats struct {
	Updates            int
	FullRenders        int
	StableRenders      int
	TailRenders        int
	StableBytes        int
	TailBytes          int
	ReusedStableBytes  int
	ReusedUpdates      int
	CacheHits          int
	Resets             int
	DisabledForLinkRef bool
}

type markdownStreamCache struct {
	width      int
	useColor   bool
	ready      bool
	src        string // sanitized source of the last render
	stableLen  int
	stableSrc  string // frozen prefix bytes, equal to src[:stableLen]
	stableRows []renderedLog
	rows       []renderedLog
	disabled   bool
	stats      markdownStreamStats
}

// trimIncompleteUTF8Suffix holds back a trailing partial UTF-8 rune so a byte-
// level chunk split (for example in the middle of a CJK or emoji sequence)
// never feeds invalid bytes to goldmark and never flickers a replacement glyph.
// The bytes stay in liveState.content and render as soon as they are complete.
func trimIncompleteUTF8Suffix(s string) string {
	if s == "" || utf8.ValidString(s) {
		return s
	}
	// Walk back over at most three continuation bytes to the leading byte.
	i := len(s) - 1
	for i > 0 && len(s)-i < 4 && !utf8.RuneStart(s[i]) {
		i--
	}
	if utf8.RuneStart(s[i]) && !utf8.FullRuneInString(s[i:]) {
		return s[:i]
	}
	return s
}

type mdSourceLine struct {
	start int // byte offset of the first byte of the line
	end   int // byte offset of the newline (or len(src))
}

func splitMDSourceLines(source string) []mdSourceLine {
	lines := make([]mdSourceLine, 0, strings.Count(source, "\n")+1)
	start := 0
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			lines = append(lines, mdSourceLine{start: start, end: i})
			start = i + 1
		}
	}
	lines = append(lines, mdSourceLine{start: start, end: len(source)})
	return lines
}

// markdownHasLinkReferenceDefinition conservatively detects a link reference
// definition line. Definitions affect link parsing anywhere in the document,
// so a document containing one falls back to full rendering (still correct,
// just without prefix reuse). False positives only cost performance.
func markdownHasLinkReferenceDefinition(segment string) bool {
	for _, ln := range splitMDSourceLines(segment) {
		line := segment[ln.start:ln.end]
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) > 3 || !strings.HasPrefix(trimmed, "[") {
			continue
		}
		if idx := strings.Index(trimmed, "]:"); idx > 1 {
			return true
		}
	}
	return false
}

// markdownSafeStreamStart reports whether line (which follows a blank line) can
// start a fresh top-level block at column zero without being able to continue
// the previous block. Lists (their loose/tight parse spans blank lines), block
// quotes and indented continuation all fail this test.
func markdownSafeStreamStart(line string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '>' {
		return false
	}
	if _, ok := parseMarkdownListItem(line); ok {
		return false
	}
	return true
}

// markdownStableBoundary returns the largest byte offset b in (from, len(src)]
// such that src[:b] is a self-contained prefix that no future appended text can
// change, or from when no such boundary exists yet. src[from:] is scanned from
// a top-level block boundary; the caller already froze src[:from].
func markdownStableBoundary(src string, from int) int {
	if from < 0 {
		from = 0
	}
	if from >= len(src) {
		return from
	}
	lines := splitMDSourceLines(src)
	startIdx := sort.Search(len(lines), func(i int) bool { return lines[i].start >= from })
	if startIdx >= len(lines) {
		return from
	}
	// Mark lines that live inside fenced code or an HTML block. A boundary
	// candidate there is never a top-level block start.
	guarded := make([]bool, len(lines))
	inFence := false
	var fence markdownFence
	inHTML := false
	htmlEnd := ""
	for i := startIdx; i < len(lines); i++ {
		ln := lines[i]
		line := src[ln.start:ln.end]
		trimmed := strings.TrimSpace(line)
		if inFence {
			guarded[i] = true
			if isMarkdownFenceClose(line, fence) {
				inFence = false
			}
			continue
		}
		if inHTML {
			guarded[i] = true
			if htmlEnd == "" {
				if trimmed == "" {
					inHTML = false
				}
			} else if strings.Contains(strings.ToLower(trimmed), htmlEnd) {
				inHTML, htmlEnd = false, ""
			}
			continue
		}
		if f, ok := parseMarkdownFenceOpen(line); ok {
			guarded[i] = true
			inFence, fence = true, f
			continue
		}
		if end, ok := markdownHTMLBlockStart(trimmed); ok {
			guarded[i] = true
			inHTML, htmlEnd = true, end
			if end != "" && strings.Contains(strings.ToLower(trimmed), end) {
				inHTML, htmlEnd = false, ""
			}
			continue
		}
	}
	best := from
	prevBlank := false
	for i := startIdx; i < len(lines); i++ {
		ln := lines[i]
		line := src[ln.start:ln.end]
		if strings.TrimSpace(line) == "" {
			prevBlank = true
			continue
		}
		if prevBlank && !guarded[i] && markdownSafeStreamStart(line) && ln.start > best {
			seg := src[from:ln.start]
			if !markdownHasLinkReferenceDefinition(seg) && scanMarkdownRawHTML(seg).balanced {
				best = ln.start
			}
		}
		prevBlank = false
	}
	return best
}

func appendMarkdownStreamRows(out, rows []renderedLog) []renderedLog {
	if len(rows) == 0 {
		return out
	}
	if len(out) == 0 {
		return append(make([]renderedLog, 0, len(rows)), rows...)
	}
	res := make([]renderedLog, 0, len(out)+1+len(rows))
	res = append(res, out...)
	res = append(res, renderedLog{})
	res = append(res, rows...)
	return res
}

// renderedLogEmpty reports whether row carries no visible text, styling or
// link metadata. It replaces struct equality now that renderedLog holds a
// slice and is no longer comparable.
func renderedLogEmpty(row renderedLog) bool {
	return row.text == "" && row.styled == "" && row.kind == logPlain && len(row.links) == 0
}

func (c *markdownStreamCache) resetLocked() {
	c.stableLen = 0
	c.stableSrc = ""
	c.stableRows = nil
	c.disabled = false
}

// render returns the ANSI rows for source at width using the stable-prefix
// cache. The returned slice is owned by the cache and must be treated as
// read-only.
func (c *markdownStreamCache) render(source string, width int, useColor bool) []renderedLog {
	if width < 1 {
		width = 1
	}
	if !c.ready || c.width != width || c.useColor != useColor {
		if c.ready {
			c.stats.Resets++
		}
		c.width, c.useColor = width, useColor
		c.ready = true
		c.src = ""
		c.rows = nil
		c.resetLocked()
	}
	source = trimIncompleteUTF8Suffix(source)
	if c.src == source && c.rows != nil {
		c.stats.CacheHits++
		return c.rows
	}
	c.stats.Updates++
	if c.stableLen > 0 && !strings.HasPrefix(source, c.stableSrc) {
		// Rollback / rewrite: the frozen prefix is no longer part of the
		// document, so discard it and fall back to a full render.
		c.stats.Resets++
		c.resetLocked()
	}
	if markdownHasLinkReferenceDefinition(source) {
		// Reference definitions are document-global; disable prefix reuse for
		// this document until the content is reset/rolled back.
		if !c.disabled {
			c.stats.Resets++
			c.disabled = true
			c.stableLen = 0
			c.stableSrc = ""
			c.stableRows = nil
		}
		rows := renderMarkdownWithColor(source, width, useColor)
		c.stats.FullRenders++
		c.stats.DisabledForLinkRef = true
		c.src = source
		c.rows = rows
		return rows
	}
	if c.disabled {
		// Defensive: only reachable after a prefix check reset re-enables.
		c.disabled = false
	}
	if end := markdownStableBoundary(source, c.stableLen); end > c.stableLen {
		seg := source[c.stableLen:end]
		if strings.TrimSpace(seg) != "" {
			rows := renderMarkdownWithColor(seg, width, useColor)
			c.stableRows = appendMarkdownStreamRows(c.stableRows, rows)
			c.stats.StableRenders++
			c.stats.StableBytes += len(seg)
		}
		c.stableLen = end
		c.stableSrc = source[:end]
	}
	var rows []renderedLog
	tail := source[c.stableLen:]
	if strings.TrimSpace(tail) != "" {
		tailRows := renderMarkdownWithColor(tail, width, useColor)
		c.stats.TailRenders++
		c.stats.TailBytes += len(tail)
		// A lone empty row is renderMarkdown's "document produced nothing"
		// placeholder (for example a partial "#" or an empty fence). When a
		// frozen prefix exists the full document renders no such row, so drop
		// it instead of inserting a blank separator plus an empty row.
		if c.stableLen > 0 && len(tailRows) == 1 && renderedLogEmpty(tailRows[0]) {
			tailRows = nil
		}
		rows = appendMarkdownStreamRows(c.stableRows, tailRows)
	} else {
		rows = appendMarkdownStreamRows(c.stableRows, nil)
	}
	if len(rows) == 0 {
		rows = []renderedLog{{}}
	}
	if c.stableLen > 0 {
		c.stats.ReusedStableBytes += c.stableLen
		c.stats.ReusedUpdates++
	}
	c.src = source
	c.rows = rows
	return rows
}
