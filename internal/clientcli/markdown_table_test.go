package clientcli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/wire"
)

const markdownTableBorderRunes = "┌┬┐├┼┤└┴┘│─"

func markdownTableJoined(rows []renderedLog) string {
	return strings.Join(markdownRowsText(rows), "\n")
}

func markdownTableMaxWidth(rows []renderedLog) int {
	m := 0
	for _, r := range rows {
		if w := displayWidth(r.text); w > m {
			m = w
		}
	}
	return m
}

func markdownTableHasBox(rows []renderedLog) bool {
	return strings.ContainsAny(markdownTableJoined(rows), "┌┬┐├┼┤└┴┘│")
}

// markdownTableCompact strips whitespace and box-drawing runes so content
// preservation can be checked without depending on wrap positions.
func markdownTableCompact(rows []renderedLog) string {
	var b strings.Builder
	for _, r := range rows {
		for _, ch := range r.text {
			if unicode.IsSpace(ch) || strings.ContainsRune(markdownTableBorderRunes, ch) {
				continue
			}
			b.WriteRune(ch)
		}
	}
	return b.String()
}

// markdownTableColumnText joins each box-table column across its physical
// wrapped lines with padding spaces removed, so wrapped cell content can be
// compared without other columns interleaving between its fragments.
func markdownTableColumnText(rows []renderedLog) []string {
	var cols []string
	for _, r := range rows {
		t := r.text
		if !strings.HasPrefix(t, "│") || !strings.HasSuffix(t, "│") {
			continue
		}
		parts := strings.Split(t, "│")
		if len(parts) < 3 {
			continue
		}
		for i := 1; i < len(parts)-1; i++ {
			for len(cols) < i {
				cols = append(cols, "")
			}
			cols[i-1] += strings.ReplaceAll(parts[i], " ", "")
		}
	}
	return cols
}

func markdownTableCellTexts(cells []mdTableCell) []string {
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = markdownSpansPlain(c.spans)
	}
	return out
}

func TestMarkdownTableParsingAndStructure(t *testing.T) {
	src := strings.Join([]string{
		"| Name | Qty | Price |",
		"| :--- | :---: | ---: |",
		"| Apple | 2 | 1.50 |",
		"| Pear | 10 | 12.00 |",
		"",
		"After paragraph",
	}, "\n")
	lines := strings.Split(src, "\n")
	table, next, ok := parseMarkdownTable(lines, 0)
	if !ok {
		t.Fatal("valid GFM table was not recognised")
	}
	if next != 4 {
		t.Errorf("next = %d, want 4 (blank line ends the table)", next)
	}
	if len(table.header) != 3 || len(table.rows) != 2 {
		t.Fatalf("parsed table = %d header cols, %d rows", len(table.header), len(table.rows))
	}
	if got := strings.Join(markdownTableCellTexts(table.header), ","); got != "Name,Qty,Price" {
		t.Errorf("header cells = %q", got)
	}
	if table.aligns[0] != mdAlignLeft || table.aligns[1] != mdAlignCenter || table.aligns[2] != mdAlignRight {
		t.Errorf("aligns = %v, want left, center, right", table.aligns)
	}
	if got := strings.Join(markdownTableCellTexts(table.rows[0]), ","); got != "Apple,2,1.50" {
		t.Errorf("row 0 cells = %q", got)
	}
	if got := strings.Join(markdownTableCellTexts(table.rows[1]), ","); got != "Pear,10,12.00" {
		t.Errorf("row 1 cells = %q", got)
	}

	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	texts := markdownRowsText(rows)
	want := []string{
		"┌───────┬─────┬───────┐",
		"│ Name  │ Qty │ Price │",
		"├───────┼─────┼───────┤",
		"│ Apple │  2  │  1.50 │",
		"│ Pear  │ 10  │ 12.00 │",
		"└───────┴─────┴───────┘",
		"",
		"After paragraph",
	}
	if len(texts) != len(want) {
		t.Fatalf("rendered %d rows, want %d:\n%s", len(texts), len(want), strings.Join(texts, "\n"))
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, texts[i], want[i])
		}
	}
	const tableWidth = 23
	for i := 0; i < 6; i++ {
		if w := displayWidth(texts[i]); w != tableWidth {
			t.Errorf("table row %d width = %d, want %d: %q", i, w, tableWidth, texts[i])
		}
	}
	top, sep, bottom := texts[0], texts[2], texts[5]
	if !strings.HasPrefix(top, "┌") || !strings.HasSuffix(top, "┐") || strings.Count(top, "┬") != 2 {
		t.Errorf("bad top border: %q", top)
	}
	if !strings.HasPrefix(sep, "├") || !strings.HasSuffix(sep, "┤") || strings.Count(sep, "┼") != 2 {
		t.Errorf("bad header separator: %q", sep)
	}
	if !strings.HasPrefix(bottom, "└") || !strings.HasSuffix(bottom, "┘") || strings.Count(bottom, "┴") != 2 {
		t.Errorf("bad bottom border: %q", bottom)
	}
	for i := 1; i < 5; i++ {
		line := texts[i]
		if i == 2 {
			continue
		}
		if !strings.HasPrefix(line, "│") || !strings.HasSuffix(line, "│") || strings.Count(line, "│") != 4 {
			t.Errorf("content row %d lacks continuous borders: %q", i, line)
		}
		if strings.ContainsRune(line, '|') || strings.Contains(line, "---") {
			t.Errorf("content row %d leaked raw Markdown markup: %q", i, line)
		}
	}
	joinedStyled := strings.Join(markdownRowsStyled(rows), "\n")
	if !strings.Contains(joinedStyled, "\x1b[1;36mName") {
		t.Errorf("header is not emphasised with bold cyan: %q", joinedStyled)
	}
	if strings.Contains(texts[3], "\x1b") {
		t.Errorf("plain row contains ANSI: %q", texts[3])
	}
}

func TestMarkdownTableOuterPipesOptional(t *testing.T) {
	src := "A | B\n:--- | ---:\n1 | 2\nleft | right"
	table, next, ok := parseMarkdownTable(strings.Split(src, "\n"), 0)
	if !ok || next != 4 {
		t.Fatalf("table without outer pipes: ok=%v next=%d", ok, next)
	}
	if len(table.header) != 2 || len(table.rows) != 2 {
		t.Fatalf("table shape = %d cols, %d rows", len(table.header), len(table.rows))
	}
	if got := strings.Join(markdownTableCellTexts(table.header), ","); got != "A,B" {
		t.Errorf("header cells = %q", got)
	}
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	if !markdownTableHasBox(rows) {
		t.Fatalf("outer-pipe-optional table did not render as a box:\n%s", markdownTableJoined(rows))
	}
	plain := markdownTableJoined(rows)
	if strings.ContainsRune(plain, '|') {
		t.Errorf("rendered table leaked ASCII pipe: %q", plain)
	}
	for _, want := range []string{"A", "B", "left", "right"} {
		if !strings.Contains(plain, want) {
			t.Errorf("rendered table missing %q:\n%s", want, plain)
		}
	}

	// Trailing-only outer pipe and a single-column table with outer pipes.
	single := "| Only |\n| --- |\n| value |"
	srows := renderMarkdownWithColor(single, 80, true)
	assertMarkdownRowInvariants(t, srows, 80)
	got := markdownRowsText(srows)
	if len(got) != 5 {
		t.Fatalf("single-column table rows = %d, want 5: %q", len(got), got)
	}
	if got[1] != "│ Only  │" || got[3] != "│ value │" {
		t.Errorf("single-column table content = %q, %q", got[1], got[3])
	}
	trailing := "A | B |\n--- | --- |\n1 | 2 |"
	if _, _, ok := parseMarkdownTable(strings.Split(trailing, "\n"), 0); !ok {
		t.Error("row with trailing outer pipes only was not recognised")
	}
}

func TestMarkdownTableInvalidDelimiterStaysParagraph(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"short dashes", "| a | b |\n| -- | --- |\n| 1 | 2 |"},
		{"single dash", "| a |\n| - |\n| 1 |"},
		{"colon only", "| a | b |\n| : | --- |\n| 1 | 2 |"},
		{"mismatch fewer", "| a | b |\n| --- |\n| 1 | 2 |"},
		{"mismatch more", "| a | b |\n| --- | --- | --- |\n| 1 | 2 |"},
		{"junk delimiter cell", "| a | b |\n| --- | xyz |\n| 1 | 2 |"},
		{"spaces inside dashes", "| a | b |\n| - - - | --- |\n| 1 | 2 |"},
		{"no pipe in delimiter", "| a | b |\n---\n| 1 | 2 |"},
		{"empty delimiter cell", "| a | b |\n| --- |  |\n| 1 | 2 |"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, ok := parseMarkdownTable(strings.Split(tc.src, "\n"), 0); ok {
				t.Fatalf("invalid delimiter was accepted as a table: %q", tc.src)
			}
			rows := renderMarkdownWithColor(tc.src, 80, true)
			assertMarkdownRowInvariants(t, rows, 80)
			plain := markdownTableJoined(rows)
			if markdownTableHasBox(rows) {
				t.Errorf("invalid table emitted box drawing:\n%s", plain)
			}
			if !strings.Contains(plain, "| a |") && !strings.Contains(plain, "| a | b |") {
				t.Errorf("invalid table lost raw Markdown header:\n%s", plain)
			}
		})
	}
}

func TestMarkdownTableEscapedPipesAndInlineCode(t *testing.T) {
	src := strings.Join([]string{
		"Expr | Meaning",
		"--- | ---",
		"a \\| b | pipe \\| inside",
		"`x \\| y` | code pipe",
		"**bold \\| text** | [link](https://e.test)",
	}, "\n")
	table, _, ok := parseMarkdownTable(strings.Split(src, "\n"), 0)
	if !ok {
		t.Fatal("table with escaped pipes was not recognised")
	}
	if len(table.header) != 2 || len(table.rows) != 3 {
		t.Fatalf("escaped-pipe table shape = %d cols, %d rows", len(table.header), len(table.rows))
	}
	wantRows := [][]string{
		{"a | b", "pipe | inside"},
		{"x | y", "code pipe"},
		{"bold | text", "link (https://e.test)"},
	}
	for ri, want := range wantRows {
		got := markdownTableCellTexts(table.rows[ri])
		for ci := range want {
			if got[ci] != want[ci] {
				t.Errorf("cell[%d][%d] = %q, want %q", ri, ci, got[ci], want[ci])
			}
		}
	}
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := markdownTableJoined(rows)
	if !markdownTableHasBox(rows) {
		t.Fatalf("escaped-pipe table did not render as a box:\n%s", plain)
	}
	for _, want := range []string{"a | b", "pipe | inside", "x | y", "code pipe", "bold | text", "link (https://e.test)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("rendered escaped-pipe table missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "\\|") {
		t.Errorf("escaped pipe backslash leaked into the table:\n%s", plain)
	}
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	for _, want := range []string{"\x1b[1mbold | text", "\x1b[36mx | y", "\x1b[4;36mlink"} {
		if !strings.Contains(styled, want) {
			t.Errorf("inline styles missing %q in \n%q", want, styled)
		}
	}
}

func TestMarkdownTableMissingExtraAndEmptyCells(t *testing.T) {
	src := strings.Join([]string{
		"| A | B | C |",
		"| --- | --- | --- |",
		"| 1 |",
		"| 1 | 2 | 3 | 4 |",
		"|  |  |  |",
	}, "\n")
	table, _, ok := parseMarkdownTable(strings.Split(src, "\n"), 0)
	if !ok {
		t.Fatal("table with ragged rows was not recognised")
	}
	if len(table.rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(table.rows))
	}
	if got := markdownTableCellTexts(table.rows[0]); strings.Join(got, "|") != "1||" {
		t.Errorf("missing cells were not padded: %q", got)
	}
	if got := markdownTableCellTexts(table.rows[1]); strings.Join(got, "|") != "1|2|3" {
		t.Errorf("extra cells were not ignored: %q", got)
	}
	if got := markdownTableCellTexts(table.rows[2]); strings.Join(got, "|") != "||" {
		t.Errorf("empty cells = %q, want three empty cells", got)
	}
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := markdownTableJoined(rows)
	if !markdownTableHasBox(rows) {
		t.Fatalf("ragged table did not render as a box:\n%s", plain)
	}
	if strings.Contains(plain, "4") {
		t.Errorf("extra cell content leaked into the rendered table:\n%s", plain)
	}
	wantWidth := displayWidth(markdownRowsText(rows)[0])
	for i, r := range rows {
		if w := displayWidth(r.text); w != wantWidth {
			t.Errorf("row %d width = %d, want %d: %q", i, w, wantWidth, r.text)
		}
	}
	// Header + three body rows: every content row must have all four borders.
	contentLines := 0
	for _, r := range rows {
		if strings.HasPrefix(r.text, "│") {
			contentLines++
			if strings.Count(r.text, "│") != 4 {
				t.Errorf("empty/missing cells broke the borders: %q", r.text)
			}
		}
	}
	if contentLines < 4 {
		t.Errorf("content lines = %d, want at least 4 (header + 3 rows):\n%s", contentLines, plain)
	}
}

func TestMarkdownTableCJKWidthsAndInlineStyles(t *testing.T) {
	src := strings.Join([]string{
		"| 项目 | 说明 | Link |",
		"| :--- | :---: | ---: |",
		"| 苹果 | **粗体**与*斜体* | [文档](https://e.test) |",
		"| 代码 | `x < y` | ~~旧~~ |",
	}, "\n")
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	texts := markdownRowsText(rows)
	plain := strings.Join(texts, "\n")
	if !strings.HasPrefix(texts[0], "┌──────┬") {
		t.Errorf("CJK column width not measured as two cells: %q", texts[0])
	}
	const wantWidth = 45
	for i, line := range texts {
		if w := displayWidth(line); w != wantWidth {
			t.Errorf("row %d displayWidth = %d, want %d: %q", i, w, wantWidth, line)
		}
	}
	for _, want := range []string{"苹果", "粗体与斜体", "文档 (https://e.test)", "x < y", "旧"} {
		if !strings.Contains(plain, want) {
			t.Errorf("CJK/inline table missing %q:\n%s", want, plain)
		}
	}
	if strings.Contains(plain, "**") || strings.Contains(plain, "~~") || strings.Contains(plain, "[") {
		t.Errorf("inline Markdown markup leaked into the table:\n%s", plain)
	}
	styled := strings.Join(markdownRowsStyled(rows), "\n")
	for _, want := range []string{
		"\x1b[1;36m项目",
		"\x1b[1m粗体",
		"\x1b[3m斜体",
		"\x1b[36mx < y",
		"\x1b[9m旧",
		"\x1b[4;36m文档",
	} {
		if !strings.Contains(styled, want) {
			t.Errorf("inline style %q missing from table:\n%q", want, styled)
		}
	}
	// ANSI SGR must not contribute to column widths: the styled strings are
	// much longer in bytes than their visible text.
	for i, r := range rows {
		if markdownSGRRE.ReplaceAllString(r.styled, "") != r.text {
			t.Errorf("row %d styled text differs from plain text", i)
		}
		if len(r.styled) <= len(r.text) {
			t.Errorf("row %d expected ANSI in styled output: %q", i, r.styled)
		}
	}
}

func TestRenderMarkdownCellAlignmentAndPadding(t *testing.T) {
	spans := func(s string) []mdSpan { return parseMarkdownInline(s, mdStyle{}, 0) }
	cases := []struct {
		name  string
		text  string
		width int
		align mdTableAlign
		want  string
	}{
		{"left", "x", 5, mdAlignLeft, "x    "},
		{"center", "x", 5, mdAlignCenter, "  x  "},
		{"right", "x", 5, mdAlignRight, "    x"},
		{"center cjk", "中", 5, mdAlignCenter, " 中  "},
		{"left cjk", "中", 5, mdAlignLeft, "中   "},
		{"right cjk", "中", 5, mdAlignRight, "   中"},
		{"empty", "", 3, mdAlignCenter, "   "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plain, styled := renderMarkdownCell(spans(tc.text), tc.width, tc.align, true)
			if plain != tc.want {
				t.Errorf("plain = %q, want %q", plain, tc.want)
			}
			if w := displayWidth(plain); w != tc.width {
				t.Errorf("displayWidth = %d, want %d", w, tc.width)
			}
			if stripANSI(styled) != plain {
				t.Errorf("styled visible = %q, want %q", stripANSI(styled), plain)
			}
		})
	}
	plain, styled := renderMarkdownCell(spans("**hi**"), 6, mdAlignCenter, true)
	if plain != "  hi  " {
		t.Errorf("bold center plain = %q, want %q", plain, "  hi  ")
	}
	if styled != "  \x1b[1mhi\x1b[0m  " {
		t.Errorf("bold center styled = %q", styled)
	}
	if stripANSI(styled) != plain {
		t.Errorf("bold center styled visible = %q", stripANSI(styled))
	}
}

func TestMarkdownTableCellWrapRowHeightAndContinuousBorders(t *testing.T) {
	src := strings.Join([]string{
		"| Key | Value |",
		"| --- | --- |",
		"| short | one two three four five six seven eight nine ten |",
		"| next | ok |",
	}, "\n")
	const width = 30
	rows := renderMarkdownWithColor(src, width, true)
	assertMarkdownRowInvariants(t, rows, width)
	texts := markdownRowsText(rows)
	// top + header + separator + 3 wrapped lines + one next row + bottom = 8.
	if len(texts) != 8 {
		t.Fatalf("rendered %d rows, want 8 (rowHeight of the tall row is 3):\n%s", len(texts), strings.Join(texts, "\n"))
	}
	for i, line := range texts {
		if w := displayWidth(line); w != width {
			t.Errorf("row %d width = %d, want %d: %q", i, w, width, line)
		}
		if !strings.HasPrefix(line, "│") && i != 0 && i != 2 && i != 7 {
			t.Errorf("content row %d does not start with a border: %q", i, line)
		}
	}
	for i := 1; i <= 6; i++ {
		if i == 2 {
			continue
		}
		if strings.Count(texts[i], "│") != 3 {
			t.Errorf("content physical line %d does not keep both column borders: %q", i, texts[i])
		}
	}
	if texts[3] != "│ short │ one two three four │" {
		t.Errorf("first header-row line = %q", texts[3])
	}
	if !strings.Contains(texts[4], "five six seven") || !strings.HasPrefix(texts[4], "│       │") {
		t.Errorf("continuation line 1 = %q", texts[4])
	}
	if !strings.Contains(texts[5], "eight nine ten") || !strings.HasSuffix(texts[5], " │") {
		t.Errorf("continuation line 2 = %q", texts[5])
	}
	if !strings.Contains(texts[6], "next") || !strings.Contains(texts[6], "ok") {
		t.Errorf("short row after a tall row = %q", texts[6])
	}
	compact := markdownTableCompact(rows)
	for _, want := range []string{"onetwothreefourfivesixseveneightnineten", "short", "next", "ok"} {
		if !strings.Contains(compact, want) {
			t.Errorf("wrapped table lost content %q: %q", want, compact)
		}
	}
}

func TestMarkdownTableWidthBounds24_40_60_80(t *testing.T) {
	src := strings.Join([]string{
		"| Name | Description | Notes |",
		"| --- | --- | --- |",
		"| alpha | A long description that definitely needs wrapping across several lines | 短文本 |",
		"| beta | supercalifragilisticexpialidocioussupercalifragilisticexpialidocious | 中文内容需要按宽度折行显示多行 |",
		"| gamma | **bold words** and `code words` inside a long sentence that wraps | x |",
	}, "\n")
	for _, width := range []int{24, 40, 60, 80} {
		t.Run(itoa(width), func(t *testing.T) {
			rows := renderMarkdownWithColor(src, width, true)
			if !markdownTableHasBox(rows) {
				t.Fatalf("width %d unexpectedly degraded:\n%s", width, markdownTableJoined(rows))
			}
			assertMarkdownRowInvariants(t, rows, width)
			maxW := markdownTableMaxWidth(rows)
			if maxW > width {
				t.Fatalf("max table width %d > %d", maxW, width)
			}
			firstW := displayWidth(markdownRowsText(rows)[0])
			for i, r := range rows {
				if w := displayWidth(r.text); w != firstW {
					t.Errorf("width %d row %d width = %d, want uniform %d: %q", width, i, w, firstW, r.text)
				}
			}
			if maxW != width {
				t.Errorf("shrunk table width = %d, want full available %d", maxW, width)
			}
			cols := markdownTableColumnText(rows)
			if len(cols) != 3 {
				t.Fatalf("width %d: extracted %d columns, want 3", width, len(cols))
			}
			for _, want := range []string{"Name", "alpha", "beta", "gamma"} {
				if !strings.Contains(cols[0], want) {
					t.Errorf("width %d column 1 lost %q", width, want)
				}
			}
			for _, want := range []string{"Description", "Alongdescriptionthatdefinitelyneedswrappingacrossseverallines", "supercalifragilisticexpialidocioussupercalifragilisticexpialidocious", "boldwordsandcodewordsinsidealongsentencethatwraps"} {
				if !strings.Contains(cols[1], want) {
					t.Errorf("width %d column 2 lost %q", width, want)
				}
			}
			for _, want := range []string{"Notes", "短文本", "中文内容需要按宽度折行显示多行", "x"} {
				if !strings.Contains(cols[2], want) {
					t.Errorf("width %d column 3 lost %q", width, want)
				}
			}
			plain := markdownTableJoined(rows)
			if strings.Contains(plain, "**") || strings.Contains(plain, "`") {
				t.Errorf("width %d leaked inline markup:\n%s", width, plain)
			}
		})
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestMarkdownTableDegradesWhenTooManyColumns(t *testing.T) {
	src := strings.Join([]string{
		"| Alpha | Beta | Gamma | Delta | Epsilon |",
		"| --- | --- | --- | --- | --- |",
		"| one one | two two | three three | four four | five five |",
		"| a | b | c | d | e |",
	}, "\n")
	mustContain := []string{
		"|Alpha|Beta|Gamma|Delta|Epsilon|",
		"|a|b|c|d|e|",
		"|oneone|twotwo|threethree|fourfour|fivefive|",
	}
	// Width 24: 5 columns need 5*(min 2) + 15 + 1 = 26 cells, so degrade.
	for _, width := range []int{24, 25} {
		rows := renderMarkdownWithColor(src, width, true)
		assertMarkdownRowInvariants(t, rows, width)
		plain := markdownTableJoined(rows)
		if markdownTableHasBox(rows) {
			t.Errorf("width %d should degrade but emitted a box table:\n%s", width, plain)
		}
		if strings.ContainsAny(plain, "┌┬┐├┼┤└┴┘│") {
			t.Errorf("width %d degraded output still has box runes:\n%s", width, plain)
		}
		if w := markdownTableMaxWidth(rows); w > width {
			t.Errorf("width %d degraded output exceeds width: max %d", width, w)
		}
		compact := markdownTableCompact(rows)
		for _, want := range mustContain {
			if !strings.Contains(compact, want) {
				t.Errorf("width %d degraded output lost %q", width, want)
			}
		}
	}
	// Width 26: exactly the minimum table width (26) fits again.
	rows := renderMarkdownWithColor(src, 26, true)
	assertMarkdownRowInvariants(t, rows, 26)
	if !markdownTableHasBox(rows) {
		t.Fatalf("width 26 should fit the minimum-width box table:\n%s", markdownTableJoined(rows))
	}
	if w := markdownTableMaxWidth(rows); w != 26 {
		t.Errorf("minimum-width table = %d cells, want 26", w)
	}
	for _, r := range rows {
		if w := displayWidth(r.text); w > 26 {
			t.Errorf("minimum-width row exceeds 26: %q", r.text)
		}
	}
	// A narrow table whose natural widths already fit must not degrade.
	narrow := "| A | B | C | D | E |\n| --- | --- | --- | --- | --- |\n| 1 | 2 | 3 | 4 | 5 |"
	narrowRows := renderMarkdownWithColor(narrow, 24, true)
	assertMarkdownRowInvariants(t, narrowRows, 24)
	if !markdownTableHasBox(narrowRows) {
		t.Errorf("naturally narrow 5-column table should fit in 24:\n%s", markdownTableJoined(narrowRows))
	}
	if w := markdownTableMaxWidth(narrowRows); w != 21 {
		t.Errorf("narrow 5-column table width = %d, want 21", w)
	}
}

func TestMarkdownTableNoRowEverExceedsWidth(t *testing.T) {
	src := strings.Join([]string{
		"| 名称 | Value | Notes |",
		"| --- | --- | --- |",
		"| 苹果 | some long value with spaces and supercalifragilisticexpialidocious | 短 |",
		"| 香蕉 | x | 中文备注比较长需要折行 |",
	}, "\n")
	sawBox, sawFallback := false, false
	for width := 2; width <= 100; width++ {
		rows := renderMarkdownWithColor(src, width, true)
		assertMarkdownRowInvariants(t, rows, width)
		if w := markdownTableMaxWidth(rows); w > width {
			t.Errorf("width %d: rendered row width %d exceeds width", width, w)
			continue
		}
		if markdownTableHasBox(rows) {
			sawBox = true
			cols := markdownTableColumnText(rows)
			if len(cols) == 3 {
				for _, want := range []string{"名称", "苹果", "香蕉"} {
					if !strings.Contains(cols[0], want) {
						t.Errorf("width %d column 1 lost %q", width, want)
					}
				}
				for _, want := range []string{"somelongvaluewithspacesandsupercalifragilisticexpialidocious"} {
					if !strings.Contains(cols[1], want) {
						t.Errorf("width %d column 2 lost %q", width, want)
					}
				}
				for _, want := range []string{"中文备注比较长需要折行"} {
					if !strings.Contains(cols[2], want) {
						t.Errorf("width %d column 3 lost %q", width, want)
					}
				}
			}
		} else {
			sawFallback = true
			compact := markdownTableCompact(rows)
			for _, want := range []string{"名称", "苹果", "香蕉", "supercalifragilisticexpialidocious", "中文备注比较长需要折行"} {
				if !strings.Contains(compact, want) {
					t.Errorf("width %d: content %q was lost", width, want)
				}
			}
		}
	}
	if !sawBox || !sawFallback {
		t.Errorf("width sweep did not cover both box and degrade layouts (box=%v fallback=%v)", sawBox, sawFallback)
	}
}

func TestMarkdownTableInsideFenceStaysCode(t *testing.T) {
	src := "```\n| a | b |\n| --- | --- |\n| 1 | 2 |\n```"
	rows := renderMarkdownWithColor(src, 80, true)
	assertMarkdownRowInvariants(t, rows, 80)
	plain := markdownTableJoined(rows)
	if markdownTableHasBox(rows) {
		t.Errorf("table inside a fenced code block was rendered as a box:\n%s", plain)
	}
	for _, want := range []string{"| a | b |", "| --- | --- |", "| 1 | 2 |"} {
		if !strings.Contains(plain, want) {
			t.Errorf("fenced table source missing %q:\n%s", want, plain)
		}
	}
}

func TestMarkdownTableLogViewResizeScrollAndStreaming(t *testing.T) {
	tableLines := []string{
		"| Name | Description |",
		"| --- | --- |",
	}
	for i := 0; i < 14; i++ {
		tableLines = append(tableLines, "| row"+itoa(i)+" | a fairly long description that should wrap at narrow widths inside the table |")
	}
	src := "Intro paragraph\n\n" + strings.Join(tableLines, "\n") + "\n\nOutro paragraph"
	log := &logView{}
	log.appendMarkdown(src)

	const narrowWidth, wideWidth = 24, 80
	narrow := log.renderLines(narrowWidth)
	wide := log.renderLines(wideWidth)
	for _, tc := range []struct {
		width int
		rows  []renderedLog
	}{{narrowWidth, narrow}, {wideWidth, wide}} {
		assertMarkdownRowInvariants(t, tc.rows, tc.width)
		if !markdownTableHasBox(tc.rows) {
			t.Errorf("logView width %d did not render table box", tc.width)
		}
		if w := markdownTableMaxWidth(tc.rows); w > tc.width {
			t.Errorf("logView width %d max row = %d", tc.width, w)
		}
	}
	if len(narrow) <= len(wide) {
		t.Errorf("narrow layout rows = %d, want more than wide rows = %d", len(narrow), len(wide))
	}
	if maxN, maxW := markdownTableMaxWidth(narrow), markdownTableMaxWidth(wide); maxN >= maxW {
		t.Errorf("table did not reflow on resize: narrow max %d, wide max %d", maxN, maxW)
	}
	// Re-rendering at a new width reflows the same stored Markdown source.
	if again := log.renderLines(wideWidth); len(again) != len(wide) {
		t.Errorf("reflow result changed between identical renders: %d vs %d", len(again), len(wide))
	}

	// Scrolling through the table with PageUp/PageDown and the scroll clamp.
	u := newVimUI(40, 12, log)
	u.setLanguage("en")
	if total := len(log.renderLines(innerWidth(40))); total <= u.layout().logRows {
		t.Fatalf("table transcript too short for scroll test: %d rows vs viewport %d", total, u.layout().logRows)
	}
	if u.scroll != 0 {
		t.Fatalf("initial scroll = %d, want 0", u.scroll)
	}
	u.handleKey(keyEvent{kind: keyPageUp})
	if u.scroll <= 0 {
		t.Fatal("PageUp did not scroll the transcript")
	}
	up := u.scroll
	u.handleKey(keyEvent{kind: keyPageDown})
	if u.scroll >= up {
		t.Errorf("PageDown did not scroll back: %d -> %d", up, u.scroll)
	}
	for i := 0; i < 200; i++ {
		u.handleKey(keyEvent{kind: keyPageUp})
	}
	if u.scroll != u.maxScroll() {
		t.Errorf("scroll = %d, want clamped maxScroll %d", u.scroll, u.maxScroll())
	}
	if frame := stripANSI(u.renderFrame()); !strings.Contains(frame, "┌") {
		t.Errorf("scrolled-up frame does not show the table top:\n%s", frame)
	}
	// Window resize: the same UI re-renders the table at the new terminal width.
	u.width, u.height = 80, 20
	wideRows := u.log.renderLines(innerWidth(80))
	if w := markdownTableMaxWidth(wideRows); w > innerWidth(80) {
		t.Errorf("resized table max width %d > inner %d", w, innerWidth(80))
	}
	if maxN, maxW := markdownTableMaxWidth(u.log.renderLines(innerWidth(40))), markdownTableMaxWidth(wideRows); maxN >= maxW {
		t.Errorf("resize did not widen the table: %d vs %d", maxN, maxW)
	}
	if frame := stripANSI(u.renderFrame()); !strings.Contains(frame, "┌") || !strings.Contains(frame, "row0") {
		t.Errorf("resized frame does not show the table:\n%s", frame)
	}

	// Streaming: the partial table is live-rendered through the same Markdown
	// pipeline (so the box appears as soon as the delimiter row is complete);
	// the finished turn renders the GFM table once in the committed transcript.
	su := newVimUI(40, 16, &logView{})
	su.setLanguage("en")
	su.busy = true
	su.activeSeq = 1
	su.nextSeq = 1
	partial := "| Name | Value |\n| --- | --- |\n| alpha | one two thr"
	if !su.applyStreamEvent(1, wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: partial}) {
		t.Fatal("streaming text delta was rejected for the active sequence")
	}
	liveRows := su.renderLiveLines(innerWidth(40))
	if len(liveRows) < 2 {
		t.Fatalf("live streaming block missing Markdown rows: %+v", liveRows)
	}
	liveText := strings.Join(markdownRowsText(liveRows), "\n")
	if !strings.ContainsAny(liveText, "┌┬┐├┼┤└┴┘│") {
		t.Errorf("live streaming block should render the in-flight GFM table, got:\n%s", liveText)
	}
	if got, want := liveRows[1:], renderMarkdown(partial, innerWidth(40)); !markdownRowsEqual(got, want) {
		t.Errorf("live table rows differ from one-shot Markdown:\ngot  %q\nwant %q", markdownRowsDump(got), markdownRowsDump(want))
	}
	for _, want := range []string{"Name", "Value", "alpha", "thr"} {
		if !strings.Contains(liveText, want) {
			t.Errorf("live streaming block lost in-flight table text %q:\n%s", want, liveText)
		}
	}
	full := strings.Join([]string{
		"| Name | Value |",
		"| --- | --- |",
		"| alpha | one two three four five six seven |",
		"| beta | ok |",
	}, "\n")
	if !su.finishChat(chatResult{seq: 1, turn: &wire.SendMessageResponse{Content: full}}) {
		t.Fatal("finishChat rejected the completed streamed turn")
	}
	if su.busy || su.live.active {
		t.Errorf("stream state not cleared: busy=%v live=%v", su.busy, su.live.active)
	}
	finalRows := su.log.renderLines(innerWidth(40))
	assertMarkdownRowInvariants(t, finalRows, innerWidth(40))
	finalText := markdownTableJoined(finalRows)
	if strings.Count(finalText, "┌") != 1 {
		t.Errorf("final streamed transcript has %d table tops, want 1:\n%s", strings.Count(finalText, "┌"), finalText)
	}
	for _, want := range []string{"│ alpha", "│ beta", "ok"} {
		if !strings.Contains(finalText, want) {
			t.Errorf("final streamed table missing %q:\n%s", want, finalText)
		}
	}
	finalCols := markdownTableColumnText(finalRows)
	if len(finalCols) != 2 || !strings.Contains(finalCols[1], "onetwothreefourfivesixseven") {
		t.Errorf("final streamed table lost wrapped cell content: %q", finalCols)
	}
	if frame := stripANSI(su.renderFrame()); !strings.Contains(frame, "┌") || !strings.Contains(frame, "beta") {
		t.Errorf("final streamed frame does not show the table:\n%s", frame)
	}
}

func TestMarkdownTableRawInANSILineMode(t *testing.T) {
	table := "| Name | Value |\n| --- | --- |\n| alpha | **bold** |\n"
	for _, mode := range []string{CLIModeANSI, ""} {
		name := mode
		if name == "" {
			name = "pipe"
		}
		t.Run(name, func(t *testing.T) {
			srv, st := newFakeHost(t)
			defer srv.Close()
			st.reply = func(id, text string) []llm.Message {
				return []llm.Message{{Role: llm.RoleAssistant, Content: "Intro\n\n" + table}}
			}
			var out, errOut bytes.Buffer
			in := "show table\n/quit\n"
			if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", Mode: mode, In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
				t.Fatal(err)
			}
			got := out.String() + errOut.String()
			if strings.ContainsRune(got, '\x1b') {
				t.Errorf("ANSI/pipe mode emitted ESC: %q", got)
			}
			for _, want := range []string{"| Name | Value |", "| --- | --- |", "| alpha | **bold** |"} {
				if !strings.Contains(got, want) {
					t.Errorf("raw Markdown line %q missing from non-TUI output:\n%s", want, got)
				}
			}
			if strings.ContainsAny(got, "┌┬┐├┼┤└┴┘│") {
				t.Errorf("non-TUI output must not contain box-drawing table art:\n%s", got)
			}
		})
	}
}
