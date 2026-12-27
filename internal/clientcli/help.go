package clientcli

import "strings"

type helpRowKind int

const (
	helpRowSection helpRowKind = iota
	helpRowItem
	helpRowNote
	helpRowRule
)

type helpEntry struct {
	kind  helpRowKind
	left  string
	right string
}

// helpCatalogKeys is the language-independent structure of the interactive
// "?" overlay: each left/right cell is a message key in the CLI catalogs.
// Keys on the left (Enter, Ctrl+J, ...) are mostly literal key names but may
// be localized ("arrow keys" and the section titles, for example).
var helpCatalogKeys = []struct {
	kind  helpRowKind
	left  string
	right string
}{
	{helpRowSection, "help.section.insert.left", "help.section.insert.desc"},
	{helpRowItem, "help.key.enter", "help.insert.enter.desc"},
	{helpRowItem, "help.key.newline", "help.insert.newline.desc"},
	{helpRowItem, "help.key.tab", "help.insert.tab.desc"},
	{helpRowItem, "help.key.history", "help.insert.move.desc"},
	{helpRowItem, "help.key.esc", "help.insert.esc.desc"},
	{helpRowItem, "help.key.ctrlC", "help.insert.ctrlC.desc"},
	{helpRowItem, "help.key.ctrlD", "help.insert.ctrlD.desc"},
	{helpRowItem, "help.key.ctrlAE", "help.insert.ctrlAE.desc"},
	{helpRowItem, "help.key.kill", "help.insert.kill.desc"},
	{helpRowItem, "help.key.yank", "help.insert.yank.desc"},
	{helpRowItem, "help.key.wordMove", "help.insert.wordMove.desc"},
	{helpRowItem, "help.key.scroll", "help.insert.scroll.desc"},
	{helpRowRule, "", ""},
	{helpRowSection, "help.section.normal.left", "help.section.normal.desc"},
	{helpRowItem, "help.key.normalInsert", "help.normal.insert.desc"},
	{helpRowItem, "help.key.normalMove", "help.normal.move.desc"},
	{helpRowItem, "help.key.normalLineWord", "help.normal.lineWord.desc"},
	{helpRowItem, "help.key.normalDelete", "help.normal.delete.desc"},
	{helpRowItem, "help.key.normalYank", "help.normal.yank.desc"},
	{helpRowItem, "help.key.normalChange", "help.normal.change.desc"},
	{helpRowItem, "help.key.normalSelect", "help.normal.select.desc"},
	{helpRowItem, "help.key.mouseSelect", "help.normal.mouseSelect.desc"},
	{helpRowItem, "help.key.openLink", "help.openLink.desc"},
	{helpRowNote, "help.note.quote", ""},
	{helpRowItem, "help.key.slash", "help.normal.slash.desc"},
	{helpRowItem, "help.key.colon", "help.normal.colon.desc"},
	{helpRowRule, "", ""},
	{helpRowSection, "help.section.commands.left", "help.section.commands.desc"},
	{helpRowNote, "help.note.commands1", ""},
	{helpRowNote, "help.note.commands2", ""},
	{helpRowNote, "help.note.config", ""},
	{helpRowNote, "help.note.commands3", ""},
	{helpRowNote, "help.note.paging", ""},
	{helpRowNote, "help.note.chos", ""},
	{helpRowNote, "help.note.openlink", ""},
	{helpRowNote, "help.note.toolExpand", ""},
	{helpRowRule, "", ""},
	{helpRowSection, "help.section.approval.left", "help.section.approval.desc"},
	{helpRowNote, "help.note.docs", ""},
}

// helpCatalogFor builds the localized help entries for lang. Unknown or empty
// languages fall back to English through translate/messageFor.
func helpCatalogFor(lang string) []helpEntry {
	out := make([]helpEntry, 0, len(helpCatalogKeys))
	for _, def := range helpCatalogKeys {
		e := helpEntry{kind: def.kind}
		if def.left != "" {
			e.left = translate(lang, def.left)
		}
		if def.right != "" {
			e.right = translate(lang, def.right)
		}
		out = append(out, e)
	}
	return out
}

// helpCatalog is the English catalog, kept for tests and default callers.
var helpCatalog = helpCatalogFor(DefaultLanguage)

type helpLine struct {
	plain  string
	styled string
}

// buildHelpLines lays the English catalog out for the current terminal width.
// Callers that know the selected language use buildHelpLinesLang.
func buildHelpLines(width int) []helpLine {
	return buildHelpLinesLang(DefaultLanguage, width)
}

// buildHelpLinesLang lays the localized catalog out for the current terminal
// width. Keys occupy a fixed left column (when there is room), descriptions
// wrap with a hanging indent, and section headers/rules separate the groups
// visually. All lengths are measured in terminal display cells, so wide CJK
// and combining marks stay within width for every locale.
func buildHelpLinesLang(lang string, width int) []helpLine {
	if width < 1 {
		width = 1
	}
	catalog := helpCatalogFor(lang)
	keyWidth := 0
	for _, e := range catalog {
		if e.kind == helpRowItem {
			if w := displayWidth(e.left); w > keyWidth {
				keyWidth = w
			}
		}
	}
	if keyWidth > 26 {
		keyWidth = 26
	}
	// On narrow terminals use one column instead of squeezing descriptions.
	if width < 58 || keyWidth == 0 {
		keyWidth = 0
	}

	var out []helpLine
	header := translate(lang, "help.header")
	if displayWidth(header) > width {
		header = truncateDisplay(header, width)
	}
	out = append(out, helpLine{plain: header, styled: ansi(ansiBold+ansiCyan, header)})
	out = append(out, helpLine{plain: strings.Repeat("─", width), styled: ansi(ansiDim, strings.Repeat("─", width))})

	for _, e := range catalog {
		switch e.kind {
		case helpRowSection:
			body := e.left
			if e.right != "" {
				body += "  ·  " + e.right
			}
			bodyWidth := width - 2
			if bodyWidth < 1 {
				bodyWidth = 1
			}
			for i, line := range wrapDisplay(body, bodyWidth) {
				if i == 0 {
					line = "▸ " + line
				} else {
					line = "  " + line
				}
				out = append(out, helpLine{plain: line, styled: ansi(ansiBold+ansiCyan, line)})
			}
		case helpRowRule:
			out = append(out, helpLine{plain: strings.Repeat("─", width), styled: ansi(ansiDim, strings.Repeat("─", width))})
		case helpRowNote:
			for _, line := range wrapDisplay("  "+e.left, width) {
				out = append(out, helpLine{plain: line, styled: ansi(ansiDim, line)})
			}
		case helpRowItem:
			if keyWidth == 0 {
				one := "  " + e.left + " — " + e.right
				for _, line := range wrapDisplay(one, width) {
					out = append(out, helpLine{plain: line, styled: line})
				}
				continue
			}
			descWidth := width - 2 - keyWidth - 2
			if descWidth < 12 {
				descWidth = 12
			}
			descLines := wrapDisplay(e.right, descWidth)
			key := padRightDisplay(e.left, keyWidth)
			for i, d := range descLines {
				if i == 0 {
					out = append(out, helpLine{
						plain:  "  " + key + "  " + d,
						styled: "  " + ansi(ansiBold+ansiYellow, key) + "  " + d,
					})
				} else {
					line := "  " + strings.Repeat(" ", keyWidth) + "  " + d
					out = append(out, helpLine{plain: line, styled: line})
				}
			}
		}
	}
	return out
}

func (u *vimUI) helpDisplayLines(width int) []string {
	lines := buildHelpLinesLang(u.lang, width)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, line.plain)
	}
	return out
}

// handleHelpKey implements scrolling in the open help panel. Scroll keys stay
// inside the panel; other keys close it (matching the "any key closes" habit).
func (u *vimUI) handleHelpKey(ev keyEvent) {
	rows := u.layout().logRows
	total := len(buildHelpLinesLang(u.lang, innerWidth(u.width)))
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	page := rows - 1
	if page < 1 {
		page = 1
	}
	scroll := u.helpScroll
	closePanel := false
	switch ev.kind {
	case keyPageDown:
		scroll += page
	case keyPageUp:
		scroll -= page
	case keyWheelDown:
		scroll += wheelScrollStep
	case keyWheelUp:
		scroll -= wheelScrollStep
	case keyDown:
		scroll++
	case keyUp:
		scroll--
	case keyHome:
		scroll = 0
	case keyEnd:
		scroll = maxScroll
	case keyRune:
		switch ev.r {
		case 'j':
			scroll++
		case 'k':
			scroll--
		case 'g':
			scroll = 0
		case 'G':
			scroll = maxScroll
		case ' ':
			scroll += page
		case 'q', '?', 'Q':
			closePanel = true
		default:
			closePanel = true
		}
	default:
		closePanel = true
	}
	if closePanel {
		u.showHelp = false
		u.helpScroll = 0
		return
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	u.helpScroll = scroll
}
