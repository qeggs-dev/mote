package clientcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// streamResult carries one provider/agent event from the active chat goroutine
// to the TUI event loop for incremental rendering.
type streamResult struct {
	seq   int
	event wire.StreamEvent
}

type chatResult struct {
	seq      int
	current  string
	output   string
	err      error
	canceled bool
	turn     *wire.SendMessageResponse
}

// approvalPollResult is one GetApproval poll for the active chat sequence.
type approvalPollResult struct {
	seq     int
	pending *wire.ApprovalRequest
	err     error
}

// approvalDecisionResult is one DecideApproval POST for the active chat.
type approvalDecisionResult struct {
	seq     int
	id      string
	approve bool
	err     error
}

// runVimSession runs the full-screen conversational prompt when both
// streams are real terminal handles. A setup failure is reported through
// handled=false so Run can fall back to the classic line loop before any
// output has been consumed. Once the screen has been entered, handled is true
// even on error and the deferred terminal restore always runs.
func runVimSession(ctx context.Context, r *repl, opts Options, startup string) (handled bool, err error) {
	inFile, ok := opts.In.(*os.File)
	if !ok {
		return false, nil
	}
	outFile, ok := opts.Out.(*os.File)
	if !ok {
		return false, nil
	}
	term, ttyErr := openTerminal(inFile, outFile)
	if ttyErr != nil {
		fmt.Fprintln(opts.Err, translate(r.lang, "startup.editorWarning", ttyErr))
		return false, nil
	}
	defer term.Close()

	width, height := 80, 24
	if w, h, sizeErr := terminalSize(outFile); sizeErr == nil && w > 0 && h > 0 {
		width, height = w, h
	}
	log := &logView{lang: r.lang}
	log.append(startup, logPlain)
	u := newVimUI(width, height, log)
	u.setLanguage(r.lang)

	keys := newKeySource(inFile, defaultEscTimeout)
	results := make(chan chatResult, 4)
	streamResults := make(chan streamResult, 64)
	pollResults := make(chan approvalPollResult, 2)
	decisionResults := make(chan approvalDecisionResult, 2)
	chosResults := make(chan chosPollResult, 2)
	spinner := time.NewTicker(spinnerInterval)
	defer spinner.Stop()
	// The frame ticker is independent of the 120ms spinner tick: stream
	// deltas only mark the UI dirty and are coalesced into the next frame at
	// ~30fps. It runs idly as a cheap channel receive; only flushDue paints.
	frameTick := time.NewTicker(streamFrameInterval)
	defer frameTick.Stop()
	sched := newFrameScheduler(u, outFile)
	pollInFlightSeq := 0
	chosPollInFlight := false

	// First frame is always a full paint.
	if _, werr := sched.flush(true); werr != nil {
		return true, werr
	}
	flushForced := func() error {
		sched.mark()
		_, werr := sched.flush(true)
		return werr
	}
	for {
		select {
		case <-ctx.Done():
			if u.cancelActive != nil {
				u.cancelActive()
			}
			return true, nil
		case ev, open := <-keys.events:
			if !open {
				if keys.err != nil && !errors.Is(keys.err, io.EOF) {
					return true, failure.Wrap(failure.Internal, keys.err, "read CLI input")
				}
				return true, nil
			}
			eff := u.handleKey(ev)
			switch eff.kind {
			case effectExit:
				return true, nil
			case effectCommand:
				if u.runCommand(r, eff.text) {
					return true, nil
				}
			case effectHistory:
				u.runHistory(r)
			case effectChat:
				u.startChat(ctx, r, eff.text, results, streamResults)
			case effectApproval:
				u.startApprovalDecision(ctx, r, eff, decisionResults)
			case effectSessionsPage:
				u.runSessionsPage(r, eff.step)
			}
			// Local input is latency-sensitive: flush in this same loop turn
			// rather than waiting for the frame ticker.
			if werr := flushForced(); werr != nil {
				return true, werr
			}
		case se := <-streamResults:
			if u.applyStreamEvent(se.seq, se.event) {
				sched.mark()
			}
			// Coalesce a bounded burst of already-queued deltas: they only
			// update state (no render/write) so one frame paints the newest
			// merged state. The bound keeps key input responsive under load.
		drain:
			for n := 0; n < streamDrainBatch; n++ {
				select {
				case se2 := <-streamResults:
					if u.applyStreamEvent(se2.seq, se2.event) {
						sched.mark()
					}
				default:
					break drain
				}
			}
		case res := <-results:
			if u.finishChat(res) {
				if res.current != "" {
					r.current = res.current
				}
				// done / error / cancel: force the complete final frame out now,
				// regardless of the stream frame budget.
				if werr := flushForced(); werr != nil {
					return true, werr
				}
			}
		case res := <-pollResults:
			if res.seq == pollInFlightSeq {
				pollInFlightSeq = 0
			}
			if u.applyApprovalPoll(res) {
				if werr := flushForced(); werr != nil {
					return true, werr
				}
			}
		case res := <-decisionResults:
			if u.applyApprovalDecision(res) {
				if werr := flushForced(); werr != nil {
					return true, werr
				}
			}
		case res := <-chosResults:
			chosPollInFlight = false
			if u.applyChosPollResult(res) {
				if werr := flushForced(); werr != nil {
					return true, werr
				}
			}
		case <-frameTick.C:
			if _, werr := sched.flushDue(sched.now()); werr != nil {
				return true, werr
			}
		case <-spinner.C:
			if u.busy {
				u.spin++
				sched.mark()
				// Poll for a pending approval without overlapping requests. The
				// active sequence and current session id guard against late
				// replies from an older turn.
				if u.approval == nil && u.activeSeq != 0 && pollInFlightSeq != u.activeSeq && r.current != "" {
					pollInFlightSeq = u.activeSeq
					startApprovalPoll(ctx, r, u.activeSeq, r.current, pollResults)
				}
			}
			if u.sessionChooser != nil && !chosPollInFlight && time.Since(u.sessionChooser.lastRefresh) >= chosPollInterval {
				u.sessionChooser.lastRefresh = time.Now()
				chosPollInFlight = true
				startChosPoll(ctx, r, u.sessionChooser, chosResults)
			}
			if w, h, sizeErr := terminalSize(outFile); sizeErr == nil && w > 0 && h > 0 &&
				(w != u.width || h != u.height) {
				u.width, u.height = w, h
				// Resize reflows every row: invalidate the diff cache and paint a
				// complete frame immediately.
				sched.invalidate()
				if werr := flushForced(); werr != nil {
					return true, werr
				}
			}
		}
	}
}

// runCommand executes a slash command through the existing repl.command,
// capturing its stdout/stderr so it becomes part of the transcript instead of
// writing over the full-screen prompt. Two TUI-only commands are routed here:
// /chos opens the interactive picker instead of printing the line-mode hint,
// /history replays through the Markdown-aware folded transcript renderer, and
// /sessions uses the shared paging helper so its page metadata can arm
// mouse-wheel page turns. Classic / ANSI clients keep using repl.command.
func (u *vimUI) runCommand(r *repl, line string) (quit bool) {
	oldOut, oldErr := r.out, r.errOut
	var buf bytes.Buffer
	r.out, r.errOut = &buf, &buf

	cmd, rest := splitCommandLine(line)
	u.sessionPager = nil
	var err error
	var info sessionPageInfo
	switch cmd {
	case "/chos":
		u.openChos(r)
	case "/openlink":
		u.runOpenLink()
	case "/history":
		u.runHistory(r)
	case "/sessions":
		info, err = r.sessionsPage(rest)
	default:
		quit, err = r.command(line)
	}
	r.out, r.errOut = oldOut, oldErr

	startBlock := len(u.log.blocks)
	if buf.Len() > 0 {
		u.log.appendOutput(buf.String())
	}
	if err != nil {
		u.log.append(u.t("error.prefix")+err.Error(), logError)
	}
	if cmd == "/sessions" && err == nil && info.total > 0 && info.pageCount > 1 && len(u.log.blocks) > startBlock {
		u.sessionPager = &sessionPager{
			page: info.page, pageCount: info.pageCount, total: info.total,
			blockStart: startBlock, blockEnd: len(u.log.blocks),
		}
	}
	u.scroll = 0
	u.goalX = -1
	u.resetCompletion()
	u.lastCtrlC = time.Time{}
	u.lastCtrlD = time.Time{}
	return quit
}

// startChat launches one Agent turn in the background while the loop keeps
// rendering the spinner and listening for Esc / Ctrl+C to cancel it.
func (u *vimUI) startChat(base context.Context, r *repl, text string, results chan<- chatResult, stream chan<- streamResult) {
	// Create the session before launching the turn so the approval poller knows
	// which session URL to query while SendMessage is blocked.
	if id, err := r.makeSessionIfNeeded(text); err != nil {
		u.log.append(u.t("error.prefix")+err.Error(), logError)
		if u.buf.String() == "" && u.pendingText != "" {
			u.buf = editBufferFromString(u.pendingText)
			u.goalX = -1
		}
		u.pendingText = ""
		return
	} else if id != "" {
		u.log.append(u.t("cmd.newSessionNotice", id), logMeta)
	}
	u.approvalResolved = map[string]bool{}
	u.clearApprovalState()

	u.live = liveState{}
	u.nextSeq++
	seq := u.nextSeq
	ctx, cancel := context.WithCancel(base)
	u.busy = true
	u.activeSeq = seq
	u.cancelActive = cancel
	u.spin = 0
	u.started = u.now()
	u.scroll = 0

	rc := *r
	rc.ctx = ctx
	go func() {
		var buf bytes.Buffer
		rc.out, rc.errOut = &buf, &buf
		var res wire.SendMessageResponse
		var err error
		if rc.streaming {
			res, err = rc.sendTurnStreaming(text, func(ev wire.StreamEvent) {
				select {
				case stream <- streamResult{seq: seq, event: ev}:
				case <-ctx.Done():
				}
			})
		} else {
			res, err = rc.sendTurn(text)
		}
		var turn *wire.SendMessageResponse
		if err == nil {
			turn = &res
		}
		canceled := ctx.Err() != nil
		cancel()
		results <- chatResult{
			seq:      seq,
			current:  rc.current,
			output:   buf.String(),
			err:      err,
			canceled: canceled,
			turn:     turn,
		}
	}()
}

// startApprovalPoll fetches the active turn's pending approval in the
// background. It never blocks the UI event loop.
func startApprovalPoll(ctx context.Context, r *repl, seq int, sessionID string, out chan<- approvalPollResult) {
	go func() {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		resp, err := r.api.GetApproval(pctx, sessionID)
		out <- approvalPollResult{seq: seq, pending: resp.Pending, err: err}
	}()
}

// startApprovalDecision posts the y/yes/n/no decision in the background. The
// event loop stays responsive and can still cancel the turn.
func (u *vimUI) startApprovalDecision(ctx context.Context, r *repl, eff cliEffect, out chan<- approvalDecisionResult) {
	seq := u.activeSeq
	sessionID := r.current
	approve := eff.approve
	id := eff.text
	go func() {
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err := r.api.DecideApproval(dctx, sessionID, id, approve)
		out <- approvalDecisionResult{seq: seq, id: id, approve: approve, err: err}
	}()
}

// applyApprovalPoll applies one poll result if it still belongs to the active
// chat. Network errors are ignored: the next ticker tick retries.
func (u *vimUI) applyApprovalPoll(res approvalPollResult) bool {
	if !u.busy || res.seq != u.activeSeq || res.err != nil {
		return false
	}
	if res.pending == nil {
		if u.approval != nil && !u.approvalBusy {
			u.clearApprovalState()
			return true
		}
		return false
	}
	if u.approval != nil || u.approvalResolved[res.pending.ID] {
		return false
	}
	u.applyApproval(res.pending)
	return true
}

// applyApprovalDecision applies the outcome of a DecideApproval POST. A 409
// CONFLICT means the request is stale or already handled: drop the card and let
// polling surface any newer pending request. Other errors keep the card so the
// user can retry; the original SendMessage stays pending in either case.
func (u *vimUI) applyApprovalDecision(res approvalDecisionResult) bool {
	if !u.busy || res.seq != u.activeSeq {
		return false
	}
	if res.err == nil {
		u.markApprovalResolved(res.id)
		if u.approval != nil && u.approval.ID == res.id {
			u.clearApprovalState()
		}
		if res.approve {
			u.log.append(u.t("loop.approvedLogged"), logMeta)
		} else {
			u.log.append(u.t("loop.rejectedLogged"), logMeta)
		}
		return true
	}
	if failure.CodeOf(res.err) == failure.Conflict {
		u.markApprovalResolved(res.id)
		if u.approval != nil && u.approval.ID == res.id {
			u.clearApprovalState()
		}
		u.log.append(u.t("loop.approvalStale"), logMeta)
		return true
	}
	if u.approval != nil && u.approval.ID == res.id {
		u.approvalBusy = false
		u.approvalNote = u.t("loop.approvalSubmitFailed", res.err.Error())
	}
	return true
}
