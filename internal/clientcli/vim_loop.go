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

type chatResult struct {
	seq      int
	current  string
	output   string
	err      error
	canceled bool
	turn     *wire.SendMessageResponse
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
		fmt.Fprintf(opts.Err, "warning: interactive editor unavailable: %v (using line mode)\n", ttyErr)
		return false, nil
	}
	defer term.Close()

	width, height := 80, 24
	if w, h, sizeErr := terminalSize(outFile); sizeErr == nil && w > 0 && h > 0 {
		width, height = w, h
	}
	log := &logView{}
	log.append(startup, logPlain)
	u := newVimUI(width, height, log)

	keys := newKeySource(inFile, defaultEscTimeout)
	results := make(chan chatResult, 4)
	ticker := time.NewTicker(spinnerInterval)
	defer ticker.Stop()

	dirty := true
	for {
		if dirty {
			if _, werr := io.WriteString(outFile, u.renderFrame()); werr != nil {
				return true, werr
			}
			dirty = false
		}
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
				u.startChat(ctx, r, eff.text, results)
			}
			dirty = true
		case res := <-results:
			if u.finishChat(res) {
				if res.current != "" {
					r.current = res.current
				}
				dirty = true
			}
		case <-ticker.C:
			if u.busy {
				u.spin++
				dirty = true
			}
			if w, h, sizeErr := terminalSize(outFile); sizeErr == nil && w > 0 && h > 0 &&
				(w != u.width || h != u.height) {
				u.width, u.height = w, h
				dirty = true
			}
		}
	}
}

// runCommand executes a slash command through the existing repl.command,
// capturing its stdout/stderr so it becomes part of the transcript instead of
// writing over the full-screen prompt.
func (u *vimUI) runCommand(r *repl, line string) (quit bool) {
	oldOut, oldErr := r.out, r.errOut
	var buf bytes.Buffer
	r.out, r.errOut = &buf, &buf
	quit, err := r.command(line)
	r.out, r.errOut = oldOut, oldErr
	if buf.Len() > 0 {
		u.log.appendOutput(buf.String())
	}
	if err != nil {
		u.log.append("error: "+err.Error(), logError)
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
func (u *vimUI) startChat(base context.Context, r *repl, text string, results chan<- chatResult) {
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
		res, err := rc.sendTurn(text)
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
