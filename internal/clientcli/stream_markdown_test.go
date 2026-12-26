package clientcli

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qeggs-dev/mote/internal/wire"
)

// markdownRowsEqual compares every rendered field, including the SGR-styled
// string, so parity tests cannot pass when only styling differs.
func markdownRowsEqual(a, b []renderedLog) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].text != b[i].text || a[i].styled != b[i].styled || a[i].kind != b[i].kind {
			return false
		}
	}
	return true
}

func markdownRowsDump(rows []renderedLog) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fmt.Sprintf("(%q,%q)", r.text, r.styled)
	}
	return out
}

type markdownSplitDoc struct {
	name   string
	src    string
	tokens []string
}

// markdownSplitDocs is the representative corpus for split-at-every-byte/rune
// parity: headings, paragraphs, emphasis, links, inline code, fences, lists,
// quotes, a GFM table with CJK cells, inline/block HTML, ANSI SGR colour and
// shape spans, setext headings and an intentionally unterminated raw HTML
// tail. Every doc is fed one rune at a time, one byte at a time and in fixed
// chunks; at each step the incremental cache must equal one-shot rendering.
var markdownSplitDocs = []markdownSplitDoc{
	{
		name:   "headings-emphasis",
		src:    "# Title\n\n## Sub 标题\n\nParagraph with **bold**, *italic*, __under__, ~~gone~~ and `code`.\n\n### Third\n\nEnd.",
		tokens: []string{"Title", "标题", "bold", "italic", "under", "gone", "code", "Third", "End"},
	},
	{
		name:   "links-code",
		src:    "See [docs](https://example.test/a?b=1) and <https://auto.test> plus `[x](y)`.\n\nAnother [link](https://e.test/中文) here.",
		tokens: []string{"See", "docs", "example.test", "auto.test", "link", "Another", "中文", "here"},
	},
	{
		name:   "fence",
		src:    "Before\n\n```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```\n\nAfter **bold**.",
		tokens: []string{"Before", "func", "main", "Println", "hi", "After", "bold"},
	},
	{
		name:   "lists-quotes",
		src:    "Intro\n\n- one\n- two with **bold**\n  - nested a\n  - nested b\n- three\n\n1. first\n2. second\n\nOutro\n\n> quoted text\n> second line\n\nAfter quote.",
		tokens: []string{"Intro", "one", "two", "nested", "three", "first", "second", "Outro", "quoted", "line", "After"},
	},
	{
		name:   "gfm-table-cjk",
		src:    "Intro para\n\n| 名称 | Value |\n| --- | :---: |\n| 中文 | <span style=\"color:#ff0000\">**bold**</span> |\n| longer cell here | x |\n| a | b |\n\nOutro after table.",
		tokens: []string{"Intro", "名称", "Value", "中文", "bold", "longer", "cell", "here", "Outro", "table"},
	},
	{
		name:   "inline-block-html",
		src:    "Inline <b>bold</b> and <span style=\"color:#ff8800\">橙</span> plus <a href=\"https://x.test\">link</a>.\n\n<div>block <i>em</i></div>\n\n<details><summary>Summary</summary>body **md**</details>\n\nEnd.",
		tokens: []string{"Inline", "bold", "橙", "link", "block", "em", "Summary", "body", "End"},
	},
	{
		name:   "sgr-colors-shapes",
		src:    "<span style=\"color:#ff0000;font-weight:bold;text-decoration:underline\">RED</span> and <b><i>both</i></b>\n\n<mark>Marked</mark> <code>c</code>\n\nTail.",
		tokens: []string{"RED", "both", "Marked", "Tail"},
	},
	{
		name:   "setext-rules",
		src:    "Heading one\n===\n\nHeading two\n---\n\nBody.\n\n---\n\nDone.",
		tokens: []string{"Heading", "one", "two", "Body", "Done"},
	},
	{
		name:   "unterminated-html-tail",
		src:    "Before\n\n<div>wrap text\n\nAfter\n\n<!-- comment\n\nTail",
		tokens: []string{"Before", "wrap", "text", "After", "comment", "Tail"},
	},
}

// TestMarkdownStreamCacheEverySplitPointParity feeds each corpus document one
// rune at a time, one byte at a time (which cuts CJK/emoji multi-byte runes in
// half) and in fixed-size chunks. At every step the incremental cache output
// must equal one-shot renderMarkdownWithColor for the same accumulated text.
func TestMarkdownStreamCacheEverySplitPointParity(t *testing.T) {
	for _, d := range markdownSplitDocs {
		for _, width := range []int{32, 79} {
			for _, useColor := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/w%d/c%v", d.name, width, useColor), func(t *testing.T) {
					checkTokens := func(prefix string, rows []renderedLog) {
						t.Helper()
						if width != 79 {
							return
						}
						visible := strings.Join(markdownRowsText(rows), "")
						for _, tok := range d.tokens {
							if strings.Contains(prefix, tok) && !strings.Contains(visible, tok) {
								t.Fatalf("visible token %q was swallowed at prefix %q\nrows: %q", tok, prefix, markdownRowsText(rows))
							}
						}
					}

					var c markdownStreamCache
					var runes strings.Builder
					for _, r := range d.src {
						runes.WriteRune(r)
						pre := runes.String()
						got := c.render(pre, width, useColor)
						want := renderMarkdownWithColor(pre, width, useColor)
						if !markdownRowsEqual(got, want) {
							t.Fatalf("rune split mismatch at prefix %q\ngot  %q\nwant %q", pre, markdownRowsDump(got), markdownRowsDump(want))
						}
						checkTokens(pre, got)
					}
					if !markdownRowsEqual(c.render(d.src, width, useColor), renderMarkdownWithColor(d.src, width, useColor)) {
						t.Fatal("final rune-split output differs from one-shot render")
					}

					// Byte-at-a-time walk forward from the full document also
					// exercises rollback (the cache sees shorter sources after the
					// stable prefix was frozen at the complete text).
					for i := 0; i <= len(d.src); i++ {
						pre := d.src[:i]
						trimmed := trimIncompleteUTF8Suffix(pre)
						got := c.render(pre, width, useColor)
						want := renderMarkdownWithColor(trimmed, width, useColor)
						if !markdownRowsEqual(got, want) {
							t.Fatalf("byte split mismatch at byte %d prefix %q\ngot  %q\nwant %q", i, pre, markdownRowsDump(got), markdownRowsDump(want))
						}
						if utf8.ValidString(trimmed) {
							checkTokens(trimmed, got)
						}
					}

					for _, size := range []int{2, 3, 5, 7, 11} {
						var cc markdownStreamCache
						var acc strings.Builder
						for i := 0; i < len(d.src); i += size {
							end := i + size
							if end > len(d.src) {
								end = len(d.src)
							}
							acc.WriteString(d.src[i:end])
							pre := acc.String()
							trimmed := trimIncompleteUTF8Suffix(pre)
							got := cc.render(pre, width, useColor)
							want := renderMarkdownWithColor(trimmed, width, useColor)
							if !markdownRowsEqual(got, want) {
								t.Fatalf("chunk size %d mismatch at %d bytes prefix %q\ngot  %q\nwant %q", size, i, pre, markdownRowsDump(got), markdownRowsDump(want))
							}
						}
						if uint64(len(acc.String())) != uint64(len(d.src)) {
							t.Fatal("test accumulation lost source bytes")
						}
					}
				})
			}
		}
	}
}

func TestMarkdownStreamCacheReusesStablePrefixOnEveryDelta(t *testing.T) {
	stable := strings.Repeat("Stable paragraph with **bold** and 中文 words.\n\n", 10)
	src := stable + "Tail"
	var c markdownStreamCache
	got := c.render(src, 80, true)
	if !markdownRowsEqual(got, renderMarkdownWithColor(src, 80, true)) {
		t.Fatal("initial incremental render differs from one-shot")
	}
	if c.stableLen == 0 || c.stableLen > len(stable) {
		t.Fatalf("stable prefix not frozen at the expected block boundary: stableLen=%d stable=%d", c.stableLen, len(stable))
	}
	if c.stats.StableRenders == 0 || c.stats.TailRenders == 0 {
		t.Fatalf("expected both stable and tail renders: %+v", c.stats)
	}
	base := c.stats
	steps := 60
	prevTailBytes := base.TailBytes
	for i := 0; i < steps; i++ {
		add := fmt.Sprintf(" d%d", i)
		src += add
		got = c.render(src, 80, true)
		want := renderMarkdownWithColor(src, 80, true)
		if !markdownRowsEqual(got, want) {
			t.Fatalf("step %d mismatch vs one-shot\ngot  %q\nwant %q", i, markdownRowsDump(got), markdownRowsDump(want))
		}
		st := c.stats
		if st.FullRenders != 0 {
			t.Fatalf("step %d: full re-render happened while stable prefix existed: %+v", i, st)
		}
		if st.StableRenders != base.StableRenders || st.StableBytes != base.StableBytes {
			t.Fatalf("step %d: frozen prefix was re-parsed (base=%+v now=%+v)", i, base, st)
		}
		if st.TailRenders != base.TailRenders+i+1 {
			t.Fatalf("step %d: tail render count = %d, want %d", i, st.TailRenders, base.TailRenders+i+1)
		}
		if st.ReusedUpdates != base.ReusedUpdates+i+1 || st.ReusedStableBytes != base.ReusedStableBytes+(i+1)*c.stableLen {
			t.Fatalf("step %d: reuse counters wrong: %+v", i, st)
		}
		tailLen := len(src) - c.stableLen
		if st.TailBytes-prevTailBytes != tailLen {
			t.Fatalf("step %d: only the volatile tail should be parsed; parsed %d bytes for tail of %d", i, st.TailBytes-prevTailBytes, tailLen)
		}
		prevTailBytes = st.TailBytes
	}
	hypotheticalFull := steps * len(src)
	if c.stats.StableBytes+c.stats.TailBytes >= hypotheticalFull/2 {
		t.Fatalf("incremental parsed %d bytes (stable %d + tail %d); full reparse would be %d", c.stats.StableBytes+c.stats.TailBytes, c.stats.StableBytes, c.stats.TailBytes, hypotheticalFull)
	}
	if c.stats.StableBytes > len(stable) {
		t.Fatalf("stable bytes parsed %d should cover only the frozen prefix (<= %d)", c.stats.StableBytes, len(stable))
	}

	beforeHits, beforeUpdates := c.stats.CacheHits, c.stats.Updates
	if again := c.render(src, 80, true); !markdownRowsEqual(again, got) {
		t.Fatal("cached re-render differs")
	}
	if c.stats.CacheHits != beforeHits+1 || c.stats.Updates != beforeUpdates {
		t.Fatalf("identical render should be a pure cache hit: %+v", c.stats)
	}
}

func TestMarkdownStreamCacheWidthColorAndRollback(t *testing.T) {
	src := strings.Repeat("A paragraph long enough to wrap at narrow widths with **style** 中文.\n\n", 3) + "Tail words here"
	var c markdownStreamCache
	wide := c.render(src, 80, true)
	if !markdownRowsEqual(wide, renderMarkdownWithColor(src, 80, true)) {
		t.Fatal("wide render mismatch")
	}
	resets := c.stats.Resets
	narrow := c.render(src, 30, true)
	if !markdownRowsEqual(narrow, renderMarkdownWithColor(src, 30, true)) {
		t.Fatal("narrow render mismatch")
	}
	if c.stats.Resets == resets {
		t.Fatal("width change did not reset the cache")
	}
	if len(narrow) <= len(wide) {
		t.Fatalf("narrow render rows %d should exceed wide rows %d", len(narrow), len(wide))
	}
	noColor := c.render(src, 30, false)
	if !markdownRowsEqual(noColor, renderMarkdownWithColor(src, 30, false)) {
		t.Fatal("useColor=false render mismatch")
	}
	back := c.render(src, 80, true)
	if !markdownRowsEqual(back, wide) {
		t.Fatal("returning to the original width/colour read stale cache rows")
	}

	// A tail-only rollback (shorter tail, frozen prefix intact) still reuses the
	// prefix and only re-renders the tail.
	resets = c.stats.Resets
	cut := src[:len(src)-7]
	rolled := c.render(cut, 80, true)
	if !markdownRowsEqual(rolled, renderMarkdownWithColor(cut, 80, true)) {
		t.Fatal("tail rollback render mismatch")
	}
	if c.stats.Resets != resets {
		t.Fatalf("tail-only rollback needlessly reset the frozen prefix: resets %d -> %d", resets, c.stats.Resets)
	}
	// A rewrite that no longer starts with the frozen prefix discards it.
	resets = c.stats.Resets
	rewritten := c.render("Unrelated replacement text", 80, true)
	if !markdownRowsEqual(rewritten, renderMarkdownWithColor("Unrelated replacement text", 80, true)) {
		t.Fatal("rewrite render mismatch")
	}
	if c.stats.Resets <= resets {
		t.Fatal("rewrite did not reset the stable-prefix cache")
	}

	// Same text, colour on vs off, must never read the other's rows.
	var cc markdownStreamCache
	colored := cc.render("<span style=\"color:#ff0000\">RED</span>", 40, true)
	plain := cc.render("<span style=\"color:#ff0000\">RED</span>", 40, false)
	if colored[0].text != "RED" || plain[0].text != "RED" {
		t.Fatalf("unexpected plain text: colored=%q plain=%q", colored[0].text, plain[0].text)
	}
	if colored[0].styled == plain[0].styled {
		t.Fatal("useColor true/false returned identical styling for a coloured span")
	}
	if strings.Contains(plain[0].styled, "38;2") {
		t.Fatalf("colour leaked into useColor=false output: %q", plain[0].styled)
	}
}

func TestMarkdownStreamCacheKeepsUnstableStructuresVolatile(t *testing.T) {
	t.Run("gfm table rows and widening", func(t *testing.T) {
		rows := []string{
			"| 名称 | Value |",
			"| --- | --- |",
			"| a | one |",
			"| 这是一个非常长的中文单元格需要换行 | x |",
			"| b | two |",
		}
		var early markdownStreamCache
		short := strings.Join(rows[:3], "\n")
		beforeWide := early.render(short, 47, true)
		wideSrc := short + "\n" + rows[3]
		afterWide := early.render(wideSrc, 47, true)
		if !markdownRowsEqual(afterWide, renderMarkdownWithColor(wideSrc, 47, true)) {
			t.Fatal("widened table mismatch")
		}
		if len(beforeWide) > 1 && beforeWide[1].styled == afterWide[1].styled {
			t.Fatal("a wider new row should rewrite the previously rendered header/rows")
		}
		if len(afterWide) <= len(beforeWide) {
			t.Fatalf("a wider wrapping row should change rowHeight/rewrite the table: %d -> %d rows", len(beforeWide), len(afterWide))
		}
		if early.stableLen != 0 {
			t.Fatalf("incomplete table was frozen: stableLen=%d", early.stableLen)
		}
		// Add a closing blank line and the following block: now the table and
		// its layout are final and may freeze.
		closed := wideSrc + "\n\nAfter table"
		got := early.render(closed, 47, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(closed, 47, true)) {
			t.Fatal("closed table mismatch")
		}
		if early.stableLen == 0 {
			t.Fatal("closed table followed by a top-level paragraph should freeze the prefix")
		}

		var step markdownStreamCache
		src := ""
		for i, row := range rows {
			src += row
			if i < len(rows)-1 {
				src += "\n"
			}
			got := step.render(src, 47, true)
			if !markdownRowsEqual(got, renderMarkdownWithColor(src, 47, true)) {
				t.Fatalf("row %d mismatch while streaming a table\ngot  %q\nwant %q", i, markdownRowsDump(got), markdownRowsDump(renderMarkdownWithColor(src, 47, true)))
			}
			if step.stableLen != 0 {
				t.Fatalf("row %d: open table was frozen at %d", i, step.stableLen)
			}
		}
	})

	t.Run("setext heading", func(t *testing.T) {
		var c markdownStreamCache
		plainRows := c.render("Heading\n", 40, true)
		headingRows := c.render("Heading\n===", 40, true)
		if !markdownRowsEqual(headingRows, renderMarkdownWithColor("Heading\n===", 40, true)) {
			t.Fatal("setext heading mismatch")
		}
		if len(plainRows) != 1 || len(headingRows) != 1 || plainRows[0].styled == headingRows[0].styled {
			t.Fatalf("setext underline should restyle the earlier paragraph row: plain=%q heading=%q", markdownRowsDump(plainRows), markdownRowsDump(headingRows))
		}
		if c.stableLen != 0 {
			t.Fatalf("paragraph before setext must stay volatile: stableLen=%d", c.stableLen)
		}
		withBody := c.render("Heading\n===\n\nBody", 40, true)
		if !markdownRowsEqual(withBody, renderMarkdownWithColor("Heading\n===\n\nBody", 40, true)) {
			t.Fatal("setext + body mismatch")
		}
		if c.stableLen == 0 {
			t.Fatal("closed setext heading followed by a block should freeze")
		}
	})

	t.Run("fence closure", func(t *testing.T) {
		var c markdownStreamCache
		open := "```go\nfunc f() {\n"
		_ = c.render(open, 60, true)
		if c.stableLen != 0 {
			t.Fatalf("open fence was frozen: stableLen=%d", c.stableLen)
		}
		closed := "```go\nfunc f() {\n}\n```\n\nAfter"
		got := c.render(closed, 60, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(closed, 60, true)) {
			t.Fatal("closed fence mismatch")
		}
		if c.stableLen == 0 {
			t.Fatal("closed fence followed by a block should freeze")
		}
	})

	t.Run("unclosed html block", func(t *testing.T) {
		var c markdownStreamCache
		open := "<div>wrap text"
		rows := c.render(open, 60, true)
		if !strings.Contains(strings.Join(markdownRowsText(rows), ""), "wrap text") {
			t.Fatalf("unclosed div swallowed its text: %q", markdownRowsText(rows))
		}
		next := open + "\n\nAfter"
		got := c.render(next, 60, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(next, 60, true)) {
			t.Fatal("unclosed div + next block mismatch")
		}
		if c.stableLen != 0 {
			t.Fatalf("block with an unclosed HTML element was frozen: stableLen=%d", c.stableLen)
		}
		closed := open + "\n\nAfter\n\n</div>\n\nTail"
		got = c.render(closed, 60, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(closed, 60, true)) {
			t.Fatal("closed html block mismatch")
		}
		if c.stableLen == 0 {
			t.Fatal("balanced html block followed by Tail should freeze")
		}
	})

	t.Run("emphasis link code", func(t *testing.T) {
		var c markdownStreamCache
		for _, partial := range []string{"**bo", "*it", "`co", "[text](https://e.test"} {
			got := c.render(partial, 60, true)
			if !markdownRowsEqual(got, renderMarkdownWithColor(partial, 60, true)) {
				t.Fatalf("partial %q mismatch", partial)
			}
			if c.stableLen != 0 {
				t.Fatalf("partial inline syntax %q should stay volatile", partial)
			}
		}
		full := "**bold** *it* `co` [text](https://e.test)"
		if got := c.render(full, 60, true); !markdownRowsEqual(got, renderMarkdownWithColor(full, 60, true)) {
			t.Fatal("closed inline syntax mismatch")
		}
	})

	t.Run("lists quotes lazy continuation", func(t *testing.T) {
		var c markdownStreamCache
		loose := "- a\n\n- b"
		if got := c.render(loose, 60, true); !markdownRowsEqual(got, renderMarkdownWithColor(loose, 60, true)) {
			t.Fatal("loose list mismatch")
		}
		if c.stableLen != 0 {
			t.Fatalf("open list was frozen at %d", c.stableLen)
		}
		listEnded := "- a\n\n- b\n\npara"
		if got := c.render(listEnded, 60, true); !markdownRowsEqual(got, renderMarkdownWithColor(listEnded, 60, true)) {
			t.Fatal("list + paragraph mismatch")
		}
		if c.stableLen == 0 {
			t.Fatal("list followed by a top-level paragraph should freeze")
		}

		var q markdownStreamCache
		quote := "> quoted\nlazy continuation"
		if got := q.render(quote, 60, true); !markdownRowsEqual(got, renderMarkdownWithColor(quote, 60, true)) {
			t.Fatal("lazy blockquote mismatch")
		}
		if q.stableLen != 0 {
			t.Fatalf("blockquote was frozen mid-continuation: %d", q.stableLen)
		}
		if got := q.render(quote+"\n\nAfter", 60, true); !markdownRowsEqual(got, renderMarkdownWithColor(quote+"\n\nAfter", 60, true)) {
			t.Fatal("blockquote + paragraph mismatch")
		}
	})

	t.Run("link reference definition disables caching", func(t *testing.T) {
		var c markdownStreamCache
		src := "See [docs][ref].\n\n[ref]: https://e.test/x\n\nAfter"
		got := c.render(src, 60, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(src, 60, true)) {
			t.Fatal("link reference definition render mismatch")
		}
		if !c.stats.DisabledForLinkRef || c.stats.FullRenders == 0 || c.stableLen != 0 {
			t.Fatalf("document with a link reference definition should fall back to full render: %+v stableLen=%d", c.stats, c.stableLen)
		}
		more := src + " more"
		got = c.render(more, 60, true)
		if !markdownRowsEqual(got, renderMarkdownWithColor(more, 60, true)) {
			t.Fatal("disabled-cache render mismatch")
		}
		if c.stats.FullRenders < 2 {
			t.Fatalf("expected a full render per update while disabled: %+v", c.stats)
		}
	})
}

func TestLiveMarkdownRenderingAndFinalConvergence(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	md := "# 标题\n\nParagraph **bold** and [link](https://e.test) plus `code`.\n\n| Name | Value |\n| --- | --- |\n| alpha | 中文 |\n"
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	for i := 0; i < len(md); {
		end := i + 5
		if end > len(md) {
			end = len(md)
		}
		u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: md[i:end]})
		i = end
	}
	if len(u.log.blocks) != 0 {
		t.Fatal("live rendering must not append to the committed transcript")
	}
	live := u.renderLiveLines(innerWidth(u.width))
	if len(live) < 2 {
		t.Fatalf("live block missing status/markdown rows: %+v", live)
	}
	if !strings.Contains(live[0].text, u.t("live.streaming")) {
		t.Fatalf("first live row is not the streaming status: %q", live[0].text)
	}
	contentRows := live[1:]
	want := renderMarkdown(u.live.content, innerWidth(u.width))
	if !markdownRowsEqual(contentRows, want) {
		t.Fatalf("live rows differ from one-shot Markdown\ngot  %q\nwant %q", markdownRowsDump(contentRows), markdownRowsDump(want))
	}
	styled := strings.Join(markdownRowsStyled(contentRows), "\n")
	if !strings.Contains(styled, "\x1b[1m") {
		t.Errorf("live Markdown is missing bold SGR styling")
	}
	if !strings.Contains(strings.Join(markdownRowsText(contentRows), "\n"), "┌") {
		t.Errorf("live Markdown table was not rendered as a table: %q", markdownRowsText(contentRows))
	}
	if u.live.md == nil || u.live.md.stats.StableRenders == 0 || u.live.md.stats.ReusedUpdates == 0 {
		t.Fatalf("live markdown cache did not reuse a stable prefix: %+v", u.live.md)
	}
	savedLive := append([]renderedLog(nil), contentRows...)
	savedContent := u.live.content

	if !u.finishChat(chatResult{seq: 7, turn: &wire.SendMessageResponse{Content: savedContent}}) {
		t.Fatal("finishChat rejected the active result")
	}
	if u.live.active || u.live.md != nil {
		t.Fatalf("finishChat did not clear the live state/cache: active=%v md=%v", u.live.active, u.live.md)
	}
	finalRows := u.log.renderLines(innerWidth(u.width))
	if !markdownRowsEqual(finalRows, savedLive) {
		t.Fatalf("final committed rows differ from the last live rows\nfinal %q\nlive  %q", markdownRowsDump(finalRows), markdownRowsDump(savedLive))
	}
	if strings.Contains(strings.Join(markdownRowsText(finalRows), "\n"), "│ alpha | x") {
		t.Error("unexpected cell text")
	}
}

func TestLiveMarkdownCacheInvalidationOnStepToolRollbackAndWidth(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1})
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "First **bold** paragraph.\n\nSecond tail"})
	_ = u.renderLiveLines(innerWidth(u.width))
	c1 := u.live.md
	if c1 == nil || c1.stats.StableRenders == 0 {
		t.Fatalf("expected live markdown cache with a frozen prefix: %+v", c1)
	}
	// Reasoning deltas do not change the Markdown source; the content cache stays
	// valid and the rendered rows do not change.
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Step: 1, Delta: "thinking"})
	if u.live.md != c1 {
		t.Error("reasoning delta should not drop the content Markdown cache")
	}
	rowsWithReasoning := u.renderLiveLines(innerWidth(u.width))
	if u.live.md != c1 {
		t.Error("rendering with reasoning changed the content Markdown cache")
	}
	if !strings.Contains(strings.Join(markdownRowsText(rowsWithReasoning), "\n"), "First bold paragraph") {
		t.Errorf("live content lost after reasoning delta: %q", markdownRowsText(rowsWithReasoning))
	}

	// A new step moves the finished step (and its cache) into the chronological
	// segment history; the current step starts without a cache and builds a
	// fresh one from its own text.
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 2})
	if u.live.md != nil {
		t.Fatal("step change did not clear the current step's Markdown cache")
	}
	if len(u.live.segments) != 1 || u.live.segments[0].md != c1 || u.live.segments[0].content == "" {
		t.Fatalf("finished step was not frozen with its own cache: %+v", u.live.segments)
	}
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 2, Delta: "Second step text"})
	_ = u.renderLiveLines(innerWidth(u.width))
	c2 := u.live.md
	if c2 == nil || c2 == c1 {
		t.Fatal("new step did not start a fresh cache")
	}
	if c2.stats.Updates != 1 || c2.stats.CacheHits != 0 {
		t.Fatalf("fresh step cache should have been updated exactly once: %+v", c2.stats)
	}

	// A newly started tool also drops the current step's cache.
	u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventToolCallStarted, Step: 2, Index: 0, CallID: "c1", Name: "echo"})
	if u.live.md != nil {
		t.Fatal("new tool did not drop the live Markdown cache")
	}
	_ = u.renderLiveLines(innerWidth(u.width))
	if c3 := u.live.md; c3 == nil || c3 == c2 {
		t.Fatal("new tool did not get a fresh cache")
	}

	// Rollback: replace the live source with unrelated shorter text (clearing
	// frozen earlier steps because this simulates a rollback of the whole live
	// document rather than a normal new step).
	u.live.segments = nil
	u.live.content = "Rewritten *tail*"
	rows := u.renderLiveLines(innerWidth(u.width))
	joined := strings.Join(markdownRowsText(rows), "\n")
	if !strings.Contains(joined, "Rewritten tail") {
		t.Fatalf("rewritten live content missing after rollback: %q", joined)
	}
	if strings.Contains(joined, "First bold paragraph") {
		t.Fatalf("stale live content survived a rollback: %q", joined)
	}
	if !markdownRowsEqual(u.live.md.render(u.live.content, innerWidth(u.width), markdownColorEnabled()), renderMarkdown(u.live.content, innerWidth(u.width))) {
		t.Fatal("rollback rows differ from one-shot render")
	}

	// Width change: rows are re-rendered for the new width, not read from the cache.
	u.live.content = strings.Repeat("A long paragraph that wraps differently with **bold** and 中文. ", 4)
	_ = u.renderLiveLines(innerWidth(u.width))
	u.width = 36
	got := u.live.md.render(u.live.content, innerWidth(u.width), markdownColorEnabled())
	want := renderMarkdown(u.live.content, innerWidth(u.width))
	if !markdownRowsEqual(got, want) {
		t.Fatal("width change read stale live Markdown rows")
	}

	// Interrupt clears the live state and its cache.
	u.interrupt()
	if u.live.active || u.live.md != nil {
		t.Fatal("interrupt did not clear live state and its Markdown cache")
	}
}

func TestCommittedLogRenderCacheAndLiveDeltas(t *testing.T) {
	u := newStreamingVimUI()
	u.setLanguage("en")
	u.log.appendMarkdown("# Committed\n\nA **committed** paragraph with `code`.\n\n- one\n- two")
	u.log.appendMarkdown("Second committed block\n\n| A | B |\n| --- | --- |\n| 1 | 2 |")
	rows := u.log.renderLines(innerWidth(u.width))
	if len(rows) == 0 {
		t.Fatal("committed log rendered no rows")
	}
	if u.log.mdParses < 2 || u.log.cacheMisses != 1 {
		t.Fatalf("unexpected initial log cache stats: parses=%d misses=%d", u.log.mdParses, u.log.cacheMisses)
	}
	parses := u.log.mdParses
	_ = u.log.renderLines(innerWidth(u.width))
	_ = u.log.renderLines(innerWidth(u.width))
	if u.log.mdParses != parses {
		t.Fatal("unchanged committed log was re-parsed for the same width")
	}
	if u.log.cacheHits == 0 {
		t.Fatal("committed log cache was never hit")
	}

	w := &frameWriter{}
	_ = w.next(u)
	for i := 0; i < 30; i++ {
		u.applyStreamEvent(7, wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: fmt.Sprintf("word%d ", i)})
		_ = w.next(u)
	}
	if u.log.mdParses != parses {
		t.Fatalf("live frames re-parsed the committed transcript: %d -> %d", parses, u.log.mdParses)
	}

	// A width change invalidates and rebuilds the committed render cache.
	_ = u.log.renderLines(40)
	if u.log.mdParses <= parses {
		t.Fatal("width change did not re-render committed Markdown")
	}
	parses = u.log.mdParses
	u.log.appendMarkdown("Third **block**")
	_ = u.log.renderLines(40)
	if u.log.mdParses <= parses {
		t.Fatal("appendMarkdown did not invalidate the log render cache")
	}

	// In-place tool expand/collapse mutates rendered rows without appending a
	// block: the revision bump must force a cache miss.
	u.log.appendToolEntry(&toolEntry{ID: 1, Name: "echo", HasResult: true, Result: "x", Expanded: false})
	_ = u.log.renderLines(40)
	misses := u.log.cacheMisses
	rev := u.log.rev
	u.commandToolState("expand", "1")
	if u.log.rev == rev {
		t.Fatal("tool expansion did not bump log rev")
	}
	_ = u.log.renderLines(40)
	if u.log.cacheMisses <= misses {
		t.Fatal("tool expansion read a stale cached render")
	}

	// Language changes localize tool chrome, so they must also invalidate.
	misses = u.log.cacheMisses
	u.setLanguage("zh-CN")
	_ = u.log.renderLines(40)
	if u.log.cacheMisses <= misses {
		t.Fatal("language change read a stale cached render")
	}
}

func TestTolerantLiveSyntaxPartialDisplay(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantPlain  []string
		forbidSGR  []string
		wantSGR    []string
		forbidText []string
	}{
		{"unclosed bold", "before **bold", []string{"before **bold"}, []string{"\x1b[1m"}, nil, nil},
		{"unclosed italic", "before *it", []string{"before *it"}, []string{"\x1b[3m"}, nil, nil},
		{"unclosed code span", "before `co", []string{"before `co"}, nil, nil, nil},
		{"unclosed link", "before [text](", []string{"before [text]("}, nil, nil, nil},
		{"half table delimiter", "| A | B |\n| --- |", []string{"| A | B |", "| --- |"}, nil, nil, []string{"┌"}},
		{"unclosed fence", "```go\nfunc f() {", []string{"func f() {"}, nil, nil, []string{"```go"}},
		{"partial tag", "before <span", []string{"before <span"}, nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := renderMarkdownWithColor(tc.src, 79, true)
			plain := strings.Join(markdownRowsText(rows), "\n")
			styled := strings.Join(markdownRowsStyled(rows), "\n")
			for _, w := range tc.wantPlain {
				if !strings.Contains(plain, w) {
					t.Errorf("partial syntax should render %q literally:\n%q", w, plain)
				}
			}
			for _, f := range tc.forbidSGR {
				if strings.Contains(styled, f) {
					t.Errorf("unclosed syntax got %q styling: %q", f, styled)
				}
			}
			for _, w := range tc.wantSGR {
				if !strings.Contains(styled, w) {
					t.Errorf("expected styling %q missing: %q", w, styled)
				}
			}
			for _, f := range tc.forbidText {
				if strings.Contains(plain, f) {
					t.Errorf("partial syntax must not render %q yet: %q", f, plain)
				}
			}
		})
	}

	// A closed span gains its colour once the closing tag arrives.
	open := renderMarkdownWithColor("before <span style=\"color:red\">red", 79, true)
	closedSrc := "before <span style=\"color:red\">red</span>"
	closed := renderMarkdownWithColor(closedSrc, 79, true)
	if strings.Join(markdownRowsText(open), "") != "before red" || strings.Join(markdownRowsText(closed), "") != "before red" {
		t.Fatalf("span text lost: open=%q closed=%q", markdownRowsText(open), markdownRowsText(closed))
	}
	if !strings.Contains(strings.Join(markdownRowsStyled(closed), ""), "\x1b[31m") {
		t.Fatalf("closed red span lacks red SGR: %q", markdownRowsStyled(closed))
	}

	// Unclosed anchor: no adoption-agency duplicate rows; text visible once.
	anchorOpen := renderMarkdownWithColor("see <a href=\"https://e.test\">link", 79, true)
	anchorPlain := strings.Join(markdownRowsText(anchorOpen), "\n")
	if !strings.Contains(anchorPlain, "link") || strings.Count(anchorPlain, "(https://e.test)") != 0 {
		t.Fatalf("unclosed anchor should degrade literally without duplicated URL rows: %q", anchorPlain)
	}
	if strings.Count(anchorPlain, "https://e.test") > 1 {
		t.Fatalf("unclosed anchor duplicated its URL: %q", anchorPlain)
	}
	anchorClosed := renderMarkdownWithColor("see <a href=\"https://e.test\">link</a>", 79, true)
	if got := strings.Join(markdownRowsText(anchorClosed), "\n"); got != "see link (https://e.test)" {
		t.Fatalf("closed anchor rendering changed: %q", got)
	}

	// Unclosed raw-text/comment blocks keep their text visible until closed;
	// once closed the sanitiser drops the dangerous subtree as before.
	for _, c := range []struct{ open, closed, text string }{
		{"<script>bad", "<script>bad</script>", "bad"},
		{"<style>.x{color:red}", "<style>.x{color:red}</style>", ".x{color:red}"},
		{"<!-- hidden comment", "<!-- hidden comment -->", "hidden comment"},
	} {
		openRows := renderMarkdownWithColor(c.open, 79, true)
		openText := strings.Join(markdownRowsText(openRows), "\n")
		if !strings.Contains(openText, c.text) {
			t.Errorf("unclosed %q swallowed its text: %q", c.open, openText)
		}
		closedRows := renderMarkdownWithColor(c.closed, 79, true)
		closedText := strings.Join(markdownRowsText(closedRows), "\n")
		if strings.Contains(closedText, c.text) {
			t.Errorf("closed %q should still be sanitised away: %q", c.closed, closedText)
		}
	}
}
