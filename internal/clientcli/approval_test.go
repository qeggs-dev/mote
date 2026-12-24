package clientcli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func approvalFixture(id string) *wire.ApprovalRequest {
	return &wire.ApprovalRequest{
		ID: id, Tool: "read_file", Description: "Read the external release notes",
		Action: "read", Target: "D:\\outside\\notes.txt",
		Reason: "path resolves outside the workspace", Workspace: "D:\\work\\repo",
	}
}

func approvalBusyUI(w, h int, id string) *vimUI {
	u := testUI(w, h)
	u.busy = true
	u.activeSeq = 1
	u.applyApproval(approvalFixture(id))
	return u
}

func TestParseApprovalAnswer(t *testing.T) {
	for _, in := range []string{"y", "Y", "yes", "YES", "Yes", " yes ", "yeS"} {
		approve, ok := parseApprovalAnswer(in)
		if !ok || !approve {
			t.Errorf("parseApprovalAnswer(%q) = %v,%v; want approve", in, approve, ok)
		}
	}
	for _, in := range []string{"n", "N", "no", "NO", "No", " no ", "nO"} {
		approve, ok := parseApprovalAnswer(in)
		if !ok || approve {
			t.Errorf("parseApprovalAnswer(%q) = %v,%v; want reject", in, approve, ok)
		}
	}
	for _, in := range []string{"", " ", "maybe", "yeah", "1", "0", "yes please", "yep", "true", "nope"} {
		if _, ok := parseApprovalAnswer(in); ok {
			t.Errorf("parseApprovalAnswer(%q) accepted an invalid answer", in)
		}
	}
}

func TestApprovalPromptReplacesComposerAndRendersDetails(t *testing.T) {
	u := testUI(120, 34)
	eff := submitText(u, "please read outside")
	if eff.kind != effectChat || eff.text != "please read outside" {
		t.Fatalf("chat submit effect = %+v", eff)
	}
	u.busy = true
	u.activeSeq = 1
	p := approvalFixture("apr-1")
	u.applyApproval(p)
	if u.approval == nil || u.approval.ID != p.ID {
		t.Fatalf("applyApproval did not set pending: %+v", u.approval)
	}
	if u.buf.String() != "" {
		t.Fatalf("chat buffer should stay empty while approval is shown: %q", u.buf.String())
	}
	// Ordinary typing goes to the approval input, never the chat buffer.
	feedText(u, "abc")
	if u.buf.String() != "" {
		t.Fatalf("normal chat buffer received approval-mode typing: %q", u.buf.String())
	}
	if u.approvalBuf.String() != "abc" {
		t.Fatalf("approval input = %q, want abc", u.approvalBuf.String())
	}
	frameANSI := u.renderFrame()
	plain := stripANSI(frameANSI)
	for _, want := range []string{
		p.Description, p.Tool, p.Action, p.Target, p.Reason, p.Workspace,
		"y/yes", "n/no", "审批模式", "APPROVAL", "审批>",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("approval frame missing %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(frameANSI, "\x1b[?25h") {
		t.Error("approval input cursor must be visible")
	}
	// Invalid answer: no effect, clear hint, approval stays.
	eff = pressKey(u, keyEnter)
	if eff.kind != effectNone {
		t.Fatalf("invalid approval input emitted effect %+v", eff)
	}
	if u.approval == nil {
		t.Fatal("invalid input closed the approval card")
	}
	if !strings.Contains(u.approvalNote, "y/yes") || !strings.Contains(u.approvalNote, "n/no") {
		t.Fatalf("invalid input hint = %q", u.approvalNote)
	}
	if !strings.Contains(stripANSI(u.renderFrame()), "无效输入") {
		t.Error("invalid input hint not rendered")
	}
	// Edit the answer to YES: Enter emits exactly one approval effect.
	for i := 0; i < 3; i++ {
		pressKey(u, keyBackspace)
	}
	feedText(u, "YES")
	eff = pressKey(u, keyEnter)
	if eff.kind != effectApproval || !eff.approve || eff.text != p.ID {
		t.Fatalf("valid approval effect = %+v, want approve for %s", eff, p.ID)
	}
	if eff := pressKey(u, keyEnter); eff.kind != effectNone {
		t.Fatalf("duplicate Enter produced another approval effect: %+v", eff)
	}
	if !u.approvalBusy || !strings.Contains(stripANSI(u.renderFrame()), "提交审批中") {
		t.Error("approval submission state not shown")
	}
}

func TestApprovalAnswersCaseInsensitiveThroughTUI(t *testing.T) {
	cases := []struct {
		in      string
		approve bool
	}{
		{"y", true}, {"Y", true}, {"yes", true}, {"Yes", true}, {"YES", true}, {"yeS", true},
		{"n", false}, {"N", false}, {"no", false}, {"No", false}, {"NO", false}, {"nO", false},
	}
	for _, tc := range cases {
		u := approvalBusyUI(90, 28, "apr-"+tc.in)
		feedText(u, tc.in)
		eff := pressKey(u, keyEnter)
		if eff.kind != effectApproval || eff.approve != tc.approve || eff.text != "apr-"+tc.in {
			t.Errorf("input %q -> effect %+v, want approve=%v", tc.in, eff, tc.approve)
		}
		if again := pressKey(u, keyEnter); again.kind != effectNone {
			t.Errorf("input %q: decision emitted twice: %+v", tc.in, again)
		}
	}
	for _, bad := range []string{"", "maybe", "yeah", "1", "true", "yes please", "yep"} {
		u := approvalBusyUI(90, 28, "apr-bad")
		feedText(u, bad)
		if eff := pressKey(u, keyEnter); eff.kind == effectApproval {
			t.Errorf("invalid input %q emitted approval effect %+v", bad, eff)
		}
		if u.approval == nil {
			t.Errorf("invalid input %q cleared the approval", bad)
		}
	}
}

func TestApprovalCtrlCAndEscCancelTurnWithoutApproving(t *testing.T) {
	for _, action := range []string{"ctrl-c", "esc"} {
		u := approvalBusyUI(90, 28, "apr-cancel")
		canceled := false
		u.cancelActive = func() { canceled = true }
		var eff cliEffect
		if action == "ctrl-c" {
			eff = pressCtrl(u, 'c')
		} else {
			eff = pressKey(u, keyEsc)
		}
		if !canceled || u.busy || u.cancelActive != nil {
			t.Errorf("%s: canceled=%v busy=%v cancelActive nil=%v; want turn interrupted", action, canceled, u.busy, u.cancelActive == nil)
		}
		if u.approval != nil || u.approvalBusy {
			t.Errorf("%s: approval state not cleared: %+v", action, u.approval)
		}
		if eff.kind == effectApproval {
			t.Errorf("%s: cancel must not approve: %+v", action, eff)
		}
		if strings.Contains(stripANSI(u.renderFrame()), "审批模式") {
			t.Errorf("%s: approval UI still rendered after cancel", action)
		}
		// Normal input works again, and a stray Enter is a normal empty submit.
		feedText(u, "normal")
		if u.buf.String() != "normal" {
			t.Errorf("%s: chat input not restored: %q", action, u.buf.String())
		}
	}
}

func TestApplyApprovalPollLifecycle(t *testing.T) {
	u := testUI(90, 28)
	u.busy = true
	u.activeSeq = 3
	p := approvalFixture("apr-p")
	if !u.applyApprovalPoll(approvalPollResult{seq: 3, pending: p}) {
		t.Fatal("first poll did not apply the pending approval")
	}
	if u.approval == nil || u.approval.ID != p.ID {
		t.Fatalf("approval after poll = %+v", u.approval)
	}
	if u.applyApprovalPoll(approvalPollResult{seq: 3, pending: p}) {
		t.Error("same pending approval applied twice")
	}
	other := approvalFixture("apr-other")
	if u.applyApprovalPoll(approvalPollResult{seq: 2, pending: other}) {
		t.Error("stale seq poll was applied")
	}
	if u.applyApprovalPoll(approvalPollResult{seq: 3, err: errors.New("network down")}) {
		t.Error("poll error changed the UI")
	}
	if u.approval == nil {
		t.Fatal("poll error cleared the shown approval")
	}
	// pending:null means the host no longer has a pending approval (e.g. canceled).
	if !u.applyApprovalPoll(approvalPollResult{seq: 3, pending: nil}) {
		t.Error("pending:null did not clear the approval UI")
	}
	if u.approval != nil {
		t.Fatal("approval still shown after pending:null")
	}
	// Already-resolved ids never re-open the card (late poll response).
	u.markApprovalResolved(p.ID)
	if u.applyApprovalPoll(approvalPollResult{seq: 3, pending: p}) {
		t.Error("resolved approval id was re-opened by a late poll")
	}
	if u.approval != nil {
		t.Fatal("resolved approval was shown again")
	}
}

func TestApplyApprovalDecisionOutcomes(t *testing.T) {
	u := testUI(90, 28)
	u.busy = true
	u.activeSeq = 5
	p := approvalFixture("apr-d")
	u.applyApproval(p)
	u.approvalBusy = true
	if !u.applyApprovalDecision(approvalDecisionResult{seq: 5, id: p.ID, approve: true}) {
		t.Fatal("successful decision did not apply")
	}
	if u.approval != nil || u.approvalBusy {
		t.Fatalf("approval not cleared after decision: %+v busy=%v", u.approval, u.approvalBusy)
	}
	if !u.approvalResolved[p.ID] || !logContains(u, "已批准") {
		t.Errorf("resolved map=%v log missing approval confirmation", u.approvalResolved)
	}
	if u.busy != true {
		t.Error("decision should leave the turn busy waiting for SendMessage")
	}

	p2 := approvalFixture("apr-conflict")
	u.applyApproval(p2)
	u.approvalBusy = true
	u.applyApprovalDecision(approvalDecisionResult{seq: 5, id: p2.ID, err: failure.New(failure.Conflict, "stale approval")})
	if u.approval != nil || !u.approvalResolved[p2.ID] {
		t.Errorf("conflict did not clear/mark the approval: %+v resolved=%v", u.approval, u.approvalResolved)
	}
	if !logContains(u, "失效") {
		t.Error("conflict did not log a stale notice")
	}

	p3 := approvalFixture("apr-retry")
	u.applyApproval(p3)
	u.approvalBusy = true
	u.applyApprovalDecision(approvalDecisionResult{seq: 5, id: p3.ID, err: failure.New(failure.Internal, "decision boom")})
	if u.approval == nil || u.approval.ID != p3.ID || u.approvalBusy {
		t.Fatalf("retryable error lost the card: %+v busy=%v", u.approval, u.approvalBusy)
	}
	if !strings.Contains(u.approvalNote, "decision boom") || !strings.Contains(stripANSI(u.renderFrame()), "decision boom") {
		t.Errorf("retryable error note = %q", u.approvalNote)
	}
	// A wrong-seq result is ignored.
	u.approvalBusy = true
	if u.applyApprovalDecision(approvalDecisionResult{seq: 99, id: p3.ID, approve: true}) {
		t.Error("stale-seq decision was applied")
	}
	if u.approval == nil || !u.approvalBusy {
		t.Error("stale-seq decision changed active approval state")
	}
}

func TestFinishChatClearsApprovalAndRestoresComposer(t *testing.T) {
	u := approvalBusyUI(90, 28, "apr-finish")
	u.approvalBusy = true
	ok := u.finishChat(chatResult{seq: 1, current: "ses_1", output: "done\n", turn: &wire.SendMessageResponse{Content: "done"}})
	if !ok {
		t.Fatal("finishChat did not apply")
	}
	if u.busy || u.approval != nil || u.approvalBusy {
		t.Fatalf("finishChat left busy/approval state: busy=%v approval=%+v", u.busy, u.approval)
	}
	plain := stripANSI(u.renderFrame())
	if strings.Contains(plain, "审批模式") {
		t.Error("approval mode still rendered after finishChat")
	}
	if !strings.Contains(plain, "输入消息") {
		t.Error("normal prompt placeholder not restored after finishChat")
	}
	feedText(u, "hi")
	if u.buf.String() != "hi" {
		t.Errorf("normal input after finishChat = %q", u.buf.String())
	}
}

func TestApprovalRenderFitsSmallTerminals(t *testing.T) {
	for _, dims := range [][2]int{{40, 12}, {32, 8}, {20, 6}, {80, 24}} {
		u := approvalBusyUI(dims[0], dims[1], "apr-small")
		feedText(u, "yes")
		frame := u.renderFrame()
		rows := strings.Split(frame, "\r\n")
		if len(rows) != dims[1] {
			t.Errorf("frame %dx%d has %d rows, want %d", dims[0], dims[1], len(rows), dims[1])
		}
		plain := stripANSI(frame)
		if !strings.Contains(plain, "审批>") || !strings.Contains(plain, "yes") {
			t.Errorf("frame %dx%d lost the approval input:\n%s", dims[0], dims[1], plain)
		}
	}
	// Sanity that approval mode is not accidentally treated as command draft.
	u := approvalBusyUI(80, 24, "apr-draft")
	u.buf = editBufferFromString("/help")
	feedText(u, "x")
	if u.buf.String() != "/help" {
		t.Error("approval typing changed the stashed chat draft")
	}
}

var _ = time.Now
