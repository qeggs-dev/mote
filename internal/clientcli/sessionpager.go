package clientcli

import (
	"bytes"
	"strconv"
)

// sessionPager remembers a /sessions listing at the tail of the TUI transcript.
// A mouse wheel at its edge replaces that block range with the adjacent page
// and updates repl.sessionPage, so /use <index> keeps referring to the page
// currently on screen. The state is dropped as soon as anything else appends
// to the transcript or another command runs.
type sessionPager struct {
	page, pageCount, total int
	blockStart, blockEnd   int
}

// wheelSessionsPage decides whether a wheel notch should turn the session
// listing instead of scrolling the transcript. Wheel down turns to the next
// page only at the tail (scroll == 0). Wheel up turns back only when the list
// is at the bottom too or already scrolled to the very top. Other directions
// return false so the caller performs the normal transcript scroll.
func (u *vimUI) wheelSessionsPage(direction int) (cliEffect, bool) {
	p := u.sessionPager
	if p == nil {
		return cliEffect{}, false
	}
	if len(u.log.blocks) != p.blockEnd {
		u.sessionPager = nil
		return cliEffect{}, false
	}
	switch {
	case direction > 0:
		if u.scroll == 0 && p.page < p.pageCount {
			return cliEffect{kind: effectSessionsPage, step: 1}, true
		}
	case direction < 0:
		if p.page > 1 && (u.scroll == 0 || u.scroll >= u.maxScroll()) {
			return cliEffect{kind: effectSessionsPage, step: -1}, true
		}
	}
	return cliEffect{}, false
}

// runSessionsPage performs the page turn selected by wheelSessionsPage. It is
// called by the TUI event loop because it performs a Host request. The old
// listing's log blocks are replaced in place; unrelated transcript history is
// preserved, the view returns to the tail, and repl.sessionPage follows the
// page now shown. On a failed fetch the pager is dropped and the error is
// appended to the transcript instead of leaving stale pages active.
func (u *vimUI) runSessionsPage(r *repl, direction int) bool {
	p := u.sessionPager
	if p == nil || direction == 0 || len(u.log.blocks) != p.blockEnd {
		u.sessionPager = nil
		return false
	}
	target := p.page + direction
	if target < 1 || target > p.pageCount {
		return false
	}
	oldOut, oldErr := r.out, r.errOut
	var buf bytes.Buffer
	r.out, r.errOut = &buf, &buf
	info, err := r.sessionsPage(strconv.Itoa(target))
	r.out, r.errOut = oldOut, oldErr
	if err != nil {
		u.sessionPager = nil
		u.log.append(u.t("error.prefix")+err.Error(), logError)
		return true
	}
	u.log.blocks = u.log.blocks[:p.blockStart]
	u.log.rev++
	u.log.appendOutput(buf.String())
	u.sessionPager = nil
	if info.total > 0 && info.pageCount > 1 {
		u.sessionPager = &sessionPager{
			page: info.page, pageCount: info.pageCount, total: info.total,
			blockStart: p.blockStart, blockEnd: len(u.log.blocks),
		}
	}
	u.scroll = 0
	return true
}
