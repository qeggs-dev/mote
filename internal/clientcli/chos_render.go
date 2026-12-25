package clientcli

// renderChosLines paints the /chos session picker inside the transcript area.
// Row 0 is a localized title, the middle shows a window of sessions with a
// highlighted cursor and a * current-session mark, and the last row reports
// the visible range. It always returns exactly logRows lines so the frame
// layout stays stable and the prompt below it can keep showing the draft.
func (u *vimUI) renderChosLines(lay frameLayout, inner int) []string {
	p := u.sessionChooser
	if p == nil || lay.logRows <= 0 {
		return nil
	}
	u.clampChosWindow(lay.logRows)
	lines := make([]string, 0, lay.logRows)
	if lay.logRows <= 2 {
		for i := p.scroll; i < len(p.sessions) && len(lines) < lay.logRows; i++ {
			lines = append(lines, u.chosRowStyled(i, inner))
		}
	} else {
		header := truncateDisplay(u.t("picker.header", len(p.sessions)), inner)
		lines = append(lines, ansi(ansiBold+ansiCyan, header))
		visible := chosVisibleRows(lay.logRows)
		end := p.scroll + visible
		if end > len(p.sessions) {
			end = len(p.sessions)
		}
		for i := p.scroll; i < end; i++ {
			lines = append(lines, u.chosRowStyled(i, inner))
		}
		footer := truncateDisplay(u.t("picker.range", p.scroll+1, end, len(p.sessions)), inner)
		lines = append(lines, ansi(ansiDim, footer))
	}
	for len(lines) < lay.logRows {
		lines = append(lines, "")
	}
	if len(lines) > lay.logRows {
		lines = lines[:lay.logRows]
	}
	return lines
}

// chosRowStyled formats one session row with the standard /sessions item
// format (current mark, ID, 1-based global index, title, updated time). The
// highlighted row gets a cursor glyph plus bold cyan styling; the current
// session always carries * even when it is not highlighted.
func (u *vimUI) chosRowStyled(i, width int) string {
	p := u.sessionChooser
	s := p.sessions[i]
	mark := " "
	if s.ID == p.currentID {
		mark = "*"
	}
	cursor := "  "
	if i == p.selected {
		cursor = "❯ "
	}
	row := cursor + u.t("cmd.sessions.item", mark, oneLine(s.ID), i+1, oneLine(s.Title), oneLine(s.UpdatedAt))
	row = truncateDisplay(row, width)
	if i == p.selected {
		return ansi(ansiBold+ansiCyan, row)
	}
	return row
}

// chosStatusLine replaces the normal prompt status while the picker is open.
// It shows the localized key hint; extra width is erased by the frame writer.
func (u *vimUI) chosStatusLine(width int) string {
	if width < 1 {
		return ""
	}
	return ansi(ansiBold+ansiYellow, truncateDisplay(u.t("picker.hint"), width))
}
