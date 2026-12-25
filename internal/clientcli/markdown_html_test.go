package clientcli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
)

func markdownHTMLMustContain(t *testing.T, haystack string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(haystack, want) {
			t.Errorf("output missing %q\n%s", want, haystack)
		}
	}
}

func markdownHTMLMustNotContain(t *testing.T, haystack string, bads ...string) {
	t.Helper()
	for _, bad := range bads {
		if strings.Contains(haystack, bad) {
			t.Errorf("output unexpectedly contains %q\n%s", bad, haystack)
		}
	}
}

func markdownHTMLContainsTag(n *mdHTMLNode, tag string) bool {
	if n == nil {
		return false
	}
	if n.kind == mdHTMLElement && n.tag == tag {
		return true
	}
	for _, c := range n.children {
		if markdownHTMLContainsTag(c, tag) {
			return true
		}
	}
	return false
}

func TestMarkdownToHTMLProducesRealHTMLIntermediate(t *testing.T) {
	src := "**bold** <u>under</u>\n\n| A | B |\n| :--- | :--- |\n| <b>x</b> | y |\n\n<script>alert(1)</script>"
	markup, err := markdownToHTML(src)
	if err != nil {
		t.Fatal(err)
	}
	markdownHTMLMustContain(t, markup,
		"<strong>bold</strong>",
		"<u>under</u>",
		"<table>",
		"<thead>",
		"<b>x</b>",
		"text-align:left",
		"<script>alert(1)</script>", // raw HTML reaches the sanitizer stage
	)
	markdownHTMLMustNotContain(t, markup, "\x1b[")

	root := parseSanitizedMarkdownHTML(markup)
	if markdownHTMLContainsTag(root, "script") {
		t.Fatalf("sanitised HTML tree still contains a script element")
	}
	if markdownHTMLContainsTag(root, "u") != true {
		t.Fatalf("sanitised tree lost the safe <u> element")
	}
}

func TestMarkdownInlineHTMLRendersStyledTextNotTags(t *testing.T) {
	src := "a <b>b</b> <i>i</i> <u>u</u> <s>s</s> <code>c</code> <kbd>k</kbd> <mark>m</mark> <sub>2</sub> <sup>3</sup><br>next <a href=\"https://e.test\">link</a> and <span>spanned</span>"
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain,
		"a b i u s c k m 2 3",
		"next link (https://e.test) and spanned",
	)
	markdownHTMLMustNotContain(t, plain, "<b>", "</b>", "<i>", "</i>", "<u>", "</u>", "<s>", "</s>", "<code>", "<kbd>", "<mark>", "<span>", "<a ", "<br>")
	markdownHTMLMustContain(t, styled,
		"\x1b[1mb\x1b[0m",
		"\x1b[3mi\x1b[0m",
		"\x1b[4mu\x1b[0m",
		"\x1b[9ms\x1b[0m",
		"\x1b[36mc\x1b[0m",
		"\x1b[1mk\x1b[0m",
		"\x1b[1;30;43mm\x1b[0m",
		"\x1b[4;36mlink\x1b[0m",
		"\x1b[4;36mhttps://e.test\x1b[0m",
	)
}

func TestMarkdownInlineHTMLMixedWithMarkdownAndBlocks(t *testing.T) {
	src := "**<u>粗下划线</u>** and <b>*斜体粗体*</b> and <i>**bolditalic**</i>\n\n<div>div <em>text</em></div>\n\n<p>para <strong>two</strong></p>"
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "粗下划线 and 斜体粗体 and bolditalic", "div text", "para two")
	markdownHTMLMustNotContain(t, plain, "<u>", "</u>", "<b>", "</b>", "<i>", "</i>", "<div>", "<p>", "<em>", "<strong>")
	markdownHTMLMustContain(t, styled,
		"\x1b[1;4m粗下划线\x1b[0m",
		"\x1b[1;3m斜体粗体\x1b[0m",
		"\x1b[1;3mbolditalic\x1b[0m",
		"\x1b[3mtext\x1b[0m",
		"\x1b[1mtwo\x1b[0m",
	)
}

func TestMarkdownHTMLTaskListsNestedListsAndOrderedStart(t *testing.T) {
	src := "- [ ] todo\n- [x] done\n  - nested\n\n3. three\n4. four\n\n<div style=\"color:red\">div text</div>\n\n<p>para <u>u</u></p>"
	rows := renderMarkdownWithColor(src, 60, true)
	assertMarkdownRowInvariants(t, rows, 60)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "☐ todo", "☑ done", "  • nested", "3. three", "4. four", "div text", "para u")
	markdownHTMLMustNotContain(t, plain, "[ ]", "[x]", "type=\"checkbox\"", "<input", "<div", "<u>")
	markdownHTMLMustContain(t, styled,
		"\x1b[1;36m☐ ",
		"\x1b[1;36m☑ ",
		"\x1b[1;36m  • ",
		"\x1b[1;36m3. ",
		"\x1b[31mdiv text\x1b[0m",
		"\x1b[4mu\x1b[0m",
	)
}

func TestMarkdownTableCellsSupportInlineHTMLStyles(t *testing.T) {
	src := strings.Join([]string{
		"| Name | Styled | 中文 |",
		"| :--- | :---: | ---: |",
		"| **bold** | <b><i>bi</i></b> | <span style=\"color:#ff8800\">橙</span> |",
		"| <u>u</u> | `a<b>` | <font color=\"blue\">蓝</font> |",
	}, "\n")
	rows := renderMarkdownWithColor(src, 70, true)
	assertMarkdownRowInvariants(t, rows, 70)
	if !markdownTableHasBox(rows) {
		t.Fatalf("HTML-styled table did not render as a box:\n%s", markdownTableJoined(rows))
	}
	plain := markdownTableJoined(rows)
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "Name", "bold", "bi", "橙", "a<b>", "蓝")
	markdownHTMLMustNotContain(t, plain, "<b><i>", "</b>", "</i>", "<span", "style=", "<font", "<u>", "</u>", "#ff8800", "blue\"")
	markdownHTMLMustContain(t, styled,
		"\x1b[1;36mName\x1b[0m",
		"\x1b[1mbold\x1b[0m",
		"\x1b[1;3mbi\x1b[0m",
		"\x1b[38;2;255;136;0m橙\x1b[0m",
		"\x1b[4mu\x1b[0m",
		"\x1b[36ma<b>\x1b[0m",
		"\x1b[34m蓝\x1b[0m",
	)
	// The alignment styles from the GFM delimiter row must still be honoured
	// even though they travel through the HTML table cell style attributes.
	for _, r := range markdownRowsText(rows) {
		if w := displayWidth(r); w > 70 {
			t.Errorf("HTML-styled table row wider than 70: %q", r)
		}
	}
}

func TestMarkdownHTMLSanitizesDangerousContent(t *testing.T) {
	src := strings.Join([]string{
		"<script>alert('SCRIPT_PWN')</script>",
		"",
		"<style>body { color: red } STYLE_PWN</style>",
		"",
		"<iframe src=\"https://evil.test\">IFRAME_PWN</iframe>",
		"",
		"<object data=\"x\">OBJECT_PWN</object>",
		"",
		"<embed src=\"x\">",
		"",
		"<template><b>TEMPLATE_PWN</b></template>",
		"",
		"<svg onload=\"SVG_PWN\"><script>SVG_SCRIPT_PWN</script></svg>",
		"",
		"<div onclick=\"EVENT_PWN\" onmouseover=EVENT2>safe <b onfocus=EVENT3>bold</b> <a href=\"javascript:alert('JS_PWN')\">jslink</a> <a href=\"data:text/html,<script>DATA_PWN</script>\">datalink</a> <a href=\"vbscript:msgbox(1)\">vbslink</a> <a href=\"https://ok.test\" onmouseover=\"EVENT4\">oklink</a></div>",
		"",
		"<span style=\"color:red;background-color:url(javascript:alert(1));behavior:expression(alert(1))\">styled_safe</span>",
	}, "\n")
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "safe bold jslink datalink vbslink oklink (https://ok.test)", "styled_safe")
	markdownHTMLMustNotContain(t, plain,
		"SCRIPT_PWN", "STYLE_PWN", "IFRAME_PWN", "OBJECT_PWN", "TEMPLATE_PWN", "SVG_PWN", "SVG_SCRIPT_PWN", "EVENT_PWN", "EVENT2", "EVENT3", "EVENT4", "JS_PWN", "DATA_PWN",
		"javascript:", "vbscript:", "data:text/html", "alert(", "expression(", "url(", "onclick", "onmouseover", "onfocus", "onload",
	)
	markdownHTMLMustContain(t, styled,
		"\x1b[4;36moklink\x1b[0m",
		"\x1b[4;36mhttps://ok.test\x1b[0m",
		"\x1b[31mstyled_safe\x1b[0m",
	)
	// Dangerous anchors keep only their label: no link styling, no URL suffix.
	for _, label := range []string{"jslink", "datalink", "vbslink"} {
		if strings.Contains(styled, "\x1b[4;36m"+label) {
			t.Errorf("dangerous anchor %q was still styled as a link", label)
		}
	}
}

func TestMarkdownHTMLControlCharactersFromEntitiesAreNeutralised(t *testing.T) {
	src := "<p>safe &#27;[31mENTITY_ESC&#x1b;[0m <span style=\"color:red&#27;[31m\">red</span></p>"
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "[31mENTITY_ESC", "red")
	if strings.Contains(styled, "\x1b[31m") {
		t.Fatalf("ESC injected via HTML entities produced a forged SGR: %q", styled)
	}
}

func TestMarkdownHTMLInsideFencedAndInlineCodeStaysLiteral(t *testing.T) {
	src := "```html\n<b>bold</b>\n<span style=\"color:red\">x</span>\n<script>alert(1)</script>\n```\n\n`<u>inline</u>`"
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "<b>bold</b>", "<span style=\"color:red\">x</span>", "<script>alert(1)</script>", "<u>inline</u>")
	markdownHTMLMustNotContain(t, styled, "\x1b[1m", "\x1b[31m", "\x1b[4m")
	markdownHTMLMustContain(t, styled, "\x1b[36m<b>bold</b>", "\x1b[36m<u>inline</u>")
}

func TestMarkdownHTMLLinkPolicyAndURLDisplay(t *testing.T) {
	src := "[docs](https://example.test/a?b=1) <https://auto.test> <a href=\"mailto:user@example.test\">mail</a> <a href=\"/relative\">rel</a> <a href=\"javascript:alert(1)\">bad</a> <a href=\"data:text/plain,x\">data</a>"
	rows := renderMarkdownWithColor(src, 200, true)
	assertMarkdownRowInvariants(t, rows, 200)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain,
		"docs (https://example.test/a?b=1)",
		"https://auto.test",
		"mail (mailto:user@example.test)",
		"rel bad data",
	)
	markdownHTMLMustNotContain(t, plain, "(/relative)", "javascript:", "data:text/plain")
	markdownHTMLMustContain(t, styled, "\x1b[4;36mdocs\x1b[0m", "\x1b[4;36mhttps://auto.test\x1b[0m", "\x1b[4;36mmail\x1b[0m")
	if strings.Contains(styled, "\x1b[4;36mbad") || strings.Contains(styled, "\x1b[4;36mdata") || strings.Contains(styled, "\x1b[4;36mrel") {
		t.Errorf("disallowed URL anchors were styled as links: %q", styled)
	}
}

func TestMarkdownHTMLDeepNestingAndLengthLimits(t *testing.T) {
	deep := strings.Repeat("<b>", 1500) + "deep" + strings.Repeat("</b>", 1500)
	rows := renderMarkdownWithColor(deep, 40, true)
	assertMarkdownRowInvariants(t, rows, 40)
	if got := strings.Join(markdownRowsText(rows), ""); got != "deep" {
		t.Fatalf("deeply nested HTML lost its text: %q", got)
	}
	long := strings.Repeat("a", mdHTMLMaxSourceBytes+100)
	tr := truncateMarkdownSource(long, mdHTMLMaxSourceBytes)
	if len(tr) > mdHTMLMaxSourceBytes+len("\n\n…") || !strings.HasSuffix(tr, "…") {
		t.Fatalf("truncateMarkdownSource did not enforce its limit: len=%d", len(tr))
	}
	// A deeply nested / oversized style must not panic or leak its raw CSS.
	deepStyle := "<span style=\"" + strings.Repeat("color:red;", 300) + "\">x</span>"
	rows = renderMarkdownWithColor(deepStyle, 40, true)
	assertMarkdownRowInvariants(t, rows, 40)
	if strings.Contains(strings.Join(markdownRowsText(rows), "\n"), "color:red") {
		t.Fatal("raw CSS leaked into visible text")
	}
}

func TestMarkdownHTMLRawNonTUIPathIsUnchanged(t *testing.T) {
	raw := "# Heading\n\n<b>bold</b> <span style=\"color:red\">red</span>\n\n| A | B |\n| --- | --- |\n| **x** | y |"
	for _, mode := range []string{CLIModeANSI, ""} {
		t.Run("mode-"+mode, func(t *testing.T) {
			srv, st := newFakeHost(t)
			defer srv.Close()
			st.reply = func(id, text string) []llm.Message {
				return []llm.Message{{Role: llm.RoleAssistant, Content: raw}}
			}
			var out, errOut bytes.Buffer
			if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Mode: mode, In: strings.NewReader("show html\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
				t.Fatal(err)
			}
			got := out.String() + errOut.String()
			if strings.ContainsRune(got, '\x1b') {
				t.Fatalf("raw non-TUI path emitted ESC: %q", got)
			}
			markdownHTMLMustContain(t, got, "# Heading", "<b>bold</b>", "<span style=\"color:red\">red</span>", "| A | B |", "| --- | --- |", "| **x** | y |")
			if strings.ContainsAny(got, "┌┬┐├┼┤└┴┘│") {
				t.Fatalf("raw non-TUI path emitted table box art:\n%s", got)
			}
		})
	}
}

func TestMarkdownHTMLSoftAndHardLineBreaks(t *testing.T) {
	src := "soft one\nsoft two\n\nhard two spaces  \nafter hard\n\nhard backslash\\\nafter backslash"
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	got := strings.Join(markdownRowsText(rows), "\n")
	want := strings.Join([]string{"soft one", "soft two", "", "hard two spaces", "after hard", "", "hard backslash", "after backslash"}, "\n")
	if got != want {
		t.Fatalf("soft/hard line breaks = %q, want %q", got, want)
	}
}

func TestMarkdownHTMLImageAltFallbackAndUnsafeImageAttrs(t *testing.T) {
	src := `![logo](https://example.test/logo.png) <img src="https://example.test/a.png" alt="pixel" onerror="IMG_PWN"> <img src="javascript:alert(1)" alt="safe alt"> <img src="data:image/png;base64,AAAA" alt="data alt"> <img src="x" onerror="IMG_PWN2">`
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "logo (https://example.test/logo.png)", "pixel (https://example.test/a.png)", "safe alt", "data alt")
	markdownHTMLMustNotContain(t, plain, "IMG_PWN", "IMG_PWN2", "javascript:", "data:image", "onerror", "<img", "src=")
	markdownHTMLMustContain(t, styled, "\x1b[4;36mlogo\x1b[0m", "\x1b[4;36mhttps://example.test/logo.png\x1b[0m", "\x1b[4;36mpixel\x1b[0m")
	if strings.Contains(styled, "\x1b[4;36msafe alt") || strings.Contains(styled, "\x1b[4;36mdata alt") {
		t.Errorf("unsafe image src was styled as a link: %q", styled)
	}
}

func TestMarkdownHTMLCommentsAndUnknownSafeTagsDegradeToContent(t *testing.T) {
	src := "before <!-- COMMENT_PWN --> after <unknown data-x=1>unknown <b>bold</b></unknown> <foo>plain</foo>"
	rows := renderMarkdownWithColor(src, 120, true)
	assertMarkdownRowInvariants(t, rows, 120)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "before", "after", "unknown bold plain")
	markdownHTMLMustNotContain(t, plain, "COMMENT_PWN", "<unknown", "</unknown>", "<foo>", "</foo>", "data-x")
	markdownHTMLMustContain(t, styled, "\x1b[1mbold\x1b[0m")
}

func TestMarkdownHTMLRawPreBlockContentStaysLiteral(t *testing.T) {
	src := "<pre>\nfirst\n\n| a | b |\n| -- | --- |\n`unclosed\n</pre>"
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := strings.Join(markdownRowsText(rows), "\n")
	markdownHTMLMustContain(t, plain, "first", "| a | b |", "| -- | --- |", "`unclosed")
	markdownHTMLMustNotContain(t, plain, "\\|", "<pre>", "</pre>", "┌")
}
