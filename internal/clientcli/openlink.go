package clientcli

// linkChooser is the multi-link picker opened by /openlink. Navigation,
// scrolling and mouse click handling come from the shared pickerModel.
type linkChooser struct {
	pickerModel
	links []string
}

// renderedLinkAt returns the URL whose clickable region contains the 0-based
// display cell col. It is metadata-driven, so labels that do not show the URL
// remain clickable.
func renderedLinkAt(row renderedLog, col int) (string, bool) {
	if col < 0 {
		return "", false
	}
	for _, l := range row.links {
		if l.url == "" || l.width <= 0 {
			continue
		}
		if col >= l.col && col < l.col+l.width {
			return l.url, true
		}
	}
	return "", false
}

// selectionLinks collects the distinct link targets touched by the inclusive
// transcript selection, in reading order. A link counts when any of its cells
// overlap the selected range, so selecting part of a link label is enough.
func selectionLinks(lines []renderedLog, s transcriptSelection) []string {
	a, b := selectionEndpoints(s)
	if a.line < 0 || b.line >= len(lines) {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for i := a.line; i <= b.line; i++ {
		text := lines[i].text
		width := displayWidth(text)
		startCell := 0
		endCell := width
		if i == a.line {
			startCell = a.col
		}
		if i == b.line {
			endCell = b.col + 1
		}
		if startCell < 0 {
			startCell = 0
		}
		if endCell > width {
			endCell = width
		}
		for _, l := range lines[i].links {
			if l.url == "" || l.width <= 0 || seen[l.url] {
				continue
			}
			if l.col < endCell && l.col+l.width > startCell {
				seen[l.url] = true
				out = append(out, l.url)
			}
		}
	}
	return out
}

// openLinkURL hands one validated link to the injected OS opener. Tests swap
// u.openURL so they can assert calls without launching a browser.
func (u *vimUI) openLinkURL(url string) {
	opener := u.openURL
	if opener == nil {
		opener = openExternalURL
	}
	if err := opener(url); err != nil {
		msg := u.t("cmd.openlink.failed", err.Error())
		u.log.append(u.t("error.prefix")+msg, logError)
		u.flash = msg
		return
	}
	u.flash = u.t("cmd.openlink.opened", url)
}

// runOpenLink implements the TUI /openlink command: resolve the active
// transcript selection, open its only link immediately, or open the shared
// picker when several distinct links are selected.
func (u *vimUI) runOpenLink() {
	lines := u.transcriptLines()
	if !u.hasSel || !u.selectionMatches(lines) {
		u.log.append(u.t("cmd.openlink.noSelection"), logMeta)
		return
	}
	links := selectionLinks(lines, u.sel)
	switch len(links) {
	case 0:
		u.log.append(u.t("cmd.openlink.noLinks"), logMeta)
	case 1:
		u.openLinkURL(links[0])
	default:
		u.startLinkChooser(links)
	}
}

func (u *vimUI) startLinkChooser(links []string) {
	u.linkChooser = &linkChooser{
		pickerModel: newPickerModel(len(links)),
		links:       append([]string(nil), links...),
	}
	u.linkChooser.clamp(u.layout().logRows)
	u.flash = ""
}

// handleLinkChooserKey owns all keys while the link picker is open. Enter or a
// mouse click opens the highlighted/clicked target; Esc or Ctrl+C closes the
// picker without opening anything.
func (u *vimUI) handleLinkChooserKey(ev keyEvent) cliEffect {
	p := u.linkChooser
	if p == nil {
		return cliEffect{}
	}
	res := p.handleKey(ev, u.layout().logRows)
	if res.cancel {
		u.linkChooser = nil
		return cliEffect{}
	}
	if res.activate && p.selected >= 0 && p.selected < len(p.links) {
		url := p.links[p.selected]
		u.linkChooser = nil
		u.openLinkURL(url)
	}
	return cliEffect{}
}

// linkRowStyled formats one candidate URL row using the shared picker cursor
// convention (selected rows get a pointer glyph and bold cyan).
func (u *vimUI) linkRowStyled(i int, selected bool, width int) string {
	p := u.linkChooser
	if p == nil || i < 0 || i >= len(p.links) || width < 1 {
		return ""
	}
	cursor := "  "
	if selected {
		cursor = "❯ "
	}
	row := truncateDisplay(cursor+p.links[i], width)
	if selected {
		return ansi(ansiBold+ansiCyan, row)
	}
	return row
}

func (u *vimUI) renderLinkChooserLines(lay frameLayout, inner int) []string {
	p := u.linkChooser
	if p == nil || lay.logRows <= 0 {
		return nil
	}
	return p.render(lay.logRows, inner, pickerView{
		header:     func(total int) string { return u.t("picker.linkHeader", total) },
		hint:       func() string { return u.t("picker.linkHint") },
		rangeLabel: func(start, end, total int) string { return u.t("picker.range", start, end, total) },
		row:        func(i int, selected bool, width int) string { return u.linkRowStyled(i, selected, width) },
	})
}

func (u *vimUI) linkStatusLine(width int) string {
	return pickerStatusLine(u.t("picker.linkHint"), width)
}
