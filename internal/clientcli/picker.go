package clientcli

// pickerModel is the shared list state for interactive transcript pickers
// (/chos, /openlink, and any future picker). It owns selection, scrolling,
// page movement, click hit-testing and key decoding so pickers do not
// reimplement navigation or mouse behavior independently.
type pickerModel struct {
	count    int
	selected int
	scroll   int
}

func newPickerModel(count int) pickerModel {
	if count < 0 {
		count = 0
	}
	return pickerModel{count: count}
}

// pickerVisibleRows is the number of item rows a picker can show in logRows.
// With at least three transcript rows a title sits above the items and a range
// footer below; tiny terminals show items only so the selected row stays
// visible.
func pickerVisibleRows(logRows int) int {
	if logRows <= 0 {
		return 1
	}
	if logRows <= 2 {
		return logRows
	}
	return logRows - 2
}

// clamp keeps the selected item inside the list and the visible window around
// the selection after navigation, refreshes and terminal resizes.
func (p *pickerModel) clamp(logRows int) {
	if p.count <= 0 {
		p.selected = 0
		p.scroll = 0
		return
	}
	if p.selected < 0 {
		p.selected = 0
	}
	if p.selected >= p.count {
		p.selected = p.count - 1
	}
	visible := pickerVisibleRows(logRows)
	if visible < 1 {
		visible = 1
	}
	if p.selected < p.scroll {
		p.scroll = p.selected
	}
	if p.selected >= p.scroll+visible {
		p.scroll = p.selected - visible + 1
	}
	maxScroll := p.count - visible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if p.scroll > maxScroll {
		p.scroll = maxScroll
	}
	if p.scroll < 0 {
		p.scroll = 0
	}
}

// move shifts the selection by delta rows and keeps it visible. Movement
// clamps at both ends instead of wrapping.
func (p *pickerModel) move(delta, logRows int) {
	if p.count == 0 || delta == 0 {
		return
	}
	p.selected += delta
	if p.selected < 0 {
		p.selected = 0
	}
	if p.selected >= p.count {
		p.selected = p.count - 1
	}
	p.clamp(logRows)
}

// pageStep is one page of picker rows, leaving one overlapping row so context
// is not lost between pages.
func (p *pickerModel) pageStep(logRows int) int {
	n := pickerVisibleRows(logRows) - 1
	if n < 1 {
		n = 1
	}
	return n
}

// clickIndex maps a 0-based screen row inside the picker area to an item
// index. Header, footer and blank padding rows do not map to items.
func (p *pickerModel) clickIndex(row, logRows int) (int, bool) {
	if row < 0 || row >= logRows || p.count <= 0 {
		return 0, false
	}
	var itemRow int
	if logRows <= 2 {
		itemRow = row
	} else {
		if row == 0 || row == logRows-1 {
			return 0, false
		}
		itemRow = row - 1
		visible := pickerVisibleRows(logRows)
		if itemRow < 0 || itemRow >= visible {
			return 0, false
		}
	}
	idx := p.scroll + itemRow
	if idx < 0 || idx >= p.count {
		return 0, false
	}
	return idx, true
}

// pickerKeyResult tells the owning screen what one key event did. The owner
// decides what activation/cancel means for its domain.
type pickerKeyResult struct {
	handled  bool
	cancel   bool
	activate bool
}

// handleKey implements the shared picker controls: arrows and wheel move one
// row, PgUp/PgDn move by a page, Enter activates the selected row, Esc/Ctrl+C
// cancels, and a left-button click selects the clicked row and activates it.
// Drag/release and other keys are swallowed so they cannot leak into transcript
// selection or prompt editing while the picker is open.
func (p *pickerModel) handleKey(ev keyEvent, logRows int) pickerKeyResult {
	switch ev.kind {
	case keyEsc:
		return pickerKeyResult{handled: true, cancel: true}
	case keyCtrl:
		if ev.r == 'c' {
			return pickerKeyResult{handled: true, cancel: true}
		}
	case keyUp:
		p.move(-1, logRows)
		return pickerKeyResult{handled: true}
	case keyDown:
		p.move(1, logRows)
		return pickerKeyResult{handled: true}
	case keyPageUp:
		p.move(-p.pageStep(logRows), logRows)
		return pickerKeyResult{handled: true}
	case keyPageDown:
		p.move(p.pageStep(logRows), logRows)
		return pickerKeyResult{handled: true}
	case keyWheelUp:
		p.move(-wheelScrollStep, logRows)
		return pickerKeyResult{handled: true}
	case keyWheelDown:
		p.move(wheelScrollStep, logRows)
		return pickerKeyResult{handled: true}
	case keyEnter:
		if p.count > 0 {
			p.clamp(logRows)
			return pickerKeyResult{handled: true, activate: true}
		}
		return pickerKeyResult{handled: true}
	case keyMouseDown:
		if idx, ok := p.clickIndex(ev.row-1, logRows); ok {
			p.selected = idx
			p.clamp(logRows)
			return pickerKeyResult{handled: true, activate: true}
		}
		return pickerKeyResult{handled: true}
	case keyMouseDrag, keyMouseUp:
		return pickerKeyResult{handled: true}
	}
	return pickerKeyResult{}
}

// pickerView supplies the domain chrome and row formatting for a picker. The
// shared renderer handles the title/range/tiny-terminal layout so every picker
// looks and scrolls the same way.
type pickerView struct {
	header     func(total int) string
	hint       func() string
	rangeLabel func(start, end, total int) string
	row        func(index int, selected bool, width int) string
}

// render paints the picker inside the transcript area, always returning
// exactly logRows lines.
func (p *pickerModel) render(logRows, width int, view pickerView) []string {
	if logRows <= 0 {
		return nil
	}
	if width < 1 {
		width = 1
	}
	p.clamp(logRows)
	lines := make([]string, 0, logRows)
	visible := pickerVisibleRows(logRows)
	if logRows <= 2 {
		for i := p.scroll; i < p.count && len(lines) < logRows; i++ {
			lines = append(lines, view.row(i, i == p.selected, width))
		}
	} else {
		header := truncateDisplay(view.header(p.count), width)
		lines = append(lines, ansi(ansiBold+ansiCyan, header))
		end := p.scroll + visible
		if end > p.count {
			end = p.count
		}
		for i := p.scroll; i < end; i++ {
			lines = append(lines, view.row(i, i == p.selected, width))
		}
		footer := truncateDisplay(view.rangeLabel(p.scroll+1, end, p.count), width)
		lines = append(lines, ansi(ansiDim, footer))
	}
	for len(lines) < logRows {
		lines = append(lines, "")
	}
	if len(lines) > logRows {
		lines = lines[:logRows]
	}
	return lines
}

// pickerStatusLine renders the localized key hint shown in the status row
// while a picker is open.
func pickerStatusLine(hint string, width int) string {
	if width < 1 {
		return ""
	}
	return ansi(ansiBold+ansiYellow, truncateDisplay(hint, width))
}
