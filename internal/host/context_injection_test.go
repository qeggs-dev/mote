package host

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/contextinject"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
	"github.com/qeggs-dev/mote/internal/workspace"
)

func writeHostContextFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// hostInjectionMessages returns the request-scoped <mote-context> system
// message(s) found in a captured OpenAI request.
func hostInjectionMessages(msgs []map[string]any) []map[string]any {
	var out []map[string]any
	for _, m := range msgs {
		if m["role"] == "system" && strings.Contains(openAIRequestMessageText(m), "<mote-context ") {
			out = append(out, m)
		}
	}
	return out
}

// hostSingleInjection asserts there is exactly one injected context message and
// returns its content. It also checks that the wrapper tags are balanced.
func hostSingleInjection(t *testing.T, msgs []map[string]any) string {
	t.Helper()
	injected := hostInjectionMessages(msgs)
	if len(injected) != 1 {
		t.Fatalf("injected context messages = %d, want exactly 1", len(injected))
	}
	content := openAIRequestMessageText(injected[0])
	if opens, closes := strings.Count(content, "<mote-context "), strings.Count(content, "</mote-context>"); opens == 0 || opens != closes {
		t.Fatalf("wrapper tags are unbalanced (%d open, %d close):\n%s", opens, closes, content)
	}
	return content
}

func hostHasContextKind(text, kind string) bool {
	return strings.Contains(text, `kind="`+kind+`"`)
}

func TestHostContextInjectionPerRequestAndEphemeral(t *testing.T) {
	const (
		prompt    = "CUSTOM_SYSTEM_PROMPT_FOR_CONTEXT"
		apiKey    = "sk-host-secret-0123456789"
		agentRule = "HOST_AGENT_RULE_ALWAYS_GOFMT"
		envSecret = "env-secret-for-context-test-0123456789"
	)
	t.Setenv("MOTE_CONTEXT_INJECTION_TEST_SECRET", envSecret)
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	if mode, _ := a.sandboxStatus(); mode != string(workspace.ModeWorkspace) {
		t.Fatalf("newTestAPI sandbox mode = %q, want workspace", mode)
	}
	writeHostContextFile(t, filepath.Join(workdir, "AGENTS.md"), "## Workspace rule\n"+agentRule+"\n")
	writeHostContextFile(t, filepath.Join(workdir, "note.txt"), "note body for context injection test\n")

	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	var clockMu sync.Mutex
	now := time.Date(2026, 2, 3, 10, 0, 0, 0, loc)
	a.contextClock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		cur := now
		now = now.Add(time.Minute)
		return cur
	}
	observedDiagnostics := 0
	a.contextDiagnostic = func(contextinject.Diagnostic) { observedDiagnostics++ }

	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("provider request JSON: %v", err)
		}
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_ctx_read", "read_file", `{"description":"Read the note for the context test","path":"note.txt"}`, 100, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CONTEXT_FINAL", 120, 6))
		default:
			t.Errorf("unexpected provider call %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()

	systemPrompt := prompt
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: apiKey, SystemPrompt: &systemPrompt,
	}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "context injection"})
	if created.Code != http.StatusOK && created.Code != http.StatusCreated {
		t.Fatalf("create session = %d %s", created.Code, created.Body.String())
	}
	var session wire.SessionResponse
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: "hello context"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "CONTEXT_FINAL" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v", res)
	}

	mu.Lock()
	captured := append([]map[string]any(nil), requests...)
	mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(captured))
	}
	for i, req := range captured {
		msgs := openAIRequestMessages(req)
		if len(msgs) < 3 {
			t.Fatalf("request %d has only %d messages", i, len(msgs))
		}
		if msgs[0]["role"] != "system" || openAIRequestMessageText(msgs[0]) != prompt {
			t.Errorf("request %d system prompt = %q, want the custom prompt verbatim (tool rules must come from injection, not the prompt)", i, openAIRequestMessageText(msgs[0]))
		}
		injected := hostInjectionMessages(msgs)
		if len(injected) != 1 {
			t.Fatalf("request %d injected messages = %d, want 1", i, len(injected))
		}
		if msgs[1]["role"] != "system" || msgs[1]["content"] != injected[0]["content"] {
			t.Errorf("request %d: injection is not the message immediately after the system prompt: %v", i, msgs[1]["role"])
		}
		content := hostSingleInjection(t, msgs)
		for _, kind := range []string{"agent-instructions", "runtime-context", "time-context", "tool-guidance", "memory-guidance"} {
			if !hostHasContextKind(content, kind) {
				t.Errorf("request %d injection missing kind %q:\n%s", i, kind, content)
			}
		}
		if hostHasContextKind(content, "system-reminder") {
			t.Errorf("request %d: workspace mode should not carry a sandbox reminder", i)
		}
		for _, want := range []string{agentRule, "workspace (enforced) at " + workdir, "Never reveal or exfiltrate secrets", "memory_write"} {
			if !strings.Contains(content, want) {
				t.Errorf("request %d injection missing %q:\n%s", i, want, content)
			}
		}
		for _, secret := range []string{apiKey, testToken, envSecret} {
			if strings.Contains(content, secret) {
				t.Errorf("request %d injection leaked secret %q", i, secret)
			}
		}
		if msgs[2]["role"] != "user" || openAIRequestMessageText(msgs[2]) != "hello context" {
			t.Errorf("request %d user message = %v %q, want the exact original user text", i, msgs[2]["role"], openAIRequestMessageText(msgs[2]))
		}
		for j, m := range msgs {
			if j == 1 {
				continue
			}
			if strings.Contains(openAIRequestMessageText(m), "<mote-context") {
				t.Errorf("request %d message %d (%v) carries injection text", i, j, m["role"])
			}
			switch m["role"] {
			case "system", "user", "assistant", "tool":
			default:
				t.Errorf("request %d message %d has invalid role %v", i, j, m["role"])
			}
		}
		wantTime := []string{"10:00:00 +08:00", "10:01:00 +08:00"}[i]
		if !strings.Contains(content, wantTime) {
			t.Errorf("request %d time-context missing %q:\n%s", i, wantTime, content)
		}
	}
	secondInjection := hostSingleInjection(t, openAIRequestMessages(captured[1]))
	if strings.Contains(secondInjection, "10:00:00") {
		t.Errorf("second request repeated the first request's stale time:\n%s", secondInjection)
	}
	rawRequests, _ := json.Marshal(captured)
	for _, secret := range []string{apiKey, testToken, envSecret} {
		if strings.Contains(string(rawRequests), secret) {
			t.Errorf("captured provider request bodies leaked secret %q", secret)
		}
	}

	// The persisted projections must not contain injected context or block text.
	rawMessages, _ := json.Marshal(res.Messages)
	rawEntries, _ := json.Marshal(res.Entries)
	for _, forbidden := range []string{"mote-context", agentRule, "Runtime context", "tool-guidance", "Time context"} {
		if strings.Contains(string(rawMessages), forbidden) {
			t.Errorf("messages projection contains injected content %q: %s", forbidden, rawMessages)
		}
		if strings.Contains(string(rawEntries), forbidden) {
			t.Errorf("session log entries contain injected content %q: %s", forbidden, rawEntries)
		}
	}
	if len(res.Messages) != 4 || len(res.Entries) != 5 {
		t.Fatalf("persisted projection = %d messages / %d entries, want 4/5", len(res.Messages), len(res.Entries))
	}
	var userData sessionlog.UserMessageData
	if err := sessionlog.DecodeData(res.Entries[0], &userData); err != nil || userData.Text != "hello context" {
		t.Fatalf("persisted user message = %+v, %v", userData, err)
	}
	for _, e := range res.Entries {
		if e.Type == sessionlog.TypeSystem {
			t.Fatalf("ephemeral context injection was written to the session log: %+v", e)
		}
	}
	log, err := st.ListLog(context.Background(), session.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 5 {
		t.Fatalf("stored session log length = %d, want 5", len(log))
	}
	for _, e := range log {
		if e.Type == sessionlog.TypeSystem {
			t.Fatalf("stored session log has an injected system entry: %+v", e)
		}
	}
	if observedDiagnostics != 0 {
		t.Fatalf("healthy injectors produced %d diagnostics", observedDiagnostics)
	}
}

func TestHostDefaultPromptMovesToolRulesIntoInjection(t *testing.T) {
	a, _ := newTestAPI(t)
	a.workdir = t.TempDir()
	a.contextClock = func() time.Time { return time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC) }
	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		mu.Unlock()
		writeFakeOpenAIResponse(w, fakeOpenAITextResponse("DEFAULT_PROMPT_FINAL", 10, 2))
	}))
	defer provider.Close()
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "k"}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "default prompt"})
	var session wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &session)
	if w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: "hi"}); w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 1 {
		t.Fatalf("provider requests = %d, want 1", len(requests))
	}
	msgs := openAIRequestMessages(requests[0])
	if len(msgs) < 3 || msgs[0]["role"] != "system" || openAIRequestMessageText(msgs[0]) != defaultSystemPrompt {
		t.Fatalf("default system prompt message = %+v", msgs[0])
	}
	if strings.Contains(defaultSystemPrompt, "async_run") || strings.Contains(defaultSystemPrompt, "Every tool call must include") {
		t.Fatalf("defaultSystemPrompt still hard-codes tool rules: %q", defaultSystemPrompt)
	}
	injection := hostSingleInjection(t, msgs)
	for _, want := range []string{"Every tool call must include", "async_run(tool, arguments)", "wait_task", "memory_write", "read_shell_log"} {
		if !strings.Contains(injection, want) {
			t.Errorf("default-prompt injection missing %q:\n%s", want, injection)
		}
	}
}

func TestHostContextInjectionTracksSandboxStateTransitions(t *testing.T) {
	a, _ := newTestAPI(t)
	workdir := t.TempDir()
	writeHostContextFile(t, filepath.Join(workdir, "AGENTS.md"), "PENDING_AGENT_RULE_MARKER")
	writeHostContextFile(t, filepath.Join(workdir, ".mote", "skills", "demo", "SKILL.md"), "---\nname: demo-skill\ndescription: Demo skill for sandbox context test\n---\nDEMO_BODY_MARKER\n")
	a.workdir = workdir
	a.initSandbox(sandboxStartup{Candidate: workdir})
	a.contextClock = func() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC) }
	if mode, _ := a.sandboxStatus(); mode != string(workspace.ModePending) {
		t.Fatalf("sandbox mode after initSandbox = %q, want pending", mode)
	}

	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		text := map[int]string{1: "PENDING_REPLY", 2: "APPROVED_REPLY", 3: "NONE_REPLY"}[n]
		if text == "" {
			t.Errorf("unexpected provider call %d", n)
			text = "unexpected"
		}
		writeFakeOpenAIResponse(w, fakeOpenAITextResponse(text, 10, 2))
	}))
	defer provider.Close()
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "k"}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "sandbox context"})
	var session wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &session)
	send := func(text, wantReply string) {
		t.Helper()
		w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: text})
		if w.Code != http.StatusOK {
			t.Fatalf("send %q = %d %s", text, w.Code, w.Body.String())
		}
		var res wire.SendMessageResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Content != wantReply {
			t.Fatalf("send %q reply = %q, want %q", text, res.Content, wantReply)
		}
	}
	requestInjection := func(index int) string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(requests) <= index {
			t.Fatalf("provider request %d missing (have %d)", index, len(requests))
		}
		return hostSingleInjection(t, openAIRequestMessages(requests[index]))
	}

	send("first", "PENDING_REPLY")
	pending := requestInjection(0)
	for _, want := range []string{"pending (not approved yet)", "Proposed path: " + workdir, "kind=\"system-reminder\"", "no workspace sandbox has been approved yet"} {
		if !strings.Contains(pending, want) {
			t.Errorf("pending injection missing %q:\n%s", want, pending)
		}
	}
	for _, unwanted := range []string{"PENDING_AGENT_RULE_MARKER", "kind=\"agent-instructions\"", "kind=\"skill-catalog\"", "demo-skill", "workspace (enforced)"} {
		if strings.Contains(pending, unwanted) {
			t.Errorf("pending injection must not contain %q:\n%s", unwanted, pending)
		}
	}

	if err := a.approveWorkspaceSandbox(); err != nil {
		t.Fatalf("approveWorkspaceSandbox: %v", err)
	}
	approvedMode, approvedRoot := a.sandboxStatus()
	if approvedMode != string(workspace.ModeWorkspace) || approvedRoot == "" {
		t.Fatalf("sandbox after approval = %q / %q", approvedMode, approvedRoot)
	}
	send("second", "APPROVED_REPLY")
	approved := requestInjection(1)
	for _, want := range []string{"workspace (enforced) at " + approvedRoot, "PENDING_AGENT_RULE_MARKER", "kind=\"agent-instructions\"", "kind=\"skill-catalog\"", "- demo-skill: Demo skill for sandbox context test"} {
		if !strings.Contains(approved, want) {
			t.Errorf("approved injection missing %q:\n%s", want, approved)
		}
	}
	for _, unwanted := range []string{"kind=\"system-reminder\"", "pending (not approved yet)", "DEMO_BODY_MARKER"} {
		if strings.Contains(approved, unwanted) {
			t.Errorf("approved injection must not contain %q:\n%s", unwanted, approved)
		}
	}

	a.sandboxMu.Lock()
	a.sandboxMode = workspace.ModeNone
	a.workdir = workdir
	a.sandboxNote = ""
	a.sandboxMu.Unlock()
	send("third", "NONE_REPLY")
	none := requestInjection(2)
	for _, want := range []string{"none (NO SANDBOX)", "NO SANDBOX is active", "kind=\"system-reminder\""} {
		if !strings.Contains(none, want) {
			t.Errorf("no-sandbox injection missing %q:\n%s", want, none)
		}
	}
	for _, unwanted := range []string{"PENDING_AGENT_RULE_MARKER", "kind=\"agent-instructions\"", "kind=\"skill-catalog\"", "demo-skill", "workspace (enforced)"} {
		if strings.Contains(none, unwanted) {
			t.Errorf("no-sandbox injection must not contain %q:\n%s", unwanted, none)
		}
	}
}

func TestHostContextInjectionSurvivesCompactionHandshake(t *testing.T) {
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	writeHostContextFile(t, filepath.Join(workdir, "AGENTS.md"), "COMPACT_AGENT_RULE_MARKER")
	writeHostContextFile(t, filepath.Join(workdir, "note.txt"), "compaction context note")
	a.contextClock = func() time.Time { return time.Date(2026, 4, 5, 6, 7, 8, 0, time.UTC) }

	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_compact_ctx_read", "read_file", `{"description":"Read the note before compaction","path":"note.txt"}`, 12000, 10))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("HOST_COMPACTION_BRIEF", 800, 100))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("Got It", 20, 5))
		case 4:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("AFTER_COMPACTION", 50, 10))
		default:
			t.Errorf("unexpected provider call %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()

	systemPrompt := "COMPACT_SYSTEM_PROMPT"
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{
		BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "k", SystemPrompt: &systemPrompt,
		ContextLimitTokens: hostIntPtr(30000), CompactAfterTokens: hostIntPtr(10000), KeepRecentMessages: hostIntPtr(0),
	}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "context compaction"})
	var session wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &session)
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: "compact my context"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "AFTER_COMPACTION" || res.Compactions != 1 || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("result = %+v, want one compaction and a final answer", res)
	}
	mu.Lock()
	captured := append([]map[string]any(nil), requests...)
	mu.Unlock()
	if len(captured) != 4 {
		t.Fatalf("provider requests = %d, want main + summary + ack + main", len(captured))
	}

	first := openAIRequestMessages(captured[0])
	if got := hostSingleInjection(t, first); !strings.Contains(got, "COMPACT_AGENT_RULE_MARKER") {
		t.Fatalf("first main request missing workspace instructions:\n%s", got)
	}
	for _, summaryOrAck := range []int{1, 2} {
		msgs := openAIRequestMessages(captured[summaryOrAck])
		for _, m := range msgs {
			if strings.Contains(openAIRequestMessageText(m), "<mote-context") || strings.Contains(openAIRequestMessageText(m), "COMPACT_AGENT_RULE_MARKER") {
				t.Errorf("compaction helper request %d carried ephemeral context injection: %+v", summaryOrAck, m)
			}
		}
	}
	summaryMsgs := openAIRequestMessages(captured[1])
	if len(summaryMsgs) != 2 || !strings.Contains(openAIRequestMessageText(summaryMsgs[0]), "continuation brief") {
		t.Fatalf("summary request shape = %+v", summaryMsgs)
	}
	ackMsgs := openAIRequestMessages(captured[2])
	if len(ackMsgs) != 2 || openAIRequestMessageText(ackMsgs[0]) != systemPrompt || !strings.Contains(openAIRequestMessageText(ackMsgs[1]), "Got It") {
		t.Fatalf("ack request shape = %+v", ackMsgs)
	}

	post := openAIRequestMessages(captured[3])
	if len(post) != 5 {
		t.Fatalf("post-compaction request has %d messages, want system + injection + 3 handshake messages: %+v", len(post), post)
	}
	if post[0]["role"] != "system" || openAIRequestMessageText(post[0]) != systemPrompt {
		t.Fatalf("post-compaction system prompt = %+v", post[0])
	}
	if post[1]["role"] != "system" || !strings.Contains(openAIRequestMessageText(post[1]), "<mote-context ") {
		t.Fatalf("post-compaction injection is not immediately after the system prompt: %+v", post[1])
	}
	if post[2]["role"] != "user" || !strings.Contains(openAIRequestMessageText(post[2]), "HOST_COMPACTION_BRIEF") || !strings.Contains(openAIRequestMessageText(post[2]), "Got It") {
		t.Fatalf("post-compaction summary user message = %+v", post[2])
	}
	if post[3]["role"] != "assistant" || openAIRequestMessageText(post[3]) != "Got It" {
		t.Fatalf("post-compaction ack = %+v", post[3])
	}
	if post[4]["role"] != "user" || openAIRequestMessageText(post[4]) != sessionlog.CompactionContinueMessage {
		t.Fatalf("post-compaction Continue message = %+v", post[4])
	}
	injection := hostSingleInjection(t, post)
	if !strings.Contains(injection, "COMPACT_AGENT_RULE_MARKER") || !hostHasContextKind(injection, "runtime-context") || !hostHasContextKind(injection, "time-context") {
		t.Fatalf("post-compaction injection lost blocks:\n%s", injection)
	}
	if strings.Count(injection, "kind=\"agent-instructions\"") != 1 || strings.Count(injection, "COMPACT_AGENT_RULE_MARKER") != 1 {
		t.Fatalf("post-compaction injection duplicated the instructions block:\n%s", injection)
	}
	var allPostText strings.Builder
	for _, m := range post {
		allPostText.WriteString(openAIRequestMessageText(m))
		allPostText.WriteByte('\n')
	}
	if got := strings.Count(allPostText.String(), "COMPACT_AGENT_RULE_MARKER"); got != 1 {
		t.Fatalf("workspace rule appears %d times in the post-compaction request, want once", got)
	}
	wantWrappers := strings.Count(injection, "<mote-context ")
	if wantWrappers < 5 {
		t.Fatalf("post-compaction injection has only %d wrappers:\n%s", wantWrappers, injection)
	}
	if got := strings.Count(allPostText.String(), "<mote-context "); got != wantWrappers {
		t.Fatalf("post-compaction request carries %d context wrappers, want exactly the %d in the single injection message:\n%s", got, wantWrappers, allPostText.String())
	}
	if got := strings.Count(allPostText.String(), "</mote-context>"); got != wantWrappers {
		t.Fatalf("post-compaction request carries %d closing tags, want %d", got, wantWrappers)
	}

	if len(res.Entries) != 6 || res.Entries[4].Type != sessionlog.TypeSystem {
		t.Fatalf("entries after compaction = %+v", res.Entries)
	}
	var boundary sessionlog.SystemMessageData
	if err := sessionlog.DecodeData(res.Entries[4], &boundary); err != nil {
		t.Fatal(err)
	}
	if !boundary.Compaction || boundary.Text != "HOST_COMPACTION_BRIEF" || boundary.Ack != "Got It" || boundary.OriginalMessages != 3 || len(boundary.KeptMessages) != 0 {
		t.Fatalf("compaction boundary = %+v", boundary)
	}
	rawEntries, _ := json.Marshal(res.Entries)
	rawMessages, _ := json.Marshal(res.Messages)
	for _, forbidden := range []string{"mote-context", "COMPACT_AGENT_RULE_MARKER"} {
		if strings.Contains(string(rawEntries), forbidden) {
			t.Errorf("session entries contain injected content %q", forbidden)
		}
		if strings.Contains(string(rawMessages), forbidden) {
			t.Errorf("messages projection contains injected content %q", forbidden)
		}
	}
	if len(res.Messages) != 4 || res.Messages[0].Role != "user" || res.Messages[1].Role != "assistant" || res.Messages[2].Role != "user" || res.Messages[2].Content != sessionlog.CompactionContinueMessage || res.Messages[3].Content != "AFTER_COMPACTION" {
		t.Fatalf("persisted compaction projection = %+v", res.Messages)
	}
	log, err := st.ListLog(context.Background(), session.Session.ID)
	if err != nil || len(log) != 6 {
		t.Fatalf("stored log = %d, %v", len(log), err)
	}
}

func TestHostSubagentReceivesSharedContextInjection(t *testing.T) {
	a, st := newTestAPI(t)
	workdir := t.TempDir()
	a.workdir = workdir
	writeHostContextFile(t, filepath.Join(workdir, "AGENTS.md"), "SUBAGENT_SHARED_AGENT_RULE")
	writeHostContextFile(t, filepath.Join(workdir, "child-note.txt"), "child note body")
	a.contextClock = func() time.Time { return time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC) }
	args, _ := json.Marshal(map[string]any{
		"description": "Delegate a context injection inspection",
		"prompt":      "child task for context",
		"name":        "ctx-child",
	})
	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		n := len(requests)
		mu.Unlock()
		switch n {
		case 1:
			writeFakeOpenAIResponse(w, fakeOpenAIToolCallResponse("call_sub_ctx", "subagent", string(args), 30, 5))
		case 2:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("CHILD_CONTEXT_FINAL", 20, 5))
		case 3:
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("PARENT_CONTEXT_FINAL", 25, 5))
		default:
			t.Errorf("unexpected provider call %d", n)
			writeFakeOpenAIResponse(w, fakeOpenAITextResponse("unexpected", 1, 1))
		}
	}))
	defer provider.Close()
	systemPrompt := "SHARED_PROMPT_FOR_SUBAGENT_CONTEXT"
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "k", SystemPrompt: &systemPrompt}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "context subagent"})
	var parent wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &parent)
	w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+parent.Session.ID+"/messages", wire.SendMessageRequest{Text: "parent task for context"})
	if w.Code != http.StatusOK {
		t.Fatalf("send = %d %s", w.Code, w.Body.String())
	}
	var res wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Content != "PARENT_CONTEXT_FINAL" || res.Steps != 2 || res.ToolCalls != 1 || res.Compactions != 0 {
		t.Fatalf("parent result = %+v", res)
	}
	mu.Lock()
	captured := append([]map[string]any(nil), requests...)
	mu.Unlock()
	if len(captured) != 3 {
		t.Fatalf("provider requests = %d, want parent + child + parent", len(captured))
	}
	parentFirst := openAIRequestMessages(captured[0])
	childFirst := openAIRequestMessages(captured[1])
	parentSecond := openAIRequestMessages(captured[2])
	parentInjection := hostSingleInjection(t, parentFirst)
	childInjection := hostSingleInjection(t, childFirst)
	_ = hostSingleInjection(t, parentSecond)
	for _, want := range []string{"SUBAGENT_SHARED_AGENT_RULE", "workspace (enforced) at " + workdir, "async_run", "memory_write"} {
		if !strings.Contains(parentInjection, want) {
			t.Errorf("parent injection missing %q:\n%s", want, parentInjection)
		}
	}
	for _, want := range []string{"SUBAGENT_SHARED_AGENT_RULE", "workspace (enforced) at " + workdir, "kind=\"time-context\"", "description", "read_file"} {
		if !strings.Contains(childInjection, want) {
			t.Errorf("child injection missing %q:\n%s", want, childInjection)
		}
	}
	for _, unwanted := range []string{"async_run", "memory_write", "read_shell_log", "kind=\"memory-guidance\"", "kind=\"system-reminder\""} {
		if strings.Contains(childInjection, unwanted) {
			t.Errorf("file-tools-only child injection must not contain %q:\n%s", unwanted, childInjection)
		}
	}
	childPrompt := openAIRequestMessageText(childFirst[0])
	if childPrompt != systemPrompt+"\n\n"+subagentRolePrompt {
		t.Fatalf("child system prompt = %q", childPrompt)
	}
	if len(childFirst) != 3 || childFirst[2]["role"] != "user" || openAIRequestMessageText(childFirst[2]) != "child task for context" {
		t.Fatalf("child first request = %+v, want system + injection + own user prompt", childFirst)
	}
	if strings.Contains(openAIRequestMessageText(childFirst[2]), "parent task for context") {
		t.Fatal("child user message contains parent text")
	}
	if len(parentFirst) != 3 || parentFirst[2]["role"] != "user" || openAIRequestMessageText(parentFirst[2]) != "parent task for context" {
		t.Fatalf("parent first request = %+v", parentFirst)
	}
	if strings.Contains(strings.Join([]string{parentInjection, childInjection}, ""), "parent task for context") {
		t.Fatal("user text leaked into context injection")
	}

	sessions, err := st.ListSessions(context.Background())
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	var childID string
	for _, s := range sessions {
		if s.ID != parent.Session.ID {
			childID = s.ID
		}
	}
	if childID == "" {
		t.Fatal("child session not found")
	}
	childLog, err := st.ListLog(context.Background(), childID)
	if err != nil || len(childLog) != 2 || childLog[0].Type != sessionlog.TypeUser || childLog[1].Type != sessionlog.TypeAssistant {
		t.Fatalf("child log = %+v, %v; want user + assistant only", childLog, err)
	}
	rawChildLog, _ := json.Marshal(childLog)
	if strings.Contains(string(rawChildLog), "mote-context") || strings.Contains(string(rawChildLog), "SUBAGENT_SHARED_AGENT_RULE") {
		t.Fatalf("child log persisted injected context: %s", rawChildLog)
	}
}

func TestHostContextProviderExtensionRegistration(t *testing.T) {
	a, _ := newTestAPI(t)
	a.workdir = t.TempDir()
	a.contextClock = func() time.Time { return time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC) }
	if err := a.contextRegistry.Register(contextinject.ProviderFunc{
		ProviderID: "team-hook",
		Func: func(context.Context, contextinject.Env) ([]contextinject.Block, error) {
			return []contextinject.Block{{Kind: "team-hook", Source: "team:test", Title: "Team hook", Text: "TEAM_HOOK_INJECTION", Priority: 5}}, nil
		},
	}); err != nil {
		t.Fatalf("Register custom provider: %v", err)
	}
	var mu sync.Mutex
	var requests []map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		mu.Lock()
		requests = append(requests, decoded)
		mu.Unlock()
		writeFakeOpenAIResponse(w, fakeOpenAITextResponse("OK", 10, 2))
	}))
	defer provider.Close()
	h := a.Handler()
	if w := jsonCall(t, h, http.MethodPut, "/api/v1/config", wire.ConfigUpdateRequest{BaseURL: provider.URL + "/v1", Model: "fake-model", APIKey: "k"}); w.Code != http.StatusOK {
		t.Fatalf("config = %d %s", w.Code, w.Body.String())
	}
	created := jsonCall(t, h, http.MethodPost, "/api/v1/sessions", wire.CreateSessionRequest{Title: "context extension"})
	var session wire.SessionResponse
	_ = json.Unmarshal(created.Body.Bytes(), &session)
	send := func(text string) {
		t.Helper()
		if w := jsonCall(t, h, http.MethodPost, "/api/v1/sessions/"+session.Session.ID+"/messages", wire.SendMessageRequest{Text: text}); w.Code != http.StatusOK {
			t.Fatalf("send %q = %d %s", text, w.Code, w.Body.String())
		}
	}
	lastRequest := func() map[string]any {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(requests) == 0 {
			t.Fatal("no provider request captured")
		}
		return requests[len(requests)-1]
	}
	send("one")
	first := hostSingleInjection(t, openAIRequestMessages(lastRequest()))
	if !strings.Contains(first, "TEAM_HOOK_INJECTION") || !hostHasContextKind(first, "team-hook") {
		t.Fatalf("registered custom provider did not reach the provider request:\n%s", first)
	}
	if !a.contextRegistry.Unregister("team-hook") {
		t.Fatal("Unregister(team-hook) = false")
	}
	send("two")
	second := hostSingleInjection(t, openAIRequestMessages(lastRequest()))
	if strings.Contains(second, "TEAM_HOOK_INJECTION") || hostHasContextKind(second, "team-hook") {
		t.Fatalf("unregistered provider still appears in the next request:\n%s", second)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(requests))
	}
}
