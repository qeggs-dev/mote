package clientcli

import (
	"context"
	"time"

	"github.com/qeggs-dev/mote/internal/store"
)

// chosPollInterval is how often the open /chos picker refreshes its session
// list from the Host (the initial list is fetched when the picker opens).
const chosPollInterval = time.Second

// chosPicker is the interactive /chos session chooser state. selected indexes
// sessions (the highlighted row); scroll is the first visible row. Neither the
// prompt buffer nor its mode is touched while the picker is open.
type chosPicker struct {
	sessions    []store.Session
	selected    int
	scroll      int
	currentID   string
	lastRefresh time.Time
}

// chosPollResult is one asynchronous session refresh for an open picker. The
// picker pointer guards against applying a stale reply after the picker was
// closed or reopened.
type chosPollResult struct {
	picker   *chosPicker
	sessions []store.Session
	err      error
}

func findSessionIndex(sessions []store.Session, id string) int {
	if id == "" {
		return -1
	}
	for i := range sessions {
		if sessions[i].ID == id {
			return i
		}
	}
	return -1
}

// newChosPicker starts with the current session selected; when it is not in the
// list (or there is no current session) the first/newest row is selected.
func newChosPicker(sessions []store.Session, currentID string) *chosPicker {
	p := &chosPicker{
		sessions:    append([]store.Session(nil), sessions...),
		currentID:   currentID,
		lastRefresh: time.Now(),
	}
	p.selected = findSessionIndex(p.sessions, currentID)
	if p.selected < 0 {
		p.selected = 0
	}
	return p
}

// openChos fetches sessions for the TUI /chos command. Failures and an empty
// list are reported in the transcript and leave the picker closed, so the user
// immediately gets their prompt back. It mirrors /sessions by using the same
// ListSessions source and ordering.
func (u *vimUI) openChos(r *repl) {
	sessions, err := r.api.ListSessions(r.ctx)
	if err != nil {
		u.log.append(u.t("error.prefix")+u.t("cmd.chos.error", err.Error()), logError)
		return
	}
	if len(sessions) == 0 {
		u.log.append(u.t("cmd.chos.empty"), logMeta)
		return
	}
	u.startChos(sessions, r.current)
}

// startChos opens the picker state for an already-fetched session list. It is
// separate from the Host fetch so the interaction is directly unit-testable.
func (u *vimUI) startChos(sessions []store.Session, currentID string) {
	u.sessionChooser = newChosPicker(sessions, currentID)
	u.scroll = 0
	u.flash = ""
	u.chosEnsureVisible()
}

// chosVisibleRows is the number of session rows in the picker window. With at
// least three transcript rows there is a title above and a range footer below;
// tiny terminals show rows only so the selected entry stays visible.
func chosVisibleRows(logRows int) int {
	if logRows <= 0 {
		return 1
	}
	if logRows <= 2 {
		return logRows
	}
	return logRows - 2
}

// clampChosWindow keeps the selected row inside the visible list window and
// clamps scroll after selection changes, list refreshes and terminal resizes.
func (u *vimUI) clampChosWindow(logRows int) {
	p := u.sessionChooser
	if p == nil {
		return
	}
	n := len(p.sessions)
	if n == 0 {
		p.selected = 0
		p.scroll = 0
		return
	}
	if p.selected < 0 {
		p.selected = 0
	}
	if p.selected >= n {
		p.selected = n - 1
	}
	visible := chosVisibleRows(logRows)
	if visible < 1 {
		visible = 1
	}
	if p.selected < p.scroll {
		p.scroll = p.selected
	}
	if p.selected >= p.scroll+visible {
		p.scroll = p.selected - visible + 1
	}
	maxScroll := n - visible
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

func (u *vimUI) chosEnsureVisible() {
	if u.sessionChooser == nil {
		return
	}
	u.clampChosWindow(u.layout().logRows)
}

// chosPageStep is one page of picker rows, matching the help panel's convention
// of leaving one overlapping row so context is not lost between pages.
func (u *vimUI) chosPageStep() int {
	n := chosVisibleRows(u.layout().logRows) - 1
	if n < 1 {
		n = 1
	}
	return n
}

func (u *vimUI) chosMove(delta int) {
	p := u.sessionChooser
	if p == nil || len(p.sessions) == 0 || delta == 0 {
		return
	}
	p.selected += delta
	if p.selected < 0 {
		p.selected = 0
	}
	if p.selected >= len(p.sessions) {
		p.selected = len(p.sessions) - 1
	}
	u.chosEnsureVisible()
}

// handleChosKey owns all keys while the picker is open; other keys are
// ignored so the preserved draft cannot be edited accidentally. Up/Down move
// one row; wheel and PgUp/PgDn move by several rows; Enter routes through the
// existing /use <full session id> command; Esc and Ctrl+C cancel without a
// switch.
func (u *vimUI) handleChosKey(ev keyEvent) cliEffect {
	p := u.sessionChooser
	if p == nil {
		return cliEffect{}
	}
	switch ev.kind {
	case keyEsc:
		u.sessionChooser = nil
	case keyCtrl:
		if ev.r == 'c' {
			u.sessionChooser = nil
		}
	case keyUp:
		u.chosMove(-1)
	case keyDown:
		u.chosMove(1)
	case keyPageUp:
		u.chosMove(-u.chosPageStep())
	case keyPageDown:
		u.chosMove(u.chosPageStep())
	case keyWheelUp:
		u.chosMove(-wheelScrollStep)
	case keyWheelDown:
		u.chosMove(wheelScrollStep)
	case keyEnter:
		if p.selected >= 0 && p.selected < len(p.sessions) {
			id := p.sessions[p.selected].ID
			u.sessionChooser = nil
			return cliEffect{kind: effectCommand, text: "/use " + id}
		}
	}
	return cliEffect{}
}

// applyChosSessions folds a refreshed list into the open picker while keeping
// the highlighted session stable by ID. If that row disappeared, the current
// session is preferred, then the first row. Returns whether the picker is
// still open and was updated.
func (u *vimUI) applyChosSessions(sessions []store.Session) bool {
	p := u.sessionChooser
	if p == nil || len(sessions) == 0 {
		return false
	}
	selectedID := ""
	if p.selected >= 0 && p.selected < len(p.sessions) {
		selectedID = p.sessions[p.selected].ID
	}
	p.sessions = append([]store.Session(nil), sessions...)
	idx := findSessionIndex(p.sessions, selectedID)
	if idx < 0 {
		idx = findSessionIndex(p.sessions, p.currentID)
	}
	if idx < 0 {
		idx = 0
	}
	p.selected = idx
	u.chosEnsureVisible()
	return true
}

// applyChosPollResult applies one asynchronous refresh result. Stale replies
// for a closed or replaced picker are ignored. Refresh failures and an empty
// list close the picker and leave a localized transcript message, mirroring
// the initial-open behavior.
func (u *vimUI) applyChosPollResult(res chosPollResult) bool {
	if u.sessionChooser == nil || u.sessionChooser != res.picker {
		return false
	}
	if res.err != nil {
		u.sessionChooser = nil
		u.log.append(u.t("error.prefix")+u.t("cmd.chos.error", res.err.Error()), logError)
		return true
	}
	if len(res.sessions) == 0 {
		u.sessionChooser = nil
		u.log.append(u.t("cmd.chos.empty"), logMeta)
		return true
	}
	return u.applyChosSessions(res.sessions)
}

// startChosPoll launches one bounded background refresh. The TUI loop guards
// it with an in-flight flag and the picker pointer identity.
func startChosPoll(ctx context.Context, r *repl, p *chosPicker, out chan<- chosPollResult) {
	go func() {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		sessions, err := r.api.ListSessions(pctx)
		out <- chosPollResult{picker: p, sessions: sessions, err: err}
	}()
}
