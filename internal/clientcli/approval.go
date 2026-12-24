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
// and the line-mode approval prompt.
func approvalPromptLines(p *wire.ApprovalRequest) []string {
	lines := []string{
		"需要审批: " + p.Description,
		"工具: " + p.Tool + " · 操作: " + p.Action,
		"目标: " + p.Target,
	}
	if p.Reason != "" {
		lines = append(lines, "原因: "+p.Reason)
	}
	if p.Workspace != "" {
		lines = append(lines, "工作区: "+p.Workspace)
	}
	return lines
}

// writeApprovalPrompt writes the plain-text (ANSI / line-mode) approval input
// prompt. It never emits ANSI Escape sequences.
func writeApprovalPrompt(w io.Writer, p *wire.ApprovalRequest) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "=== 审批 / APPROVAL REQUIRED ===")
	for _, line := range approvalPromptLines(p) {
		fmt.Fprintln(w, line)
	}
	fmt.Fprint(w, "输入 y/yes 批准，n/no 拒绝（不分大小写），Enter 提交: ")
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
		fmt.Fprintf(out, "(new session %s)\n", id)
	}
	sessionID := r.current
	sendCtx, cancelSend := context.WithCancel(ctx)
	defer cancelSend()
	streaming := r.streaming
	events := make(chan wire.StreamEvent, 64)
	printer := &lineStreamPrinter{out: out}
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
				return false, errors.New("input closed while an approval was pending; the turn was canceled")
			}
			approve, valid := parseApprovalAnswer(line)
			if !valid {
				fmt.Fprintf(errOut, "无效输入 %q：请输入 y/yes 或 n/no（不分大小写）\n", strings.TrimSpace(line))
				writeApprovalPrompt(out, pending)
				continue
			}
			decideCtx, cancelDecide := context.WithTimeout(ctx, 10*time.Second)
			_, derr := r.api.DecideApproval(decideCtx, sessionID, pending.ID, approve)
			cancelDecide()
			if derr != nil {
				if failure.CodeOf(derr) == failure.Conflict {
					fmt.Fprintf(errOut, "审批已失效或已处理: %v\n", derr)
					pending = nil
					continue
				}
				fmt.Fprintf(errOut, "提交审批失败: %v\n", derr)
				writeApprovalPrompt(out, pending)
				continue
			}
			if approve {
				fmt.Fprintln(out, "已批准，继续执行…")
			} else {
				fmt.Fprintln(out, "已拒绝，等待 Agent 继续…")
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
			writeApprovalPrompt(out, pending)
		}
	}
}
