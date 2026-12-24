package clientcli

import (
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/wire"
)

func turnUser(text string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Content: text}
}

func turnAssistant(content string, calls ...llm.ToolCall) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: content, ToolCalls: calls}
}

func turnTool(id, content string) llm.Message {
	return llm.Message{Role: llm.RoleTool, ToolCallID: id, Content: content}
}

func renderedLogText(u *vimUI, width int) string {
	lines := u.log.renderLines(width)
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	return strings.Join(texts, "\n")
}

func TestToolEntryFoldedByDefault(t *testing.T) {
	res := wire.SendMessageResponse{
		ToolCalls: 2, Steps: 3, Usage: llm.Usage{TotalTokens: 42},
		Messages: []llm.Message{
			turnUser("go"),
			turnAssistant("Let me look.",
				llm.ToolCall{ID: "c1", Name: "read_file", Arguments: "{\"path\":\"greeting.txt\",\"description\":\"读取 greeting.txt 内容\"}"},
				llm.ToolCall{ID: "c2", Name: "list_dir", Arguments: "{\"path\":\".\",\"description\":\"列出目录\"}"},
			),
			turnTool("c1", "RESULT-BODY-ONE\nsecond"),
			turnTool("c2", "entry-a\nentry-b"),
			turnAssistant("Done."),
		},
	}
	u := testUI(80, 24)
	u.applyTurn(res)
	if len(u.tools) != 2 {
		t.Fatalf("tools = %d, want 2 (call+result must fold into one entry)", len(u.tools))
	}
	if u.tools[0].ID != 1 || u.tools[1].ID != 2 {
		t.Fatalf("ids = %d,%d", u.tools[0].ID, u.tools[1].ID)
	}
	if u.tools[0].Expanded || u.tools[1].Expanded {
		t.Fatal("tool entries must stay folded by default")
	}
	if u.tools[0].Description != "读取 greeting.txt 内容" || u.tools[1].Description != "列出目录" {
		t.Fatalf("descriptions = %q / %q", u.tools[0].Description, u.tools[1].Description)
	}
	if !u.tools[0].HasResult || u.tools[0].Result != "RESULT-BODY-ONE\nsecond" {
		t.Fatalf("result pairing failed: %+v", u.tools[0])
	}

	text := renderedLogText(u, innerWidth(80))
	for _, want := range []string{
		"Let me look.", "→ [1] read_file · 读取 greeting.txt 内容",
		"→ [2] list_dir · 列出目录", "Done.", "[2 tool call(s), 3 step(s), 42 tokens]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("default transcript missing %q\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"\"path\"", "RESULT-BODY-ONE", "entry-a", "参数:", "结果:", "已展开"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("default transcript leaked %q\n%s", unwanted, text)
		}
	}
	// Supporting assistant text and the folded entries keep message order.
	iLook := strings.Index(text, "Let me look.")
	i1 := strings.Index(text, "→ [1] read_file")
	i2 := strings.Index(text, "→ [2] list_dir")
	iDone := strings.Index(text, "Done.")
	if !(iLook < i1 && i1 < i2 && i2 < iDone) {
		t.Errorf("unexpected transcript order: %d %d %d %d\n%s", iLook, i1, i2, iDone, text)
	}

	// The whole frame renders the same collapsed header (no automatic expand).
	frame := stripANSI(u.renderFrame())
	if !strings.Contains(frame, "→ [1] read_file · 读取 greeting.txt 内容") {
		t.Errorf("collapsed tool header missing from frame\n%s", frame)
	}
	if strings.Contains(frame, "RESULT-BODY-ONE") {
		t.Error("collapsed frame leaked the tool result")
	}
}

func TestToolNoDescriptionFallbackAndMissingResult(t *testing.T) {
	res := wire.SendMessageResponse{
		ToolCalls: 3,
		Messages: []llm.Message{
			turnUser("legacy"),
			turnAssistant("",
				llm.ToolCall{ID: "a", Name: "legacy_read", Arguments: "{\"path\":\"x.txt\"}"},
				llm.ToolCall{ID: "b", Name: "bad_json", Arguments: "{not json"},
				llm.ToolCall{ID: "c", Name: "no_result", Arguments: "{\"description\":\"only called\"}"},
			),
			turnTool("a", "legacy ok"),
		},
	}
	u := testUI(80, 24)
	u.applyTurn(res)
	if len(u.tools) != 3 {
		t.Fatalf("tools = %d, want 3", len(u.tools))
	}
	text := renderedLogText(u, innerWidth(80))
	if !strings.Contains(text, "→ [1] legacy_read · （无描述）") || !strings.Contains(text, "→ [2] bad_json · （无描述）") {
		t.Errorf("missing-description fallback not rendered:\n%s", text)
	}
	if !strings.Contains(text, "→ [3] no_result · only called") {
		t.Errorf("valid description after invalid ones missing:\n%s", text)
	}
	if strings.Contains(text, "x.txt") || strings.Contains(text, "legacy ok") || strings.Contains(text, "not json") {
		t.Errorf("fallback leaked args/result:\n%s", text)
	}
	if u.tools[2].HasResult {
		t.Error("no_result unexpectedly has a result")
	}

	pressKey(u, keyEsc)
	for _, cmd := range []string{"expand 1", "expand 2", "expand 3"} {
		_ = enterColon(t, u, cmd)
	}
	text = renderedLogText(u, innerWidth(80))
	for _, want := range []string{"\"path\":\"x.txt\"", "legacy ok", "not json", "（未返回结果）"} {
		if !strings.Contains(text, want) {
			t.Errorf("expanded legacy entry missing %q\n%s", want, text)
		}
	}
}

func TestToolExpandOnlyViaColonCommand(t *testing.T) {
	res := wire.SendMessageResponse{
		ToolCalls: 1,
		Messages: []llm.Message{
			turnUser("read"),
			turnAssistant("",
				llm.ToolCall{ID: "c1", Name: "read_file", Arguments: "{\"path\":\"notes.txt\",\"description\":\"读取 notes.txt\"}"},
			),
			turnTool("c1", "error: permission denied"),
			turnAssistant("The read failed."),
		},
	}
	u := testUI(80, 24)
	u.applyTurn(res)
	if u.tools[0].Expanded {
		t.Fatal("error result must not auto-expand the tool entry")
	}
	text := renderedLogText(u, innerWidth(80))
	if strings.Contains(text, "permission denied") || strings.Contains(text, "\"path\"") {
		t.Fatalf("collapsed error entry leaked details:\n%s", text)
	}
	// Rendering/resizing does not auto-expand either.
	u.width = 60
	text = renderedLogText(u, innerWidth(60))
	if u.tools[0].Expanded || strings.Contains(text, "permission denied") {
		t.Fatal("resize auto-expanded a tool entry")
	}
	u.width = 80

	pressKey(u, keyEsc)
	_ = enterColon(t, u, "expand 1")
	if !u.tools[0].Expanded {
		t.Fatal(":expand 1 did not expand")
	}
	text = renderedLogText(u, innerWidth(80))
	for _, want := range []string{
		"→ [1] read_file · 读取 notes.txt  [已展开]",
		"描述:", "参数:", "{\"path\":\"notes.txt\",\"description\":\"读取 notes.txt\"}",
		"结果:", "error: permission denied",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("expanded transcript missing %q\n%s", want, text)
		}
	}
	for _, line := range u.log.renderLines(innerWidth(80)) {
		if displayWidth(line.text) > innerWidth(80) {
			t.Errorf("expanded row too wide: %q", line.text)
		}
	}

	_ = enterColon(t, u, "collapse 1")
	if u.tools[0].Expanded {
		t.Fatal(":collapse 1 did not fold")
	}
	text = renderedLogText(u, innerWidth(80))
	if strings.Contains(text, "permission denied") || strings.Contains(text, "参数:") {
		t.Fatalf("collapse did not restore the description-only entry:\n%s", text)
	}
	if !strings.Contains(text, "→ [1] read_file · 读取 notes.txt") {
		t.Fatalf("collapsed summary missing after collapse:\n%s", text)
	}

	_ = enterColon(t, u, "toggle 1")
	if !u.tools[0].Expanded {
		t.Fatal(":toggle 1 did not expand")
	}
	if !strings.Contains(renderedLogText(u, innerWidth(80)), "permission denied") {
		t.Fatal("toggle expansion did not re-render")
	}
}

func TestToolNumberingStableAcrossTurns(t *testing.T) {
	u := testUI(80, 24)
	turn1 := wire.SendMessageResponse{
		ToolCalls: 1,
		Messages: []llm.Message{
			turnUser("one"),
			turnAssistant("", llm.ToolCall{ID: "a", Name: "read_file", Arguments: "{\"description\":\"first read\",\"path\":\"one.txt\"}"}),
			turnTool("a", "FIRST-RESULT"),
			turnAssistant("first done"),
		},
	}
	u.applyTurn(turn1)
	if len(u.tools) != 1 || u.tools[0].ID != 1 {
		t.Fatalf("after turn1: %+v", u.tools)
	}
	pressKey(u, keyEsc)
	_ = enterColon(t, u, "expand 1")
	if !u.tools[0].Expanded {
		t.Fatal("expand 1 failed")
	}

	// Turn 2 resembles wire responses: the full conversation comes back, and
	// only messages after the last user message are new.
	turn2Messages := append([]llm.Message(nil), turn1.Messages...)
	turn2Messages = append(turn2Messages,
		turnUser("two"),
		turnAssistant("working",
			llm.ToolCall{ID: "b", Name: "edit_file", Arguments: "{\"description\":\"edit second\",\"path\":\"two.txt\"}"},
			llm.ToolCall{ID: "c", Name: "list_dir", Arguments: "{\"description\":\"list third\"}"},
		),
		turnTool("b", "SECOND-RESULT"),
		turnTool("c", "THIRD-RESULT"),
		turnAssistant("second done"),
	)
	turn2 := wire.SendMessageResponse{ToolCalls: 2, Messages: turn2Messages}
	u.applyTurn(turn2)
	if len(u.tools) != 3 {
		t.Fatalf("after turn2 tools = %d, want 3", len(u.tools))
	}
	if u.tools[0].ID != 1 || u.tools[1].ID != 2 || u.tools[2].ID != 3 {
		t.Fatalf("ids after turn2 = %d,%d,%d", u.tools[0].ID, u.tools[1].ID, u.tools[2].ID)
	}
	if u.tools[1].Name != "edit_file" || u.tools[2].Name != "list_dir" {
		t.Fatalf("turn2 entries = %+v %+v", u.tools[1], u.tools[2])
	}
	if !u.tools[0].Expanded || u.tools[1].Expanded || u.tools[2].Expanded {
		t.Fatalf("expansion state not retained/isolated: %v %v %v", u.tools[0].Expanded, u.tools[1].Expanded, u.tools[2].Expanded)
	}
	text := renderedLogText(u, innerWidth(80))
	if strings.Count(text, "→ [1] read_file") != 1 || strings.Count(text, "→ [2] edit_file") != 1 {
		t.Fatalf("old entries reprinted or missing:\n%s", text)
	}
	if !strings.Contains(text, "FIRST-RESULT") {
		t.Fatal("expanded tool 1 lost its detail after the next turn")
	}
	if strings.Contains(text, "SECOND-RESULT") || strings.Contains(text, "THIRD-RESULT") {
		t.Fatal("turn2 entries leaked results while folded")
	}
	_ = enterColon(t, u, "expand 3")
	if !u.tools[2].Expanded {
		t.Fatal("expand 3 failed")
	}

	// A new turn continues numbering (4...) and leaves earlier expansion intact.
	turn3 := wire.SendMessageResponse{ToolCalls: 1, Messages: []llm.Message{
		turnUser("three"),
		turnAssistant("", llm.ToolCall{ID: "d", Name: "read_file", Arguments: "{\"description\":\"fourth read\"}"}),
		turnTool("d", "FOURTH-RESULT"),
	}}
	u.applyTurn(turn3)
	if len(u.tools) != 4 || u.tools[3].ID != 4 || !u.tools[0].Expanded {
		t.Fatalf("turn3 numbering/state = %+v", u.tools)
	}
}

func TestToolResultTruncationAndScrollIntegration(t *testing.T) {
	long := strings.Repeat("x", maxToolResultRunes+50)
	res := wire.SendMessageResponse{
		ToolCalls: 1,
		Messages: []llm.Message{
			turnUser("big"),
			turnAssistant("", llm.ToolCall{ID: "a", Name: "read_file", Arguments: "{\"description\":\"read a very big file\"}"}),
			turnTool("a", long),
		},
	}
	u := testUI(80, 24)
	u.applyTurn(res)
	pressKey(u, keyEsc)
	before := u.maxScroll()
	_ = enterColon(t, u, "expand 1")
	text := renderedLogText(u, innerWidth(80))
	if !strings.Contains(text, "结果已截断") || !strings.Contains(text, "20050") {
		t.Fatalf("20k truncation notice missing:\n%s", text[:min(len(text), 500)])
	}
	if got := strings.Count(text, "x"); got != maxToolResultRunes {
		t.Errorf("truncated result x count = %d, want %d", got, maxToolResultRunes)
	}
	if u.maxScroll() <= before {
		t.Fatal("expanded tool detail should increase scrollback height")
	}

	// Existing PageUp/PageDown scroll mechanism continues to work with the
	// dynamically taller transcript.
	pressKey(u, keyPageUp)
	if u.scroll == 0 {
		t.Fatal("PageUp did not scroll after expanding a tool entry")
	}
	pressKey(u, keyPageDown)
	if u.scroll != 0 {
		t.Fatalf("PageDown did not return to the tail: %d", u.scroll)
	}
}

func TestFinishChatAppliesStructuredTurn(t *testing.T) {
	res := &wire.SendMessageResponse{
		ToolCalls: 1,
		Messages: []llm.Message{
			turnUser("hi"),
			turnAssistant("", llm.ToolCall{ID: "a", Name: "read_file", Arguments: "{\"description\":\"read hi.txt\",\"path\":\"hi.txt\"}"}),
			turnTool("a", "HI-RESULT"),
			turnAssistant("hello back"),
		},
	}
	u := testUI(80, 24)
	u.busy = true
	u.activeSeq = 7
	u.pendingText = "hi"
	ok := u.finishChat(chatResult{seq: 7, current: "ses_1", output: "(new session ses_1)\n", turn: res})
	if !ok || u.busy {
		t.Fatalf("finishChat failed: ok=%v busy=%v", ok, u.busy)
	}
	text := renderedLogText(u, innerWidth(80))
	for _, want := range []string{"(new session ses_1)", "→ [1] read_file · read hi.txt", "hello back"} {
		if !strings.Contains(text, want) {
			t.Errorf("structured finishChat missing %q\n%s", want, text)
		}
	}
	if strings.Contains(text, "HI-RESULT") || strings.Contains(text, "\"path\"") {
		t.Fatal("structured finishChat leaked folded details")
	}
	if len(u.tools) != 1 || u.tools[0].Expanded {
		t.Fatalf("finishChat tool entry state = %+v", u.tools)
	}
}

func TestToolOrphanResultAndMissingCallDetails(t *testing.T) {
	res := wire.SendMessageResponse{
		Messages: []llm.Message{
			turnUser("orphan"),
			{Role: llm.RoleTool, ToolCallID: "missing", Name: "ghost_tool", Content: "ORPHAN-RESULT"},
		},
	}
	u := testUI(80, 24)
	u.applyTurn(res)
	if len(u.tools) != 1 || u.tools[0].ID != 1 || !u.tools[0].HasResult || u.tools[0].HasCall {
		t.Fatalf("orphan entry = %+v", u.tools[0])
	}
	text := renderedLogText(u, innerWidth(80))
	if !strings.Contains(text, "→ [1] ghost_tool · （无描述）") || strings.Contains(text, "ORPHAN-RESULT") {
		t.Fatalf("orphan collapsed rendering wrong:\n%s", text)
	}
	pressKey(u, keyEsc)
	_ = enterColon(t, u, "expand 1")
	text = renderedLogText(u, innerWidth(80))
	if !strings.Contains(text, "未找到对应的 tool call") || !strings.Contains(text, "ORPHAN-RESULT") {
		t.Fatalf("orphan expanded rendering wrong:\n%s", text)
	}
}
