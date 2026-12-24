package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/wire"
)

// enterColon types ":text" in NORMAL mode and submits it with Enter, returning
// the resulting effect.
func enterColon(t *testing.T, u *vimUI, text string) cliEffect {
	t.Helper()
	if u.mode != modeNormal {
		t.Fatalf("enterColon: mode = %v, want NORMAL", u.mode)
	}
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	if !u.colon {
		t.Fatal("':' did not open the colon command line")
	}
	feedText(u, text)
	return u.handleKey(keyEvent{kind: keyEnter})
}

func TestColonEntryDisplayCancelAndDraftIsolation(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "hello")
	pressKey(u, keyEsc) // NORMAL with a draft
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	if !u.colon {
		t.Fatal(": did not enter colon command input in NORMAL")
	}
	if u.buf.String() != "hello" || u.mode != modeNormal {
		t.Fatalf("colon open disturbed the normal draft: buf=%q mode=%v", u.buf.String(), u.mode)
	}
	plain := stripANSI(u.renderFrame())
	for _, want := range []string{"● NORMAL · 模态", "COMMAND", "输入 : 命令", "Esc 取消"} {
		if !strings.Contains(plain, want) {
			t.Errorf("colon frame missing %q\n%s", want, plain)
		}
	}
	rows := framePlainRows(u)
	foundPrefix := false
	for _, row := range rows {
		if strings.HasPrefix(row, ": ") {
			foundPrefix = true
			break
		}
	}
	if !foundPrefix {
		t.Errorf("colon prefix is not visible in the input row:\n%s", plain)
	}

	feedText(u, "sessions")
	if u.cmd.String() != "sessions" || u.buf.String() != "hello" {
		t.Fatalf("colon text went to the wrong buffer: cmd=%q buf=%q", u.cmd.String(), u.buf.String())
	}
	eff := pressKey(u, keyEnter)
	if eff.kind != effectCommand || eff.text != "/sessions" {
		t.Fatalf("colon sessions effect = %+v", eff)
	}
	if u.colon || u.mode != modeNormal || u.buf.String() != "hello" || u.cmd.String() != "" {
		t.Fatalf("after colon execute: colon=%v mode=%v buf=%q cmd=%q", u.colon, u.mode, u.buf.String(), u.cmd.String())
	}

	// Esc cancels without running anything and leaves the draft alone.
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	feedText(u, "status")
	eff = pressKey(u, keyEsc)
	if eff.kind != effectNone || u.colon || u.mode != modeNormal || u.buf.String() != "hello" {
		t.Fatalf("Esc cancel: eff=%+v colon=%v mode=%v buf=%q", eff, u.colon, u.mode, u.buf.String())
	}

	// Ctrl+C also cancels the command line (it must not clear the draft/exit).
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	feedText(u, "status")
	eff = pressCtrl(u, 'c')
	if eff.kind != effectNone || u.colon || u.buf.String() != "hello" {
		t.Fatalf("Ctrl+C cancel: eff=%+v colon=%v buf=%q", eff, u.colon, u.buf.String())
	}

	// Empty colon + Enter just closes the command line.
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	eff = pressKey(u, keyEnter)
	if eff.kind != effectNone || u.colon {
		t.Fatalf("empty colon submit: eff=%+v colon=%v", eff, u.colon)
	}
}

func TestColonCommandRoutingTable(t *testing.T) {
	cases := []struct{ in, want string }{
		{"sessions", "/sessions"},
		{"new My chat", "/new My chat"},
		{"use ses_1", "/use ses_1"},
		{"history", "/history"},
		{"export", "/export"},
		{"export /tmp/out.json", "/export /tmp/out.json"},
		{"config", "/config"},
		{"config set model x", "/config set model x"},
		{"status", "/status"},
		{"version", "/version"},
		{"help", "/help"},
		{"quit", "/quit"},
		{"exit", "/exit"},
		{"q", "/quit"},
		{"q!", "/quit"},
		{":SESSIONS", "/sessions"},
		{"/status", "/status"},
		{"  : help ", "/help"},
		{"bogus", "/bogus"},
	}
	for _, tc := range cases {
		u := testUI(80, 24)
		pressKey(u, keyEsc)
		eff := enterColon(t, u, tc.in)
		if tc.in == "history" {
			if eff.kind != effectHistory {
				t.Errorf("colon history => %+v, want effectHistory", eff)
			}
		} else if eff.kind != effectCommand || eff.text != tc.want {
			t.Errorf("colon %q => %+v, want effectCommand %q", tc.in, eff, tc.want)
		}
		if u.colon {
			t.Errorf("colon %q left command input open", tc.in)
		}
	}
	if name, rest := splitColonCommand("::  status  --fast "); name != "status" || rest != "--fast" {
		t.Errorf("splitColonCommand = %q, %q", name, rest)
	}
}

func TestColonCommandHistory(t *testing.T) {
	u := testUI(80, 24)
	pressKey(u, keyEsc)
	_ = enterColon(t, u, "sessions")
	_ = enterColon(t, u, "status")
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	pressKey(u, keyUp)
	if u.cmd.String() != "status" {
		t.Fatalf("colon Up 1 = %q", u.cmd.String())
	}
	pressKey(u, keyUp)
	if u.cmd.String() != "sessions" {
		t.Fatalf("colon Up 2 = %q", u.cmd.String())
	}
	pressKey(u, keyDown)
	if u.cmd.String() != "status" {
		t.Fatalf("colon Down 1 = %q", u.cmd.String())
	}
	pressKey(u, keyDown)
	if u.cmd.String() != "" {
		t.Fatalf("colon Down to draft = %q", u.cmd.String())
	}
	feedText(u, "draft")
	pressKey(u, keyUp)
	if u.cmd.String() != "status" {
		t.Fatalf("colon Up with draft = %q", u.cmd.String())
	}
	pressKey(u, keyDown)
	if u.cmd.String() != "draft" {
		t.Fatalf("colon Down restored = %q", u.cmd.String())
	}
	pressKey(u, keyEsc)
	if u.colon || u.buf.String() != "" || u.mode != modeNormal {
		t.Fatal("Esc after colon history did not restore NORMAL state")
	}
}

func newToolUI() *vimUI {
	u := testUI(80, 24)
	u.tools = []*toolEntry{
		{ID: 1, Name: "read_file", CallID: "c1", Description: "读取 greeting.txt 内容",
			Args:    "{\"path\":\"greeting.txt\",\"description\":\"读取 greeting.txt 内容\"}",
			HasCall: true, HasArgs: true, Result: "hello world", HasResult: true},
		{ID: 2, Name: "list_dir", CallID: "c2", Description: "列出目录",
			Args: "{\"path\":\".\",\"description\":\"列出目录\"}", HasCall: true, HasArgs: true,
			Result: "greeting.txt\nnotes.txt", HasResult: true},
	}
	u.nextToolID = 3
	return u
}

func TestColonToolCommands(t *testing.T) {
	u := newToolUI()
	pressKey(u, keyEsc)
	_ = enterColon(t, u, "tools")
	if !logContains(u, "[1] read_file · 读取 greeting.txt 内容 · 折叠") ||
		!logContains(u, "[2] list_dir · 列出目录 · 折叠") {
		t.Fatalf(":tools listing missing entries: %+v", u.log.blocks)
	}

	_ = enterColon(t, u, "expand 1")
	if !u.tools[0].Expanded || u.tools[1].Expanded {
		t.Fatalf(":expand 1 state = %v,%v", u.tools[0].Expanded, u.tools[1].Expanded)
	}
	_ = enterColon(t, u, "tools")
	if !logContains(u, "[1] read_file · 读取 greeting.txt 内容 · 展开") {
		t.Fatal(":tools did not show expanded state")
	}
	_ = enterColon(t, u, "collapse 1")
	if u.tools[0].Expanded {
		t.Fatal(":collapse 1 did not fold")
	}
	_ = enterColon(t, u, "toggle 1")
	if !u.tools[0].Expanded {
		t.Fatal(":toggle 1 did not expand")
	}
	_ = enterColon(t, u, "expand #2")
	if !u.tools[1].Expanded {
		t.Fatal(":expand #2 did not expand")
	}
	_ = enterColon(t, u, "collapse all")
	if u.tools[0].Expanded || u.tools[1].Expanded {
		t.Fatal(":collapse all did not fold both")
	}
	_ = enterColon(t, u, "expand all")
	if !u.tools[0].Expanded || !u.tools[1].Expanded {
		t.Fatal(":expand all did not expand both")
	}
	_ = enterColon(t, u, "toggle all")
	if u.tools[0].Expanded || u.tools[1].Expanded {
		t.Fatal(":toggle all did not flip both")
	}

	before := len(u.log.blocks)
	_ = enterColon(t, u, "expand 99")
	if len(u.log.blocks) == before || !logContains(u, "error: no tool entry [99]") {
		t.Fatal(":expand 99 did not report an error in the transcript")
	}
	_ = enterColon(t, u, "expand nope")
	if !logContains(u, "error: invalid tool number") {
		t.Fatal(":expand nope did not report a usage error")
	}
	_ = enterColon(t, u, "expand")
	if !logContains(u, "error: usage: :expand <N|all>") {
		t.Fatal(":expand without argument did not report usage")
	}
}

func newTestRepl(t *testing.T, srvURL string) (*repl, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	return &repl{ctx: context.Background(), api: apiclient.New(srvURL, "tok"), out: &out, errOut: io.Discard}, &out
}

func TestColonCommandsExecuteExistingReplCommands(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.config = wire.ConfigResponse{BaseURL: "https://llm.example.test/v1", Model: "model-x", APIKeySet: true}
	st.sessions = []store.Session{{ID: "ses_known", Title: "Known", CreatedAt: "a", UpdatedAt: "b"}}
	st.messages["ses_known"] = []llm.Message{{Role: llm.RoleUser, Content: "old"}}

	r, out := newTestRepl(t, srv.URL)
	u := testUI(80, 24)
	pressKey(u, keyEsc)
	run := func(cmd string) (bool, cliEffect) {
		eff := enterColon(t, u, cmd)
		if eff.kind == effectHistory {
			u.runHistory(r)
			return false, eff
		}
		if eff.kind != effectCommand {
			t.Fatalf(":%s effect = %+v", cmd, eff)
		}
		return u.runCommand(r, eff.text), eff
	}

	run("sessions")
	_ = out
	if !logContains(u, "ses_known") || !logContains(u, "Known") {
		t.Fatal(":sessions did not list the known session")
	}

	run("new Colon chat")
	created := st.sessionList()[0]
	if created.Title != "Colon chat" || r.current != created.ID {
		t.Fatalf(":new did not create/select session: %+v current=%q", created, r.current)
	}
	if !logContains(u, "created session "+created.ID) {
		t.Fatal(":new output missing from transcript")
	}

	run("use ses_known")
	if r.current != "ses_known" || !logContains(u, "current session: ses_known (Known), 1 message(s)") {
		t.Fatalf(":use did not select session: %q", r.current)
	}

	run("history")
	if !logContains(u, "[user] old") {
		t.Fatal(":history did not print the session messages")
	}

	run("config")
	if !logContains(u, "base_url: https://llm.example.test/v1") || !logContains(u, "api_key_set: true") {
		t.Fatal(":config did not show the current config")
	}

	run("status")
	if !logContains(u, "status: ok") {
		t.Fatal(":status did not run")
	}

	run("version")
	if !logContains(u, "host version: 0.1.0-test") {
		t.Fatal(":version did not run")
	}

	run("help")
	if !logContains(u, "NORMAL commands") || !logContains(u, ":expand <N|all>") {
		t.Fatal(":help does not list the NORMAL commands")
	}

	quit, _ := run("quit")
	if !quit {
		t.Fatal(":quit did not request exit")
	}
}

func TestExportSessionDefaultAndExplicitPaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/ses_known/export" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(wire.SessionExport{
			Format: "mote-session-log", Version: 1, ExportedAt: "2026-01-02T03:04:05Z",
			Session: store.Session{ID: "ses_known", Title: "Known"},
		})
	}))
	defer srv.Close()
	r, out := newTestRepl(t, srv.URL)
	r.current = "ses_known"

	if err := r.exportSession(""); err != nil {
		t.Fatal(err)
	}
	defaultPath := filepath.Join(dir, "mote-session-ses_known.json")
	data, err := os.ReadFile(defaultPath)
	if err != nil {
		t.Fatalf("default export file missing: %v", err)
	}
	var got wire.SessionExport
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("export is not valid JSON: %v", err)
	}
	if got.Format != "mote-session-log" || got.Version != 1 || got.Session.ID != "ses_known" || got.Entries == nil {
		t.Fatalf("export content = %+v", got)
	}
	if !strings.Contains(string(data), "\"entries\": []") {
		t.Errorf("empty entries should be [] in JSON: %s", data)
	}
	if !strings.Contains(out.String(), defaultPath) || !strings.Contains(out.String(), "exported session ses_known") {
		t.Fatalf("default export output = %q", out.String())
	}

	// The colon prompt routes :export through the same code path, accepts a
	// quoted path with spaces, and prints the saved path.
	u := testUI(80, 24)
	pressKey(u, keyEsc)
	custom := filepath.Join(dir, "my export file.json")
	eff := enterColon(t, u, "export \""+custom+"\"")
	if eff.kind != effectCommand || eff.text != "/export \""+custom+"\"" {
		t.Fatalf(":export effect = %+v", eff)
	}
	if quit := u.runCommand(r, eff.text); quit {
		t.Fatal(":export must not quit")
	}
	if _, err := os.Stat(custom); err != nil {
		t.Fatalf("explicit export path missing: %v", err)
	}
	if !logContains(u, custom) {
		t.Fatalf("export path not printed in transcript: %+v", u.log.blocks)
	}

	// No current session is a usage error, not a crash.
	r.current = ""
	if err := r.exportSession(""); failure.CodeOf(err) != failure.Usage {
		t.Fatalf("export without session: code=%s err=%v", failure.CodeOf(err), err)
	}

	// Default file names cannot contain path separators from an odd session id.
	if comp := safeExportComponent("../../evil"); strings.ContainsAny(comp, "/\\") || comp == "" {
		t.Fatalf("unsafe export component %q", comp)
	}
}

func TestHelpAndShortcutPanelListNormalCommands(t *testing.T) {
	for _, want := range []string{
		":sessions", ":new [title]", ":use SESSION-ID", ":history", ":export [file]",
		":config", ":status", ":version", ":help", ":quit", ":tools",
		":expand <N|all>", ":collapse <N|all>", ":toggle <N|all>",
	} {
		if !strings.Contains(helpText, want) {
			t.Errorf("/help is missing %q", want)
		}
	}

	u := testUI(80, 24)
	u.handleKey(keyEvent{kind: keyRune, r: '?'})
	whole := strings.Join(u.helpDisplayLines(innerWidth(80)), "\n")
	for _, want := range []string{"快捷键 Shortcuts", "NORMAL 命令", ":sessions", ":expand <N|all>", ":tools", "审批", "docs/cli.md"} {
		if !strings.Contains(whole, want) {
			t.Errorf("full ? help catalog missing %q", want)
		}
	}
	top := stripANSI(u.renderFrame())
	if !strings.Contains(top, "快捷键 Shortcuts") || !strings.Contains(top, "NORMAL 模态") {
		t.Fatalf("? panel top is missing its header or NORMAL section:\n%s", top)
	}
	if !strings.Contains(top, "帮助 1–") || !strings.Contains(top, "滚动") {
		t.Fatalf("? panel footer missing scroll-position hint:\n%s", top)
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'G'})
	bottom := stripANSI(u.renderFrame())
	for _, want := range []string{"NORMAL 命令", ":sessions", ":expand <N|all>", ":tools", "审批", "docs/cli.md"} {
		if !strings.Contains(bottom, want) {
			t.Errorf("? panel bottom missing %q\n%s", want, bottom)
		}
	}
	u.handleKey(keyEvent{kind: keyRune, r: 'q'})
	if u.showHelp {
		t.Fatal("q should close help")
	}
}

func TestColonRenderCursorAndStateAfterCancel(t *testing.T) {
	u := testUI(80, 24)
	feedText(u, "hello")
	pressKey(u, keyEsc)
	u.handleKey(keyEvent{kind: keyRune, r: ':'})
	feedText(u, "status")
	lay := u.layout()
	if got := cursorX(&u.cmd, lay.rows, lay.cursorRow); got != 6 {
		t.Fatalf("colon cursor x = %d, want 6", got)
	}
	raw := u.renderFrame()
	wantCursor := fmt.Sprintf("\x1b[%d;%dH\x1b[?25h", lay.inputStartRow+1, 2+6+1)
	if !strings.Contains(raw, wantCursor) {
		t.Fatalf("colon cursor sequence missing: want %q\n%q", wantCursor, raw[len(raw)-160:])
	}
	plain := stripANSI(raw)
	if !strings.Contains(plain, ": status") {
		t.Errorf("colon text/prefix missing from frame:\n%s", plain)
	}
	pressKey(u, keyEsc)
	plain = stripANSI(u.renderFrame())
	if !strings.Contains(plain, "› CHAT") || strings.Contains(plain, "› COMMAND") {
		t.Errorf("after cancel route should be CHAT:\n%s", plain)
	}
}

func TestNORMALHistoryFoldsToolsAndReusesEntries(t *testing.T) {
	srv, st := newFakeHost(t)
	defer srv.Close()
	st.sessions = []store.Session{
		{ID: "ses_hist", Title: "Hist"},
		{ID: "ses_old", Title: "Old"},
	}
	st.messages["ses_hist"] = []llm.Message{
		{Role: llm.RoleUser, Content: "show tools"},
		{Role: llm.RoleAssistant, Content: "checking", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file", Arguments: "{\"path\":\"a.txt\",\"description\":\"读取 a.txt\"}"}}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: "SECRET-RESULT-CONTENT"},
		{Role: llm.RoleAssistant, Content: "done"},
	}
	st.messages["ses_old"] = []llm.Message{
		{Role: llm.RoleUser, Content: "legacy"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "old1", Name: "old_tool", Arguments: "{\"path\":\"old.txt\"}"}}},
		{Role: llm.RoleTool, ToolCallID: "old1", Content: "OLD-RESULT"},
	}
	r, _ := newTestRepl(t, srv.URL)
	r.current = "ses_hist"
	u := testUI(80, 24)
	pressKey(u, keyEsc)
	eff := enterColon(t, u, "history")
	if eff.kind != effectHistory {
		t.Fatalf(":history effect = %+v", eff)
	}
	u.runHistory(r)
	text := renderedLogText(u, innerWidth(80))
	for _, want := range []string{"[user] show tools", "[assistant]", "checking", "→ [1] read_file · 读取 a.txt", "done"} {
		if !strings.Contains(text, want) {
			t.Errorf(":history transcript missing %q\n%s", want, text)
		}
	}
	if strings.Contains(text, "SECRET-RESULT-CONTENT") || strings.Contains(text, "\"path\"") {
		t.Fatalf(":history leaked folded tool details:\n%s", text)
	}

	// Expansion state and numbering are reused by call id on a second :history.
	_ = enterColon(t, u, "expand 1")
	if !u.tools[0].Expanded {
		t.Fatal("could not expand history tool entry")
	}
	u.runHistory(r)
	if len(u.tools) != 1 || u.tools[0].ID != 1 || !u.tools[0].Expanded {
		t.Fatalf("history re-created entries instead of reusing: %+v", u.tools)
	}
	text = renderedLogText(u, innerWidth(80))
	if !strings.Contains(text, "SECRET-RESULT-CONTENT") {
		t.Fatal("expanded history entry did not show result on re-render")
	}

	// Legacy history without description falls back cleanly and stays folded.
	r.current = "ses_old"
	u2 := testUI(80, 24)
	pressKey(u2, keyEsc)
	u2.runHistory(r)
	text2 := renderedLogText(u2, innerWidth(80))
	if !strings.Contains(text2, "→ [1] old_tool · （无描述）") {
		t.Fatalf("legacy history fallback missing:\n%s", text2)
	}
	if strings.Contains(text2, "OLD-RESULT") || strings.Contains(text2, "\"path\"") {
		t.Fatalf("legacy history leaked folded details:\n%s", text2)
	}
}
