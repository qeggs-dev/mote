package clientcli

import (
	"context"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/wire"
)

// editMode is the prompt editing mode. INSERT is the default conversational
// "just type" state; NORMAL adds modal motions on the same text.
type editMode int

const (
	modeInsert editMode = iota
	modeNormal
)

// badge returns the mode label shown at the left of the status line. The
// INSERT / NORMAL token stays stable in every language (it is the mode name);
// the trailing descriptor is localized. An empty lang falls back to English.
func (m editMode) badge(lang string) string {
	if m == modeNormal {
		return translate(lang, "badge.normal")
	}
	return translate(lang, "badge.insert")
}

type cliEffectKind int

const (
	effectNone cliEffectKind = iota
	effectCommand
	effectChat
	effectExit
	effectHistory
	effectApproval
	effectSessionsPage
)

type cliEffect struct {
	kind    cliEffectKind
	text    string
	approve bool
	step    int // signed page direction for effectSessionsPage
}

const (
	ctrlCExitWindow   = 2 * time.Second
	ctrlDExitWindow   = 800 * time.Millisecond
	maxHistory        = 500
	maxUndo           = 200
	spinnerInterval   = 120 * time.Millisecond
	scrollOnNewOutput = 0
	wheelScrollStep   = 3
)

// vimUI is the pure-ish interactive prompt state machine. It never touches the
// network or a terminal directly: handleKey returns small effects that the
// event loop executes, and renderFrame turns the state into an ANSI frame.
type vimUI struct {
	width, height int
	lang          string
	mode          editMode
	buf           editBuffer
	goalX         int // desired column for repeated Up/Down, -1 = derive

	log    *logView
	scroll int

	// sugScroll is the first visible slash-command suggestion. sugQuery is the
	// input text it was scrolled for; a changed query resets the offset.
	sugScroll int
	sugQuery  string

	// sessionChooser is the interactive /chos picker; sessionPager tracks a
	// /sessions listing at the tail of the transcript so the wheel can turn its
	// pages in place.
	sessionChooser *chosPicker
	sessionPager   *sessionPager
	// linkChooser is the /openlink multi-link picker, sharing pickerModel with
	// the session chooser.
	linkChooser *linkChooser
	// openURL launches a link with the OS default handler. Tests replace it
	// to observe calls without spawning a real browser.
	openURL func(string) error

	hist         []string
	histIdx      int // -1 while editing the live draft
	histDraft    string
	clearedDraft string

	killRing string
	yankLine string
	hasYank  bool
	pending  string
	undo     []editBuffer

	completeCycle []slashCommand
	completeIdx   int
	hasComplete   bool

	stash     editBuffer
	hasStash  bool
	stashMode editMode

	colon          bool
	cmd            editBuffer
	colonHist      []string
	colonHistIdx   int
	colonHistDraft string

	tools      []*toolEntry
	nextToolID int

	busy         bool
	activeSeq    int
	nextSeq      int
	cancelActive context.CancelFunc
	spin         int
	started      time.Time
	pendingText  string

	flash      string
	showHelp   bool
	helpScroll int
	helpHint   string
	lastCtrlC  time.Time
	lastCtrlD  time.Time
	now        func() time.Time

	// approval replaces the normal prompt while the active turn waits for a
	// y/yes/n/no decision. approvalBuf holds that decision input.
	approval         *wire.ApprovalRequest
	approvalBuf      editBuffer
	approvalNote     string
	approvalBusy     bool
	approvalResolved map[string]bool

	// live is the transient streaming block rendered after the committed
	// transcript while a turn is running. It is cleared on finish/interrupt so
	// the final markdown/tool rendering is never duplicated.
	live liveState

	// Transcript selection and pending quote (see selection.go). sel is the
	// visible inclusive cell range; visual is NORMAL's keyboard selection
	// mode; mouseDown marks an in-progress left-button drag; pendingQuote is
	// the confirmed Markdown blockquote sent before the next normal message.
	sel          transcriptSelection
	hasSel       bool
	visual       bool
	mouseDown    bool
	selGoalX     int
	pendingQuote string
}

func newVimUI(width, height int, log *logView) *vimUI {
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	if log == nil {
		log = &logView{}
	}
	return &vimUI{
		width:            width,
		height:           height,
		lang:             DefaultLanguage,
		mode:             modeInsert,
		goalX:            -1,
		log:              log,
		histIdx:          -1,
		colonHistIdx:     -1,
		nextToolID:       1,
		now:              time.Now,
		approvalResolved: map[string]bool{},
		selGoalX:         -1,
		openURL:          openExternalURL,
	}
}

// setLanguage switches the UI language and its transcript's localized tool
// labels. Tests use it to pin the legacy Chinese expectations; production
// creates the UI with the language resolved from flag/env/Host settings.
func (u *vimUI) setLanguage(lang string) {
	u.lang = lang
	if u.log != nil {
		u.log.lang = lang
		u.log.rev++ // tool-row chrome is localized and must re-render
	}
}

// t translates one CLI message key in the UI's selected language.
func (u *vimUI) t(key string, args ...any) string {
	return translate(u.lang, key, args...)
}

func (u *vimUI) contentWidth() int {
	w := u.width - 2
	if w < 1 {
		w = 1
	}
	return w
}

// handleKey is the single entry point for decoded key events.
func (u *vimUI) handleKey(ev keyEvent) cliEffect {
	if u.sessionChooser != nil {
		return u.handleChosKey(ev)
	}
	if u.linkChooser != nil {
		return u.handleLinkChooserKey(ev)
	}
	if u.showHelp {
		u.handleHelpKey(ev)
		return cliEffect{}
	}
	if u.busy && u.approval != nil {
		return u.handleApprovalKey(ev)
	}
	if isSelectionMouse(ev) {
		u.handleMouseKey(ev)
		return cliEffect{}
	}
	if u.visual {
		return u.handleVisualKey(ev)
	}
	if u.busy {
		u.handleBusyKey(ev)
		return cliEffect{}
	}
	if u.colon {
		return u.handleColonKey(ev)
	}

	isCtrl := ev.kind == keyCtrl
	if !(isCtrl && ev.r == 'c') {
		u.lastCtrlC = time.Time{}
	}
	if !(isCtrl && ev.r == 'd') {
		u.lastCtrlD = time.Time{}
	}
	if isCtrl && ev.r == 'c' {
		return u.pressCtrlC()
	}
	if isCtrl && ev.r == 'd' {
		return u.pressCtrlD()
	}
	if ev.kind != keyTab {
		u.resetCompletion()
	}
	u.flash = ""

	switch {
	case ev.kind == keyPageUp:
		u.scrollBy(u.pageStep())
		return cliEffect{}
	case ev.kind == keyPageDown:
		u.scrollBy(-u.pageStep())
		return cliEffect{}
	case ev.kind == keyWheelUp:
		if u.scrollSuggestionMenu(-1) {
			return cliEffect{}
		}
		if eff, ok := u.wheelSessionsPage(-1); ok {
			return eff
		}
		u.scrollBy(wheelScrollStep)
		return cliEffect{}
	case ev.kind == keyWheelDown:
		if u.scrollSuggestionMenu(1) {
			return cliEffect{}
		}
		if eff, ok := u.wheelSessionsPage(1); ok {
			return eff
		}
		u.scrollBy(-wheelScrollStep)
		return cliEffect{}
	case ev.kind == keyCtrl && ev.r == 'l':
		return cliEffect{}
	case ev.kind == keyRune && ev.r == '?' && len(u.buf.text) == 0:
		u.showHelp = true
		u.helpScroll = 0
		return cliEffect{}
	}
	if ev.kind == keyPaste {
		u.insertPaste(ev.text)
		return cliEffect{}
	}
	if u.mode == modeNormal {
		return u.handleNormalKey(ev)
	}
	return u.handleInsertKey(ev)
}

func (u *vimUI) handleBusyKey(ev keyEvent) {
	switch {
	case ev.kind == keyEsc:
		u.interrupt()
	case ev.kind == keyCtrl && ev.r == 'c':
		u.interrupt()
	case ev.kind == keyCtrl && ev.r == 'l':
		// The loop redraws every frame anyway.
	case ev.kind == keyPageUp:
		u.scrollBy(u.pageStep())
	case ev.kind == keyPageDown:
		u.scrollBy(-u.pageStep())
	case ev.kind == keyWheelUp:
		u.scrollBy(wheelScrollStep)
	case ev.kind == keyWheelDown:
		u.scrollBy(-wheelScrollStep)
	}
}

// interrupt cancels the in-flight chat request. The stale result is ignored
// once activeSeq is cleared.
func (u *vimUI) interrupt() {
	if u.cancelActive != nil {
		u.cancelActive()
	}
	u.live = liveState{}
	u.busy = false
	u.cancelActive = nil
	u.activeSeq = 0
	u.spin = 0
	u.pendingText = ""
	u.clearApprovalState()
	u.log.append(u.t("log.interrupted"), logMeta)
	u.scroll = 0
	u.flash = u.t("flash.interrupted")
}

func (u *vimUI) pressCtrlC() cliEffect {
	now := u.now()
	if !u.lastCtrlC.IsZero() && now.Sub(u.lastCtrlC) <= ctrlCExitWindow {
		return cliEffect{kind: effectExit}
	}
	u.lastCtrlC = now
	u.resetCompletion()
	u.pending = ""
	u.goalX = -1
	if u.buf.String() != "" {
		u.clearedDraft = u.buf.String()
		u.buf = editBuffer{}
		u.histIdx = -1
		u.histDraft = ""
		u.flash = u.t("flash.cleared")
		return cliEffect{}
	}
	u.flash = u.t("flash.ctrlCExit")
	return cliEffect{}
}

func (u *vimUI) pressCtrlD() cliEffect {
	if len(u.buf.text) > 0 {
		u.lastCtrlD = time.Time{}
		if u.buf.deleteForward() {
			u.goalX = -1
		}
		return cliEffect{}
	}
	now := u.now()
	if !u.lastCtrlD.IsZero() && now.Sub(u.lastCtrlD) <= ctrlDExitWindow {
		return cliEffect{kind: effectExit}
	}
	u.lastCtrlD = now
	u.flash = u.t("flash.ctrlDExit")
	return cliEffect{}
}

func (u *vimUI) handleInsertKey(ev keyEvent) cliEffect {
	switch ev.kind {
	case keyRune:
		u.buf.insertRune(ev.r)
		u.goalX = -1
	case keyEnter:
		if u.backslashNewline() {
			return cliEffect{}
		}
		return u.submit()
	case keyNewline:
		u.buf.insertRune('\n')
		u.goalX = -1
	case keyBackspace:
		if len(u.buf.text) == 0 && u.pendingQuote != "" {
			u.clearPendingQuote()
			u.flash = u.t("flash.quoteCleared")
			return cliEffect{}
		}
		u.buf.backspace()
		u.goalX = -1
	case keyDelete:
		u.buf.deleteForward()
		u.goalX = -1
	case keyTab:
		u.completeSlash()
	case keyLeft:
		u.buf.moveLeft()
		u.goalX = -1
	case keyRight:
		u.buf.moveRight()
		u.goalX = -1
	case keyUp:
		u.moveVertical(-1)
	case keyDown:
		u.moveVertical(1)
	case keyHome:
		u.buf.home()
		u.goalX = -1
	case keyEnd:
		u.buf.end()
		u.goalX = -1
	case keyCtrlLeft:
		u.buf.pos = prevWord(u.buf.text, u.buf.pos)
		u.goalX = -1
	case keyCtrlRight:
		u.buf.pos = nextWord(u.buf.text, u.buf.pos)
		u.goalX = -1
	case keyCtrlBackspace:
		u.killWordBack()
	case keyAlt:
		switch ev.r {
		case 'b':
			u.buf.pos = prevWord(u.buf.text, u.buf.pos)
			u.goalX = -1
		case 'f':
			u.buf.pos = nextWord(u.buf.text, u.buf.pos)
			u.goalX = -1
		case 'd':
			u.killWordForward()
		}
	case keyEsc:
		if u.pendingQuote != "" || u.hasSel {
			u.clearPendingQuote()
			u.flash = u.t("flash.quoteCleared")
			return cliEffect{}
		}
		u.leaveInsertForNormal()
	case keyCtrl:
		switch ev.r {
		case 'a':
			u.buf.home()
			u.goalX = -1
		case 'e':
			u.buf.end()
			u.goalX = -1
		case 'k':
			u.killToLineEnd()
		case 'u':
			u.killToLineStart()
		case 'w':
			u.killWordBack()
		case 'y':
			u.yankKill()
		case 'p':
			u.historyPrev()
		case 'n':
			u.historyNext()
		case 's':
			u.stashOrRestore()
		}
	}
	return cliEffect{}
}

// backslashNewline implements the common "\ then Enter" newline. The
// backslash immediately before the cursor is replaced by a line break.
func (u *vimUI) backslashNewline() bool {
	if u.buf.pos == 0 || u.buf.text[u.buf.pos-1] != '\\' {
		return false
	}
	u.buf.pos--
	u.buf.deleteForward()
	u.buf.insertRune('\n')
	u.goalX = -1
	return true
}

// insertPaste adds bracketed-paste contents to the prompt without treating
// newlines as Enter. Control bytes are dropped; CRLF and CR become LF.
func (u *vimUI) insertPaste(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\t' || (r >= 0x20 && r != 0x7f) {
			b.WriteRune(r)
		}
	}
	u.buf.insertText(b.String())
	u.goalX = -1
	u.pending = ""
	u.flash = ""
}

func (u *vimUI) leaveInsertForNormal() {
	u.mode = modeNormal
	u.pending = ""
	u.goalX = -1
	if u.buf.pos > 0 && u.buf.text[u.buf.pos-1] != '\n' {
		u.buf.pos--
	}
	u.flash = ""
}

func (u *vimUI) moveVertical(dir int) {
	rows := promptRows(&u.buf, u.contentWidth())
	idx := rowIndexForPos(rows, u.buf.pos)
	if _, ng, moved := moveVisual(&u.buf, rows, idx, dir, u.goalX); moved {
		u.goalX = ng
		return
	}
	if dir < 0 {
		u.historyPrev()
	} else {
		u.historyNext()
	}
}

func (u *vimUI) killToLineEnd() {
	k := u.buf.deleteToLineEnd()
	if k != "" {
		u.killRing = k
		u.goalX = -1
	}
}

func (u *vimUI) killToLineStart() {
	k := u.buf.deleteToLineStart()
	if k != "" {
		u.killRing = k
		u.goalX = -1
	}
}

func (u *vimUI) killWordBack() {
	k := u.buf.deleteWordBack()
	if k != "" {
		u.killRing = k
		u.goalX = -1
	}
}

func (u *vimUI) killWordForward() {
	k := u.buf.deleteWordForward()
	if k != "" {
		u.killRing = k
		u.goalX = -1
	}
}

func (u *vimUI) yankKill() {
	if u.killRing == "" {
		u.flash = u.t("flash.killEmpty")
		return
	}
	u.buf.insertText(u.killRing)
	u.goalX = -1
}

func (u *vimUI) stashOrRestore() {
	if len(u.buf.text) > 0 {
		u.stash = u.buf.clone()
		u.stashMode = u.mode
		u.hasStash = true
		u.buf = editBuffer{}
		u.goalX = -1
		u.histIdx = -1
		u.histDraft = ""
		u.flash = u.t("flash.stashed")
		return
	}
	if u.hasStash {
		u.buf = u.stash.clone()
		u.mode = u.stashMode
		u.hasStash = false
		u.goalX = -1
		u.flash = u.t("flash.restored")
		return
	}
	u.flash = u.t("flash.noStash")
}

// submit routes a submitted prompt: a leading "/" is a slash command, anything
// else is conversation text sent to the Agent. In INSERT mode Enter submits;
// newlines are inserted by Ctrl+J, Shift+Enter, or a trailing backslash+Enter.
//
// A confirmed transcript quote is prepended to ordinary chat text as an
// ordinary Markdown blockquote (quote + "\n\n" + typed text, or the quote
// alone). Slash commands never take the quote: it stays pending for the next
// chat message. The combined text is what is echoed, pushed to history and
// handed to the Host; the quote never travels through the approval path.
func (u *vimUI) submit() cliEffect {
	typed := strings.TrimSpace(u.buf.String())
	if typed == "" && u.pendingQuote == "" {
		u.flash = u.t("flash.emptySubmit")
		return cliEffect{}
	}
	if typed == "/" {
		u.flash = u.t("flash.slashOnly")
		return cliEffect{}
	}
	command := strings.HasPrefix(typed, "/")
	text := typed
	if !command && u.pendingQuote != "" {
		text = combineQuotedMessage(u.pendingQuote, typed)
	}
	u.sessionPager = nil
	u.pushHistory(text)
	u.histIdx = -1
	u.histDraft = ""
	u.clearedDraft = ""
	u.log.appendUser(text)
	u.buf = editBuffer{}
	u.goalX = -1
	u.pending = ""
	u.mode = modeInsert
	u.resetCompletion()
	u.lastCtrlC = time.Time{}
	u.lastCtrlD = time.Time{}
	u.scroll = 0
	u.flash = ""
	if command {
		// Commands are never quoted; keep the pending quote and its highlight
		// for the next ordinary message.
		return cliEffect{kind: effectCommand, text: text}
	}
	u.clearPendingQuote()
	u.pendingText = text
	return cliEffect{kind: effectChat, text: text}
}

func (u *vimUI) pushHistory(text string) {
	if text == "" {
		return
	}
	if len(u.hist) == 0 || u.hist[len(u.hist)-1] != text {
		u.hist = append(u.hist, text)
	}
	if len(u.hist) > maxHistory {
		u.hist = append([]string(nil), u.hist[len(u.hist)-maxHistory:]...)
	}
}

func (u *vimUI) loadBuffer(text string) {
	u.buf = editBufferFromString(text)
	u.goalX = -1
	u.pending = ""
	u.scroll = 0
	u.resetCompletion()
}

func (u *vimUI) historyPrev() {
	if u.histIdx == -1 && u.buf.String() == "" && u.clearedDraft != "" {
		text := u.clearedDraft
		u.clearedDraft = ""
		u.loadBuffer(text)
		u.flash = u.t("flash.draftRecovered")
		return
	}
	if len(u.hist) == 0 {
		u.flash = u.t("flash.noHistory")
		return
	}
	if u.histIdx == -1 {
		u.histDraft = u.buf.String()
		u.histIdx = len(u.hist) - 1
	} else if u.histIdx > 0 {
		u.histIdx--
	} else {
		u.flash = u.t("flash.oldestHistory")
		return
	}
	u.loadBuffer(u.hist[u.histIdx])
}

func (u *vimUI) historyNext() {
	if u.histIdx == -1 {
		return
	}
	if u.histIdx < len(u.hist)-1 {
		u.histIdx++
		u.loadBuffer(u.hist[u.histIdx])
		return
	}
	u.histIdx = -1
	draft := u.histDraft
	u.histDraft = ""
	u.loadBuffer(draft)
}

func (u *vimUI) resetCompletion() {
	u.completeCycle = nil
	u.completeIdx = 0
	u.hasComplete = false
}

func (u *vimUI) completeSlash() {
	matches := slashMatchesFor(u.lang, u.buf.String())
	if len(matches) == 0 {
		u.flash = u.t("flash.tabOnlySlash")
		return
	}
	text := u.buf.String()
	if u.hasComplete && u.completeIdx < len(u.completeCycle) &&
		text == u.completeCycle[u.completeIdx].name {
		u.completeIdx = (u.completeIdx + 1) % len(u.completeCycle)
	} else {
		u.completeCycle = matches
		u.completeIdx = 0
		u.hasComplete = true
	}
	chosen := u.completeCycle[u.completeIdx]
	u.buf = editBufferFromString(chosen.name)
	u.goalX = -1
	u.flash = u.t("flash.tabComplete", chosen.name, u.completeIdx+1, len(u.completeCycle))
}

func (u *vimUI) scrollBy(delta int) {
	if delta == 0 {
		return
	}
	u.scroll += delta
	if u.scroll < 0 {
		u.scroll = 0
	}
	if m := u.maxScroll(); u.scroll > m {
		u.scroll = m
	}
}

func (u *vimUI) pageStep() int {
	n := u.layout().logRows - 1
	if n < 1 {
		n = 1
	}
	return n
}

func (u *vimUI) maxScroll() int {
	total := len(u.log.renderLines(innerWidth(u.width)))
	h := u.layout().logRows
	if total <= h {
		return 0
	}
	return total - h
}

// finishChat applies an async chat result if it still belongs to the active
// request. It reports whether the result was applied.
func (u *vimUI) finishChat(res chatResult) bool {
	if !u.busy || res.seq != u.activeSeq {
		return false
	}
	u.busy = false
	u.cancelActive = nil
	u.activeSeq = 0
	u.spin = 0
	u.live = liveState{}
	u.clearApprovalState()
	if res.output != "" {
		u.log.appendOutput(res.output)
	}
	if res.turn != nil {
		u.applyTurn(*res.turn)
	}
	if res.err != nil {
		if res.canceled {
			u.log.append(u.t("log.interruptedShort"), logMeta)
		} else {
			u.log.append("error: "+res.err.Error(), logError)
			if u.buf.String() == "" && u.pendingText != "" {
				u.buf = editBufferFromString(u.pendingText)
				u.goalX = -1
			}
		}
	}
	u.pendingText = ""
	u.scroll = 0
	return true
}

func (u *vimUI) elapsed() time.Duration {
	if !u.busy || u.started.IsZero() {
		return 0
	}
	d := u.now().Sub(u.started)
	if d < 0 {
		d = 0
	}
	return d
}

// clearApprovalState drops the pending approval card/input without sending a
// decision. Callers use it after a resolve or when the turn ends.
func (u *vimUI) clearApprovalState() {
	u.approval = nil
	u.approvalBuf = editBuffer{}
	u.approvalBusy = false
	u.approvalNote = ""
	u.goalX = -1
}

// applyApproval shows a newly polled pending approval. Already-resolved ids
// (late poll responses) and the currently shown request are ignored.
func (u *vimUI) applyApproval(p *wire.ApprovalRequest) {
	if p == nil || u.approvalResolved[p.ID] {
		return
	}
	if u.approval != nil && u.approval.ID == p.ID {
		return
	}
	u.approval = p
	u.approvalBuf = editBuffer{}
	u.approvalBusy = false
	u.approvalNote = ""
	u.goalX = -1
	u.log.append(u.t("log.approvalPending", oneLine(p.Description)), logMeta)
}

// markApprovalResolved records that id was decided (or was already stale) so a
// late poll response for it cannot re-open the card.
func (u *vimUI) markApprovalResolved(id string) {
	if u.approvalResolved == nil {
		u.approvalResolved = map[string]bool{}
	}
	u.approvalResolved[id] = true
}

// handleApprovalKey owns the keyboard while the approval card replaces the
// normal prompt: no chat typing, slash commands or NORMAL-mode motions.
func (u *vimUI) handleApprovalKey(ev keyEvent) cliEffect {
	if u.approval == nil {
		return cliEffect{}
	}
	if u.approvalBusy {
		// A decision POST is in flight: ignore edits/Enter so the decision is
		// posted once. Esc/Ctrl+C still cancel the whole turn.
		if ev.kind == keyEsc || (ev.kind == keyCtrl && ev.r == 'c') {
			u.interrupt()
		}
		return cliEffect{}
	}
	switch ev.kind {
	case keyRune:
		if len(u.approvalBuf.text) < 16 {
			u.approvalBuf.insertRune(ev.r)
			u.goalX = -1
		}
	case keyBackspace:
		u.approvalBuf.backspace()
	case keyDelete:
		u.approvalBuf.deleteForward()
	case keyLeft:
		u.approvalBuf.moveLeft()
	case keyRight:
		u.approvalBuf.moveRight()
	case keyHome:
		u.approvalBuf.home()
	case keyEnd:
		u.approvalBuf.end()
	case keyPaste:
		text := strings.TrimSpace(strings.ReplaceAll(ev.text, "\n", " "))
		if text != "" && len(u.approvalBuf.text) < 16 {
			u.approvalBuf.insertText(text)
			u.goalX = -1
		}
	case keyEnter:
		return u.submitApproval()
	case keyEsc:
		u.interrupt()
	case keyCtrl:
		switch ev.r {
		case 'c':
			u.interrupt()
		case 'u':
			u.approvalBuf = editBuffer{}
			u.goalX = -1
		}
	}
	return cliEffect{}
}

// submitApproval validates y/yes/n/no (case-insensitive) and turns a valid
// answer into an effect that the event loop posts exactly once.
func (u *vimUI) submitApproval() cliEffect {
	if u.approval == nil || u.approvalBusy {
		return cliEffect{}
	}
	approve, ok := parseApprovalAnswer(u.approvalBuf.String())
	if !ok {
		u.approvalNote = u.t("approval.invalid")
		return cliEffect{}
	}
	u.approvalBusy = true
	u.approvalNote = u.t("approval.submitting")
	return cliEffect{kind: effectApproval, text: u.approval.ID, approve: approve}
}
