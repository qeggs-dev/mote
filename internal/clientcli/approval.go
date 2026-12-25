package clientcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// approvalPollInterval is how often the interactive clients check for a
// pending approval while a turn is running.
const approvalPollInterval = 120 * time.Millisecond

// parseApprovalAnswer accepts y/yes/n/no case-insensitively and ignores
// surrounding whitespace. ok=false means the input is not a valid decision.
func parseApprovalAnswer(raw string) (approve bool, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "y", "yes":
		return true, true
	case "n", "no":
		return false, true
	}
	return false, false
}

// approvalPromptLines formats the fields shown in both the TUI approval card
// and the line-mode approval prompt (English default).
func approvalPromptLines(p *wire.ApprovalRequest) []string {
	return approvalPromptLinesLang(DefaultLanguage, p)
}

// approvalPromptLinesLang is approvalPromptLines localized to lang.
func approvalPromptLinesLang(lang string, p *wire.ApprovalRequest) []string {
	lines := []string{
		translate(lang, "approval.field.title", p.Description),
		translate(lang, "approval.field.toolAction", p.Tool, p.Action),
		translate(lang, "approval.field.target", p.Target),
	}
	if p.Reason != "" {
		lines = append(lines, translate(lang, "approval.field.reason", p.Reason))
	}
	if p.Workspace != "" {
		lines = append(lines, translate(lang, "approval.field.workspace", p.Workspace))
	}
	return lines
}

// writeApprovalPrompt writes the plain-text (ANSI / line-mode) approval input
// prompt in the default language.
func writeApprovalPrompt(w io.Writer, p *wire.ApprovalRequest) {
	writeApprovalPromptLang(w, DefaultLanguage, p)
}

// writeApprovalPromptLang writes the plain-text (ANSI / line-mode) approval
// input prompt in lang. It never emits ANSI Escape sequences.
func writeApprovalPromptLang(w io.Writer, lang string, p *wire.ApprovalRequest) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, translate(lang, "approval.banner"))
	for _, line := range approvalPromptLinesLang(lang, p) {
		fmt.Fprintln(w, line)
	}
	fmt.Fprint(w, translate(lang, "approval.linePrompt"))
}

type lineChatResult struct {
	res wire.SendMessageResponse
	err error
}

type linePollResult struct {
	pending *wire.ApprovalRequest
	err     error
}

// chatWithApproval runs one line-mode chat turn. While SendMessage is blocked
// on a pending approval it polls the Host and reads y/yes/n/no decisions from
// the same line input stream. It returns when the turn finishes, ctx is
// canceled, or the input stream closes while a decision is required.
func (r *repl) chatWithApproval(ctx context.Context, text string, lines <-chan string, out, errOut io.Writer) (bool, error) {
	if id, err := r.makeSessionIfNeeded(text); err != nil {
		return false, err
	} else if id != "" {
		fmt.Fprintln(out, r.t("cmd.newSessionNotice", id))
	}
	sessionID := r.current
	sendCtx, cancelSend := context.WithCancel(ctx)
	defer cancelSend()
	streaming := r.streaming
	events := make(chan wire.StreamEvent, 64)
	printer := &lineStreamPrinter{out: out, lang: r.lang}
	done := make(chan lineChatResult, 1)
	go func() {
		var res wire.SendMessageResponse
		var err error
		if streaming {
			res, err = r.api.SendMessageStream(sendCtx, sessionID, text, func(ev wire.StreamEvent) error {
				select {
				case events <- ev:
					return nil
				case <-sendCtx.Done():
					return sendCtx.Err()
				}
			})
		} else {
			res, err = r.api.SendMessage(sendCtx, sessionID, text)
		}
		done <- lineChatResult{res: res, err: err}
	}()

	var pending *wire.ApprovalRequest
	ticker := time.NewTicker(approvalPollInterval)
	defer ticker.Stop()
	var pollInFlight bool
	pollCh := make(chan linePollResult, 1)

	for {
		var input <-chan string
		if pending != nil {
			input = lines
		}
		var eventCh <-chan wire.StreamEvent
		if streaming {
			eventCh = events
		}
		select {
		case <-ctx.Done():
			cancelSend()
			return false, nil
		case ev := <-eventCh:
			printer.handle(ev)
		case res := <-done:
			if streaming {
				for {
					select {
					case ev := <-events:
						printer.handle(ev)
						continue
					default:
					}
					break
				}
				printer.finish()
			}
			if res.err != nil {
				return false, res.err
			}
			if streaming {
				r.renderTurnStreamed(res.res, printer.wroteText)
			} else {
				r.renderTurn(res.res)
			}
			return false, nil
		case line, ok := <-input:
			if !ok {
				// stdin closed while a decision was required: cancel the turn
				// instead of hanging forever. Never treat EOF as approval.
				cancelSend()
				return false, errors.New(r.t("approval.inputClosed"))
			}
			approve, valid := parseApprovalAnswer(line)
			if !valid {
				fmt.Fprintf(errOut, r.t("approval.lineInvalid"), strings.TrimSpace(line))
				writeApprovalPromptLang(out, r.lang, pending)
				continue
			}
			decideCtx, cancelDecide := context.WithTimeout(ctx, 10*time.Second)
			_, derr := r.api.DecideApproval(decideCtx, sessionID, pending.ID, approve)
			cancelDecide()
			if derr != nil {
				if failure.CodeOf(derr) == failure.Conflict {
					fmt.Fprintf(errOut, r.t("approval.lineStale"), derr)
					pending = nil
					continue
				}
				fmt.Fprintf(errOut, r.t("approval.lineSubmitFailed"), derr)
				writeApprovalPromptLang(out, r.lang, pending)
				continue
			}
			if approve {
				fmt.Fprintln(out, r.t("approval.lineApproved"))
			} else {
				fmt.Fprintln(out, r.t("approval.lineRejected"))
			}
			pending = nil
		case <-ticker.C:
			if pending != nil || pollInFlight {
				continue
			}
			pollInFlight = true
			go func(sid string) {
				pctx, pcancel := context.WithTimeout(ctx, apiclient.ApprovalPollTimeout)
				defer pcancel()
				resp, perr := r.api.GetApproval(pctx, sid)
				pollCh <- linePollResult{pending: resp.Pending, err: perr}
			}(sessionID)
		case pr := <-pollCh:
			pollInFlight = false
			if pr.err != nil {
				continue
			}
			if pr.pending == nil {
				if pending == nil {
					continue
				}
				pending = nil
				continue
			}
			if pending != nil {
				continue
			}
			pending = pr.pending
			writeApprovalPromptLang(out, r.lang, pending)
		}
	}
}
