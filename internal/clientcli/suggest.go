package clientcli

// suggestionMatches returns the live slash-command matches for the current
// input. The wheel offset resets whenever the input text (and therefore the
// candidate set) changes, so scrolling one query never leaks into another.
func (u *vimUI) suggestionMatches() []slashCommand {
	text := u.buf.String()
	if u.sugQuery != text {
		u.sugQuery = text
		u.sugScroll = 0
	}
	return slashMatchesFor(u.lang, text)
}

// suggestionOffset clamps the wheel offset for a window of capacity rows.
// Scrolling stops once the last candidate sits at the bottom of the menu. It
// mutates sugScroll so callers (layout/render/key handling) stay consistent.
func (u *vimUI) suggestionOffset(total, capacity int) int {
	if capacity < 1 {
		capacity = 1
	}
	maxOffset := total - capacity
	if maxOffset < 0 {
		maxOffset = 0
	}
	if u.sugScroll < 0 {
		u.sugScroll = 0
	}
	if u.sugScroll > maxOffset {
		u.sugScroll = maxOffset
	}
	return u.sugScroll
}

// scrollSuggestionMenu consumes a wheel notch while the slash-command menu is
// visible and has more candidates than rows. Up moves toward the first
// candidate and down toward the last; at an edge the wheel is still consumed
// so the transcript underneath does not move unexpectedly. When every
// candidate already fits it returns false and the wheel scrolls the
// transcript as usual. Keyboard Tab completion is untouched.
func (u *vimUI) scrollSuggestionMenu(direction int) bool {
	if direction == 0 {
		return false
	}
	matches := u.suggestionMatches()
	lay := u.layout()
	if lay.sugVisible <= 0 || len(matches) <= lay.sugVisible {
		return false
	}
	maxOffset := len(matches) - lay.sugVisible
	next := u.sugScroll + direction*wheelScrollStep
	if next < 0 {
		next = 0
	} else if next > maxOffset {
		next = maxOffset
	}
	u.sugScroll = next
	return true
}
