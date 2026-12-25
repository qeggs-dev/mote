package clientcli

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

// SGR parameters may carry colon subparameters such as 4:2 (double underline)
// and 4:3 (curly underline) in addition to classic numeric parameters.
var markdownSGRRE = regexp.MustCompile("\x1b\\[[0-9;:]*m")

func markdownRowsText(rows []renderedLog) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.text
	}
	return out
}

func markdownRowsStyled(rows []renderedLog) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.styled
	}
	return out
}

// assertMarkdownRowInvariants checks the two core safety/width invariants:
// visible text is plain and fits the width, and styled contains only our SGR
// codes around exactly the same visible text.
func assertMarkdownRowInvariants(t *testing.T, rows []renderedLog, width int) {
	t.Helper()
	for i, r := range rows {
		if strings.ContainsRune(r.text, '\x1b') {
			t.Errorf("row %d text contains ESC: %q", i, r.text)
		}
		if strings.ContainsAny(r.text, "\x07\x08\x7f") {
			t.Errorf("row %d text contains a control character: %q", i, r.text)
		}
		if w := displayWidth(r.text); w > width {
			t.Errorf("row %d visible width %d > %d: %q", i, w, width, r.text)
		}
		if r.styled == "" {
			continue
		}
		if strings.ContainsAny(r.styled, "\x07\x08\x7f") {
			t.Errorf("row %d styled contains a control character", i)
		}
		visible := markdownSGRRE.ReplaceAllString(r.styled, "")
		if strings.ContainsRune(visible, '\x1b') {
			t.Errorf("row %d styled contains a non-SGR ESC sequence: %q", i, r.styled)
		}
		if visible != r.text {
			t.Errorf("row %d: styled visible text %q != plain text %q", i, visible, r.text)
		}
	}
}

func TestMarkdownRenderingElements(t *testing.T) {
	src := strings.Join([]string{
		"# Main Title",
		"",
		"A paragraph with **bold**, *italic*, _also italic_, and \x60inline code\x60.",
		"It links to [docs](https://example.test/path) nicely.",
		"",
		"## Section",
		"> quoted **wise** words",
		"",
		"- first item",
		"- second item",
		"  - nested item",
		"1. one",
		"2. two",
		"",
		"---",
		"",
		"\x60\x60\x60go",
		"  func main() {",
		"    fmt.Println(\"hi\")",
		"  }",
		"\x60\x60\x60",
		"",
		"Ending paragraph.",
	}, "\n")
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")

	for _, want := range []string{
		"Main Title",
		"A paragraph with bold, italic, also italic, and inline code.",
		"It links to docs (https://example.test/path) nicely.",
		"Section",
		"│ quoted wise words",
		"• first item",
		"• second item",
		"  • nested item",
		"1. one",
		"2. two",
		"  func main() {",
		"    fmt.Println(\"hi\")",
		"  }",
		"Ending paragraph.",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("rendered Markdown missing %q\n%s", want, plain)
		}
	}
	for _, unwanted := range []string{"**", "\x60\x60\x60", "# Main", "[docs]", "\x60inline"} {
		if strings.Contains(plain, unwanted) {
			t.Errorf("rendered Markdown leaked markup %q\n%s", unwanted, plain)
		}
	}
	for _, want := range []string{
		"\x1b[1;4;36mMain Title\x1b[0m",
		"\x1b[1;36mSection",
		"\x1b[1mbold",
		"\x1b[3mitalic",
		"\x1b[3malso italic",
		"\x1b[36minline code",
		"\x1b[4;36mdocs",
		"\x1b[4;36mhttps://example.test/path",
		"\x1b[2;36m│ ",
		"\x1b[1;36m• ",
		"\x1b[36m  func main() {",
		"\x1b[2m" + strings.Repeat("─", 80),
	} {
		if !strings.Contains(styled, want) {
			t.Errorf("rendered Markdown styles missing %q\n%s", want, styled)
		}
	}
	foundRule := false
	for _, r := range markdownRowsText(rows) {
		if r == strings.Repeat("─", 80) {
			foundRule = true
		}
	}
	if !foundRule {
		t.Error("horizontal rule did not render as a full-width line")
	}
	codeLine := false
	for _, r := range markdownRowsText(rows) {
		if r == "    fmt.Println(\"hi\")" {
			codeLine = true
		}
	}
	if !codeLine {
		t.Error("fenced code block lost its original indentation")
	}
}

func TestMarkdownNestedUnclosedAndLegacyCases(t *testing.T) {
	lines := []string{
		"**bold and *italic* text**",
		"*italic with **bold** inside*",
		"***both***",
		"**bold _under_ end**",
		"snake_case_name and foo_bar",
		"**unclosed bold",
		"**bold *italic*",
		"\x60unclosed code",
		"[unclosed](https://x.test",
		"~~gone~~ and \\*literal\\*",
		"\x60**code is not bold**\x60",
	}
	rows := renderMarkdownWithColor(strings.Join(lines, "\n"), 100, true)
	assertMarkdownRowInvariants(t, rows, 100)
	texts := markdownRowsText(rows)
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	if len(texts) != len(lines) {
		t.Fatalf("rows = %d, want %d: %q", len(texts), len(lines), texts)
	}
	want := []string{
		"bold and italic text",
		"italic with bold inside",
		"both",
		"bold under end",
		"snake_case_name and foo_bar",
		"**unclosed bold",
		"**bold italic",
		"\x60unclosed code",
		"[unclosed](https://x.test",
		"gone and *literal*",
		"**code is not bold**",
	}
	for i, w := range want {
		if texts[i] != w {
			t.Errorf("row %d = %q, want %q", i, texts[i], w)
		}
	}
	for _, w := range []string{
		"\x1b[1;3mitalic",
		"\x1b[1;3mbold",
		"\x1b[1;3mboth",
		"\x1b[1;3munder",
		"\x1b[9mgone",
	} {
		if !strings.Contains(styled, w) {
			t.Errorf("nested style %q missing\n%s", w, styled)
		}
	}
	for _, bad := range []string{"\x1b[3msnake", "\x1b[1m**unclosed", "\x1b[3munclosed", "\x1b[1m**code"} {
		if strings.Contains(styled, bad) {
			t.Errorf("unclosed/literal text got styled: %q", bad)
		}
	}
	if !strings.Contains(styled, "\x1b[36m**code is not bold**") {
		t.Errorf("inline code content was not rendered literally: %s", styled)
	}

	// An unclosed fence still renders the remainder as code without panicking.
	unclosedFence := "\x60\x60\x60\nline one\n  line two"
	rows = renderMarkdownWithColor(unclosedFence, 40, true)
	assertMarkdownRowInvariants(t, rows, 40)
	if got := strings.Join(markdownRowsText(rows), "\n"); got != "line one\n  line two" {
		t.Fatalf("unclosed fence text = %q", got)
	}
}

func TestMarkdownSanitizesModelEscapesAndControls(t *testing.T) {
	l := &logView{}
	raw := "# Head \x1b[31mRED\x1b[0m\n\nHello \x1b]0;pwn\x07 **bold** \x9b31mX\n\n\x09tabbed \x08 \x7f end"
	l.appendMarkdown(raw)
	for _, b := range l.blocks {
		if strings.ContainsAny(b.markdown, "\x1b\x07\x08\x7f") {
			t.Fatalf("stored Markdown source kept raw control bytes: %q", b.markdown)
		}
	}
	rows := l.renderLines(60)
	assertMarkdownRowInvariants(t, rows, 60)
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	for _, want := range []string{"Head", "[31mRED", "bold", "tabbed", "end"} {
		if !strings.Contains(plain, want) {
			t.Errorf("sanitised Markdown missing %q\n%s", want, plain)
		}
	}
	if strings.Contains(styled, "\x1b[31m") || strings.Contains(styled, "\x1b]") {
		t.Errorf("model escape leaked into styled output: %q", styled)
	}
	if !strings.Contains(styled, "\x1b[1mbold") {
		t.Errorf("bold after sanitisation was not rendered: %q", styled)
	}
	// Directly rendered rows must also only contain SGR escapes.
	for _, r := range rows {
		vis := markdownSGRRE.ReplaceAllString(r.styled, "")
		if strings.ContainsRune(vis, '\x1b') {
			t.Fatalf("non-SGR escape in rendered line: %q", r.styled)
		}
	}

	// Defense in depth: calling the renderer directly with raw model ESC is
	// sanitised too, not only the logView append path.
	direct := renderMarkdownWithColor("# H \x1b[31mRED\x1b[0m\n**b**", 40, true)
	assertMarkdownRowInvariants(t, direct, 40)
	if strings.Contains(strings.Join(markdownRowsStyled(direct), "\n"), "\x1b[31m") {
		t.Fatalf("direct renderer leaked a raw model SGR: %q", markdownRowsStyled(direct))
	}
}

func TestMarkdownCJKAndStyleCarryAcrossWrap(t *testing.T) {
	src := "**" + strings.Repeat("中", 12) + "**"
	rows := renderMarkdownWithColor(src, 10, true)
	if len(rows) < 2 {
		t.Fatalf("CJK bold did not wrap: %q", markdownRowsText(rows))
	}
	for i, r := range rows {
		if displayWidth(r.text) > 10 {
			t.Errorf("row %d CJK width %d > 10: %q", i, displayWidth(r.text), r.text)
		}
		if !strings.HasPrefix(r.styled, "\x1b[1m") {
			t.Errorf("row %d did not re-open bold after wrap: %q", i, r.styled)
		}
		if !strings.HasSuffix(r.styled, "\x1b[0m") {
			t.Errorf("row %d is not reset at line end: %q", i, r.styled)
		}
		if markdownSGRRE.ReplaceAllString(r.styled, "") != r.text {
			t.Errorf("row %d styled visible text mismatch: %q vs %q", i, r.styled, r.text)
		}
	}
	if got := strings.Join(markdownRowsText(rows), ""); got != strings.Repeat("中", 12) {
		t.Errorf("wrapped CJK lost characters: %q", got)
	}

	mixed := "**这是一段很长的中文粗体文本，用来验证折行。** 接着是 *斜体中文* 和 \x60代码内容中文\x60 以及 [链接中文](https://例子.test/路径)。"
	rows = renderMarkdownWithColor(mixed, 14, true)
	assertMarkdownRowInvariants(t, rows, 14)
	flat := strings.ReplaceAll(strings.Join(markdownRowsText(rows), ""), "\n", "")
	for _, want := range []string{"这是一段很长的中文粗体文本", "斜体中文", "代码内容中文", "链接中文", "https://例子.test/路径"} {
		if !strings.Contains(flat, want) {
			t.Errorf("wrapped mixed Markdown lost %q: %q", want, flat)
		}
	}
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	if !strings.Contains(styled, "\x1b[1m") || !strings.Contains(styled, "\x1b[3m") || !strings.Contains(styled, "\x1b[4;36m") {
		t.Errorf("wrapped mixed Markdown lost styles: %q", styled)
	}
}

func TestMarkdownNoColorEnvironment(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if markdownColorEnabled() {
		t.Fatal("NO_COLOR=1 should disable colour")
	}
	src := "# Title\n**bold** and [link](https://x.test) and \x60code\x60"
	rows := renderMarkdown(src, 80)
	assertMarkdownRowInvariants(t, rows, 80)
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	if strings.Contains(styled, "36m") || strings.Contains(styled, "35m") || strings.Contains(styled, "31m") {
		t.Errorf("NO_COLOR output still has colour codes: %q", styled)
	}
	if !strings.Contains(styled, "\x1b[1m") || !strings.Contains(styled, "\x1b[4m") {
		t.Errorf("structural styles should remain under NO_COLOR: %q", styled)
	}

	t.Setenv("NO_COLOR", "")
	if !markdownColorEnabled() {
		t.Fatal("empty NO_COLOR should leave colour enabled")
	}
	rows = renderMarkdown(src, 80)
	if styled := strings.Join(markdownRowsStyled(rows), "\n"); !strings.Contains(styled, "\x1b[1;4;36mTitle") {
		t.Errorf("colour should return without NO_COLOR: %q", styled)
	}
}

func TestMarkdownTranscriptToolAndScrollCompatibility(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	u := testUI(80, 24)
	res := wire.SendMessageResponse{
		ToolCalls: 1,
		Messages: []llm.Message{
			turnUser("show markdown"),
			turnAssistant("# Heading\n\nSome **bold** and \x60code\x60 text.\n\n- bullet\n- item\n\n" + strings.Repeat("Long markdown paragraph with words. ", 12)),
			{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Arguments: "{\"description\":\"读取 file\",\"path\":\"a.txt\"}"}}},
			turnTool("c1", "**not markdown**\nraw result"),
			turnAssistant("## Final\n**Done**"),
		},
	}
	u.applyTurn(res)
	rows := u.log.renderLines(innerWidth(80))
	assertMarkdownRowInvariants(t, rows, innerWidth(80))
	plain := strings.Join(markdownRowsText(rows), "\n")
	for _, want := range []string{"Heading", "Some bold and code text.", "• bullet", "Long markdown paragraph", "→ [1] read_file · 读取 file", "Done"} {
		if !strings.Contains(plain, want) {
			t.Errorf("transcript missing %q\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "# Heading") || strings.Contains(plain, "**bold**") {
		t.Error("assistant Markdown markers leaked into transcript")
	}
	if strings.Contains(plain, "raw result") || strings.Contains(plain, "**not markdown**") {
		t.Error("folded tool result leaked into transcript")
	}

	// Render the actual frame: all rows must fit and contain no plain markup.
	frame := u.renderFrame()
	for _, line := range strings.Split(stripANSI(frame), "\r\n") {
		if displayWidth(line) > 80 {
			t.Errorf("frame line too wide: %q", line)
		}
	}
	if !strings.Contains(stripANSI(frame), "Heading") || strings.Contains(stripANSI(frame), "**bold**") {
		t.Error("frame does not contain rendered Markdown correctly")
	}
	if !strings.Contains(frame, "\x1b[1m") {
		t.Error("frame lost Markdown SGR styling")
	}

	// Expanding the tool shows raw tool text without Markdown styling/leaks.
	pressKey(u, keyEsc)
	_ = enterColon(t, u, "expand 1")
	after := u.log.renderLines(innerWidth(80))
	assertMarkdownRowInvariants(t, after, innerWidth(80))
	foundRaw := false
	for _, r := range after {
		if strings.TrimSpace(r.text) == "**not markdown**" {
			foundRaw = true
			if r.styled != "" {
				t.Errorf("tool result was Markdown-styled: %q", r.styled)
			}
		}
	}
	if !foundRaw {
		t.Errorf("expanded tool result text missing: %q", markdownRowsText(after))
	}

	// PageUp still scrolls through the (now taller) mixed transcript.
	if u.maxScroll() == 0 {
		t.Fatal("markdown transcript should be scrollable")
	}
	pressKey(u, keyPageUp)
	if u.scroll == 0 {
		t.Fatal("PageUp did not scroll a Markdown transcript")
	}
	pressKey(u, keyPageDown)
	if u.scroll != 0 {
		t.Fatal("PageDown did not return to the tail")
	}

	// User echoes and command-like plain blocks are not Markdown-formatted.
	u.log.appendUser("**user literal**")
	last := u.log.renderLines(innerWidth(80))
	for _, r := range last {
		if strings.Contains(r.text, "**user literal**") && r.styled != "" {
			t.Errorf("user echo got Markdown styling: %q", r.styled)
		}
	}
}

func TestMarkdownHistoryReplayUsesRenderer(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.sessions = []store.Session{{ID: "ses_md", Title: "MD"}}
	st.messages["ses_md"] = []llm.Message{
		{Role: llm.RoleUser, Content: "show"},
		{Role: llm.RoleAssistant, Content: "# History Heading\n\nSome **bold** text and a list:\n\n1. one\n2. two"},
	}
	r, _ := newTestRepl(t, srv.URL)
	r.current = "ses_md"
	u := testUI(80, 24)
	pressKey(u, keyEsc)
	u.runHistory(r)
	rows := u.log.renderLines(innerWidth(80))
	assertMarkdownRowInvariants(t, rows, innerWidth(80))
	plain := strings.Join(markdownRowsText(rows), "\n")
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	for _, want := range []string{"[user] show", "[assistant]", "History Heading", "Some bold text and a list:", "1. one", "2. two"} {
		if !strings.Contains(plain, want) {
			t.Errorf("history Markdown missing %q\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "# History Heading") || strings.Contains(plain, "**bold**") {
		t.Error("history replay leaked Markdown markup")
	}
	if !strings.Contains(styled, "\x1b[1;4;36mHistory Heading") || !strings.Contains(styled, "\x1b[1mbold") {
		t.Errorf("history replay was not rendered with styles: %q", styled)
	}
}

func TestMarkdownLineModeStaysPlainText(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.reply = func(id, text string) []llm.Message {
		return []llm.Message{{Role: llm.RoleAssistant, Content: "# Raw Heading\n\nSome **bold** and *italic* text."}}
	}
	var out, errOut bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader("hello\n/quit\n"), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "# Raw Heading") || !strings.Contains(got, "**bold**") {
		t.Errorf("line mode altered Markdown text:\n%s", got)
	}
	if strings.Contains(got, "\x1b[") {
		t.Errorf("line mode emitted ANSI sequences:\n%s", got)
	}
}
