package clientcli

import (
	"strings"
	"testing"
)

func markdownHTMLStyledSingle(t *testing.T, src string, useColor bool) (string, string) {
	t.Helper()
	rows := renderMarkdownWithColor(src, 100, useColor)
	assertMarkdownRowInvariants(t, rows, 100)
	return strings.Join(markdownRowsText(rows), "\n"), strings.Join(markdownRowsStyled(rows), "\n")
}

func TestMarkdownHTMLColorSyntaxesForegroundAndBackground(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantPlain  string
		wantStyled string
	}{
		{"named basic fg and bg", `<span style="color:red;background-color:blue">X</span>`, "X", "\x1b[31;44mX\x1b[0m"},
		{"named basic white black gray", `<span style="color:white">W</span><span style="color:black">K</span><span style="color:gray">G</span>`, "WKG", "\x1b[37mW\x1b[0m\x1b[30mK\x1b[0m\x1b[90mG\x1b[0m"},
		{"named bright colors", `<span style="color:brightred">R</span><span style="color:brightwhite">W</span>`, "RW", "\x1b[91mR\x1b[0m\x1b[97mW\x1b[0m"},
		{"named orange maps to TrueColor", `<span style="color:orange">O</span>`, "O", "\x1b[38;2;255;165;0mO\x1b[0m"},
		{"hex rgb short", `<span style="color:#0f8">X</span>`, "X", "\x1b[38;2;0;255;136mX\x1b[0m"},
		{"hex rrggbb", `<span style="color:#ff6600">X</span>`, "X", "\x1b[38;2;255;102;0mX\x1b[0m"},
		{"rgb commas", `<span style="color:rgb(12, 34, 56)">X</span>`, "X", "\x1b[38;2;12;34;56mX\x1b[0m"},
		{"rgba ignores nonzero alpha", `<span style="color:rgba(12,34,56,0.5)">X</span>`, "X", "\x1b[38;2;12;34;56mX\x1b[0m"},
		{"rgb percent and modern slash", `<span style="color:rgb(100% 0% 0% / 50%)">X</span>`, "X", "\x1b[38;2;255;0;0mX\x1b[0m"},
		{"hsl green", `<span style="color:hsl(120, 100%, 50%)">X</span>`, "X", "\x1b[38;2;0;255;0mX\x1b[0m"},
		{"hsla background blue", `<span style="background-color:hsla(240, 100%, 50%, 0.5)">X</span>`, "X", "\x1b[48;2;0;0;255mX\x1b[0m"},
		{"ansi256 fg", `<span style="color:ansi256(208)">X</span>`, "X", "\x1b[38;5;208mX\x1b[0m"},
		{"ansi256 bg", `<span style="background-color:ansi256(17)">X</span>`, "X", "\x1b[48;5;17mX\x1b[0m"},
		{"ansi palette alias", `<span style="color:ansi(9)">X</span>`, "X", "\x1b[91mX\x1b[0m"},
		{"truecolor fg and bg", `<span style="color:#102030;background-color:rgb(255, 128, 0)">X</span>`, "X", "\x1b[38;2;16;32;48;48;2;255;128;0mX\x1b[0m"},
		{"font color and bgcolor attributes", `<font color="#ff0000" bgcolor="rgb(0,128,255)">F</font>`, "F", "\x1b[38;2;255;0;0;48;2;0;128;255mF\x1b[0m"},
		{"font named color attribute", `<font color="red">F</font>`, "F", "\x1b[31mF\x1b[0m"},
		{"inline style overrides font color", `<font color="red" style="color:blue">F</font>`, "F", "\x1b[34mF\x1b[0m"},
		{"font color plus style background", `<font color="red" style="background-color:yellow">F</font>`, "F", "\x1b[31;43mF\x1b[0m"},
		{"transparent background clears bg", `<span style="background-color:red"><span style="background-color:transparent">T</span></span>`, "T", "T"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain, styled := markdownHTMLStyledSingle(t, tc.src, true)
			if plain != tc.wantPlain {
				t.Errorf("plain = %q, want %q", plain, tc.wantPlain)
			}
			if styled != tc.wantStyled {
				t.Errorf("styled = %q, want %q", styled, tc.wantStyled)
			}
		})
	}
}

func TestMarkdownHTMLFullSGRAttributeMatrix(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantPlain  string
		wantStyled string
	}{
		{"b", `<b>B</b>`, "B", "\x1b[1mB\x1b[0m"},
		{"strong", `<strong>B</strong>`, "B", "\x1b[1mB\x1b[0m"},
		{"i", `<i>I</i>`, "I", "\x1b[3mI\x1b[0m"},
		{"em", `<em>I</em>`, "I", "\x1b[3mI\x1b[0m"},
		{"u", `<u>U</u>`, "U", "\x1b[4mU\x1b[0m"},
		{"ins", `<ins>U</ins>`, "U", "\x1b[4mU\x1b[0m"},
		{"s", `<s>S</s>`, "S", "\x1b[9mS\x1b[0m"},
		{"del", `<del>S</del>`, "S", "\x1b[9mS\x1b[0m"},
		{"strike", `<strike>S</strike>`, "S", "\x1b[9mS\x1b[0m"},
		{"small dim", `<small>D</small>`, "D", "\x1b[2mD\x1b[0m"},
		{"blink tag slow", `<blink>K</blink>`, "K", "\x1b[5mK\x1b[0m"},
		{"css font weight bold", `<span style="font-weight:bold">B</span>`, "B", "\x1b[1mB\x1b[0m"},
		{"css font weight bolder", `<span style="font-weight:bolder">B</span>`, "B", "\x1b[1mB\x1b[0m"},
		{"css font weight numeric", `<span style="font-weight:700">B</span>`, "B", "\x1b[1mB\x1b[0m"},
		{"css font style italic", `<span style="font-style:italic">I</span>`, "I", "\x1b[3mI\x1b[0m"},
		{"css font style oblique", `<span style="font-style:oblique">I</span>`, "I", "\x1b[3mI\x1b[0m"},
		{"css slow blink property", `<span style="-mote-blink: slow">S</span>`, "S", "\x1b[5mS\x1b[0m"},
		{"css rapid blink property", `<span style="-mote-blink: rapid">R</span>`, "R", "\x1b[6mR\x1b[0m"},
		{"css text decoration blink", `<span style="text-decoration: blink">B</span>`, "B", "\x1b[5mB\x1b[0m"},
		{"css overline", `<span style="text-decoration: overline">O</span>`, "O", "\x1b[53mO\x1b[0m"},
		{"css line through", `<span style="text-decoration: line-through">S</span>`, "S", "\x1b[9mS\x1b[0m"},
		{"css underline", `<span style="text-decoration: underline">U</span>`, "U", "\x1b[4mU\x1b[0m"},
		{"css combined decorations", `<span style="text-decoration: underline line-through overline">X</span>`, "X", "\x1b[4;9;53mX\x1b[0m"},
		{"css double underline", `<span style="text-decoration: underline; text-decoration-style: double">D</span>`, "D", "\x1b[4:2mD\x1b[0m"},
		{"css wavy underline token", `<span style="text-decoration: underline wavy">W</span>`, "W", "\x1b[4:3mW\x1b[0m"},
		{"css curly underline custom", `<span style="text-decoration: underline; -mote-underline-style: curly">C</span>`, "C", "\x1b[4:3mC\x1b[0m"},
		{"css full combination", `<span style="font-weight:bold;font-style:italic;text-decoration:underline line-through overline">C</span>`, "C", "\x1b[1;3;4;9;53mC\x1b[0m"},
		{"css filter invert reverse", `<span style="filter: invert(1)">R</span>`, "R", "\x1b[7mR\x1b[0m"},
		{"css filter invert percent", `<span style="filter: invert(100%)">R</span>`, "R", "\x1b[7mR\x1b[0m"},
		{"css visibility hidden conceal", `<span style="visibility: hidden">H</span>`, "H", "\x1b[8mH\x1b[0m"},
		{"css visibility collapse conceal", `<span style="visibility: collapse">H</span>`, "H", "\x1b[8mH\x1b[0m"},
		{"css opacity dim", `<span style="opacity: 0.5">D</span>`, "D", "\x1b[2mD\x1b[0m"},
		{"css opacity zero dim and conceal", `<span style="opacity: 0">Z</span>`, "Z", "\x1b[2;8mZ\x1b[0m"},
		{"css color transparent conceal", `<span style="color: transparent">T</span>`, "T", "\x1b[8mT\x1b[0m"},
		{"rgba zero alpha conceal", `<span style="color: rgba(255,0,0,0)">T</span>`, "T", "\x1b[8mT\x1b[0m"},
		{"mark default", `<mark>M</mark>`, "M", "\x1b[1;30;43mM\x1b[0m"},
		{"kbd bold", `<kbd>K</kbd>`, "K", "\x1b[1mK\x1b[0m"},
		{"code cyan", `<code>C</code>`, "C", "\x1b[36mC\x1b[0m"},
		{"underline shorthand color", `<span style="text-decoration: underline red">R</span>`, "R", "\x1b[4;58;5;1mR\x1b[0m"},
		{"underline color rgb", `<span style="text-decoration: underline; text-decoration-color: rgb(255,0,0)">R</span>`, "R", "\x1b[4;58;2;255;0;0mR\x1b[0m"},
		{"underline color ansi256", `<span style="text-decoration: underline; -mote-underline-color: ansi256(200)">C</span>`, "C", "\x1b[4;58;5;200mC\x1b[0m"},
		{"custom reverse conceal overline", `<span style="-mote-blink: rapid; -mote-reverse: true; -mote-conceal: true; -mote-overline: true">X</span>`, "X", "\x1b[6;7;8;53mX\x1b[0m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain, styled := markdownHTMLStyledSingle(t, tc.src, true)
			if plain != tc.wantPlain {
				t.Errorf("plain = %q, want %q", plain, tc.wantPlain)
			}
			if styled != tc.wantStyled {
				t.Errorf("styled = %q, want %q", styled, tc.wantStyled)
			}
		})
	}
}

func TestMarkdownHTMLNestedOverridesAndParentRestore(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantPlain  string
		wantStyled string
	}{
		{
			"font-weight normal clears bold and sibling restores",
			`**bold <span style="font-weight:normal">normal</span> bold2**`,
			"bold normal bold2",
			"\x1b[1mbold \x1b[0mnormal\x1b[1m bold2\x1b[0m",
		},
		{
			"nested color restores outer after child",
			`<span style="color:red">R<span style="color:blue">B</span>R2</span>`,
			"RBR2",
			"\x1b[31mR\x1b[0m\x1b[34mB\x1b[0m\x1b[31mR2\x1b[0m",
		},
		{
			"text-decoration none clears underline then restores",
			`<u>U<span style="text-decoration:none">plain</span>U2</u>`,
			"UplainU2",
			"\x1b[4mU\x1b[0mplain\x1b[4mU2\x1b[0m",
		},
		{
			"font-weight normal on b tag",
			`<b style="font-weight:normal">n</b>`,
			"n",
			"n",
		},
		{
			"text-decoration shorthand replaces u tag underline",
			`<u style="text-decoration:line-through">x</u>`,
			"x",
			"\x1b[9mx\x1b[0m",
		},
		{
			"nested b i combine",
			`<b><i>bi</i></b>`,
			"bi",
			"\x1b[1;3mbi\x1b[0m",
		},
		{
			"color parent plus b child",
			`<span style="color:red"><b>B</b></span>`,
			"B",
			"\x1b[1;31mB\x1b[0m",
		},
		{
			"b color u nested combination",
			`<b><span style="color:red"><u>x</u></span></b>`,
			"x",
			"\x1b[1;4;31mx\x1b[0m",
		},
		{
			"nested u and s combine",
			`<u><s>both</s></u>`,
			"both",
			"\x1b[4;9mboth\x1b[0m",
		},
		{
			"nested bold normal restores",
			`<span style="font-weight:bold">B<span style="font-weight:normal">n</span>B2</span>`,
			"BnB2",
			"\x1b[1mB\x1b[0mn\x1b[1mB2\x1b[0m",
		},
		{
			"nested background restore",
			`<span style="background-color:blue">B<span style="background-color:red">R</span>B2</span>`,
			"BRB2",
			"\x1b[44mB\x1b[0m\x1b[41mR\x1b[0m\x1b[44mB2\x1b[0m",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain, styled := markdownHTMLStyledSingle(t, tc.src, true)
			if plain != tc.wantPlain {
				t.Errorf("plain = %q, want %q", plain, tc.wantPlain)
			}
			if styled != tc.wantStyled {
				t.Errorf("styled = %q, want %q", styled, tc.wantStyled)
			}
		})
	}
}

func TestMarkdownHTMLNoColorSuppressesAllColorButKeepsStructuralSGR(t *testing.T) {
	src := `<span style="color:red;background-color:blue;text-decoration:underline;text-decoration-color:green;font-weight:bold;filter:invert(1);opacity:0.5">X</span>`
	plain, styled := markdownHTMLStyledSingle(t, src, true)
	if plain != "X" {
		t.Fatalf("plain = %q", plain)
	}
	const wantColor = "\x1b[1;2;4;7;31;44;58;5;2mX\x1b[0m"
	if styled != wantColor {
		t.Errorf("colour styled = %q, want %q", styled, wantColor)
	}
	// useColor=false suppresses every colour sequence (fg, bg, underline colour)
	// while retaining the structural attributes.
	_, plainMode := markdownHTMLStyledSingle(t, src, false)
	const wantStructural = "\x1b[1;2;4;7mX\x1b[0m"
	if plainMode != wantStructural {
		t.Errorf("useColor=false styled = %q, want %q", plainMode, wantStructural)
	}
	if strings.Contains(plainMode, ";31") || strings.Contains(plainMode, ";44") || strings.Contains(plainMode, "58;") || strings.Contains(plainMode, "38;") || strings.Contains(plainMode, "48;") {
		t.Errorf("useColor=false leaked colour codes: %q", plainMode)
	}

	t.Setenv("NO_COLOR", "1")
	if markdownColorEnabled() {
		t.Fatal("NO_COLOR=1 should disable colour")
	}
	rows := renderMarkdown(src, 80)
	assertMarkdownRowInvariants(t, rows, 80)
	noColorStyled := strings.Join(markdownRowsStyled(rows), "\n")
	if noColorStyled != wantStructural {
		t.Errorf("NO_COLOR styled = %q, want %q", noColorStyled, wantStructural)
	}
	// Color-only markup also drops its colour under NO_COLOR but keeps shapes.
	rows = renderMarkdown(`<b><span style="color:red;background-color:blue">B</span></b> <mark>M</mark> <u style="text-decoration-color:red">U</u>`, 80)
	assertMarkdownRowInvariants(t, rows, 80)
	got := strings.Join(markdownRowsStyled(rows), "\n")
	if strings.Contains(got, "31m") || strings.Contains(got, "44m") || strings.Contains(got, "43m") || strings.Contains(got, "58;") {
		t.Errorf("NO_COLOR leaked colours: %q", got)
	}
	markdownHTMLMustContain(t, got, "\x1b[1mB\x1b[0m", "\x1b[1mM\x1b[0m", "\x1b[4mU\x1b[0m")
}

func TestMarkdownHTMLStyleInjectionAndUnsafeValuesRejected(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantPlain  string
		wantStyled string
	}{
		{
			"braces and url/expression reject the whole style",
			`<span style="color:url(javascript:alert(1));background-color:expression(alert(1));font-weight:bold}body{color:red">safe</span>`,
			"safe", "safe",
		},
		{
			"unsafe declaration dropped but safe siblings kept",
			`<span style="color:red; background-color:url(javascript:alert(1)); font-weight:bold">ok</span>`,
			"ok", "\x1b[1;31mok\x1b[0m",
		},
		{
			"unknown properties ignored",
			`<span style="color:red;position:fixed;top:0;width:expression(alert(1));font-style:italic">ok</span>`,
			"ok", "\x1b[3;31mok\x1b[0m",
		},
		{
			"unsafe font weight value dropped",
			`<span style="font-weight: expression(alert(1))">x</span>`,
			"x", "x",
		},
		{
			"unknown background image has no effect",
			`<span style="color:red; background-image:url(https://evil.test/x.png)">x</span>`,
			"x", "\x1b[31mx\x1b[0m",
		},
		{
			"control byte injected into style attribute rejects style",
			"<span style=\"color:red&#27;[31m;font-weight:bold\">x</span>",
			"x", "x",
		},
		{
			"unknown props ignored but whitelisted combine",
			`<span style="font-weight:bolder;unknown-prop:whatever;text-decoration:underline">x</span>`,
			"x", "\x1b[1;4mx\x1b[0m",
		},
		{
			"opacity expression dropped",
			`<span style="opacity: expression(1)">x</span>`,
			"x", "x",
		},
		{
			"important suffix supported safely",
			`<span style="color:red !important; font-weight:bold !important">x</span>`,
			"x", "\x1b[1;31mx\x1b[0m",
		},
		{
			"url background shorthand rejected",
			`<span style="background:url(https://evil.test/x)">x</span>`,
			"x", "x",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain, styled := markdownHTMLStyledSingle(t, tc.src, true)
			if plain != tc.wantPlain {
				t.Errorf("plain = %q, want %q", plain, tc.wantPlain)
			}
			if styled != tc.wantStyled {
				t.Errorf("styled = %q, want %q", styled, tc.wantStyled)
			}
			if strings.Contains(plain, "url(") || strings.Contains(plain, "expression(") || strings.Contains(plain, "javascript:") || strings.Contains(plain, "alert(1)") {
				t.Errorf("unsafe CSS leaked into visible text: %q", plain)
			}
		})
	}
}

func TestMarkdownHTMLColoredShapedTableWidthsAndRawTableBgcolor(t *testing.T) {
	src := strings.Join([]string{
		"| 名称 | 颜色 | 形状 |",
		"| :--- | :---: | ---: |",
		"| 苹果 | <span style=\"color:red;background-color:blue\">红</span> | <b><u>粗下划线</u></b> |",
		"| 香蕉 | <span style=\"color:#00ff00\">绿</span> | <s>删除线</s> |",
	}, "\n")
	for _, width := range []int{30, 42, 60} {
		rows := renderMarkdownWithColor(src, width, true)
		assertMarkdownRowInvariants(t, rows, width)
		if !markdownTableHasBox(rows) {
			t.Fatalf("width %d: colored table unexpectedly degraded:\n%s", width, markdownTableJoined(rows))
		}
		plain := markdownTableJoined(rows)
		styled := strings.Join(markdownRowsStyled(rows), "\n")
		markdownHTMLMustContain(t, plain, "苹果", "香蕉", "红", "绿", "粗下划线", "删除线")
		markdownHTMLMustNotContain(t, plain, "<span", "<b>", "<u>", "<s>", "style=", "#00ff00")
		markdownHTMLMustContain(t, styled,
			"\x1b[1;36m名称\x1b[0m",
			"\x1b[31;44m红\x1b[0m",
			"\x1b[1;4m粗下划线\x1b[0m",
			"\x1b[38;2;0;255;0m绿\x1b[0m",
			"\x1b[9m删除线\x1b[0m",
		)
		firstW := displayWidth(markdownRowsText(rows)[0])
		for i, r := range rows {
			if w := displayWidth(r.text); w != firstW {
				t.Errorf("width %d row %d width = %d, want uniform %d: %q", width, i, w, firstW, r.text)
			}
		}
	}

	// Table-level legacy bgcolor travels through the HTML tree to every row.
	rawTable := `<table bgcolor="#102030"><tr><td>X</td></tr></table>`
	rows := renderMarkdownWithColor(rawTable, 40, true)
	assertMarkdownRowInvariants(t, rows, 40)
	plain := markdownTableJoined(rows)
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	markdownHTMLMustContain(t, plain, "X")
	markdownHTMLMustContain(t, styled, "48;2;16;32;48mX")
}

func TestMarkdownHTMLStyledCJKWrapReopensFullSGR(t *testing.T) {
	src := `<span style="font-weight:bold;color:#ff8800;background-color:rgb(0,0,64);text-decoration:underline double">` + strings.Repeat("中", 12) + `</span>`
	rows := renderMarkdownWithColor(src, 10, true)
	if len(rows) < 2 {
		t.Fatalf("styled CJK did not wrap: %q", markdownRowsText(rows))
	}
	assertMarkdownRowInvariants(t, rows, 10)
	const prefix = "\x1b[1;4:2;38;2;255;136;0;48;2;0;0;64m"
	for i, r := range rows {
		if displayWidth(r.text) > 10 {
			t.Errorf("row %d CJK width %d > 10: %q", i, displayWidth(r.text), r.text)
		}
		if !strings.HasPrefix(r.styled, prefix) || !strings.HasSuffix(r.styled, "\x1b[0m") {
			t.Errorf("row %d did not re-open/close the complete SGR style: %q", i, r.styled)
		}
	}
	if got := strings.Join(markdownRowsText(rows), ""); got != strings.Repeat("中", 12) {
		t.Errorf("wrapped styled CJK lost characters: %q", got)
	}
}
