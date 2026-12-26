package clientweb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

var writeCases = []struct {
	name, method, target, body string
}{
	{"create session", http.MethodPost, "/api/ui/sessions", `{"title":"x"}`},
	{"send message", http.MethodPost, "/api/ui/sessions/sess-a/messages", `{"text":"hi"}`},
	{"steer message", http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"steer"}`},
	{"update config", http.MethodPut, "/api/ui/config", `{"base_url":"https://a.example.test","model":"m"}`},
	{"update password", http.MethodPut, "/api/ui/security/password", `{"current_password":"","new_password":"secret"}`},
	{"lock host", http.MethodPost, "/api/ui/lock", `{}`},
	{"unlock host", http.MethodPost, "/api/ui/unlock", `{"password":"secret"}`},
}

func TestAPIAuthAndCSRF(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "已有会话",
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "你好"}),
	)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	anon := &webClient{t: t, h: h}
	before := host.eventCount()

	// Reads without the browser cookie are JSON 401s and never call the Host.
	for _, target := range []string{
		"/api/ui/status", "/api/ui/config", "/api/ui/sessions",
		"/api/ui/sessions/sess-a/messages", "/api/ui/nope",
	} {
		w := anon.get(target)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous GET %s = %d, want 401", target, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("anonymous GET %s content-type = %q", target, ct)
		}
		if code := responseErrorCode(t, w); code != string(failure.Unauthorized) {
			t.Errorf("anonymous GET %s error.code = %q", target, code)
		}
		requireNoHostSecret(t, "anonymous GET "+target, w.Body.String())
	}
	// Writes without the browser cookie are rejected before any Host call, even
	// if they carry the custom header and same-origin metadata.
	for _, tc := range writeCases {
		w := anon.write(tc.method, tc.target, tc.body)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("anonymous %s = %d, want 401", tc.name, w.Code)
		}
		if code := responseErrorCode(t, w); code != string(failure.Unauthorized) {
			t.Errorf("anonymous %s error.code = %q", tc.name, code)
		}
	}
	if got := host.eventCount(); got != before {
		t.Fatalf("unauthenticated browser requests reached the Host: events %d -> %d", before, got)
	}

	c := newWebClient(t, h)
	// The custom write header is mandatory even with the cookie and same-origin
	// Origin/Sec-Fetch-Site headers.
	for _, tc := range writeCases {
		w := c.do(tc.method, tc.target, tc.body, map[string]string{
			"Origin": "http://example.com", "Sec-Fetch-Site": "same-origin",
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("%s without X-Mote-Web = %d, want 403", tc.name, w.Code)
		}
		if code := responseErrorCode(t, w); code != string(codeForbidden) {
			t.Errorf("%s missing header error.code = %q", tc.name, code)
		}
	}
	// A present Origin must be same-origin (scheme, host and port).
	for _, origin := range []string{"http://evil.example", "null", "https://example.com", "http://example.com:8080", "not a url"} {
		w := c.do(http.MethodPost, "/api/ui/sessions", `{"title":"x"}`, map[string]string{
			"X-Mote-Web": "1", "Origin": origin,
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("Origin %q = %d, want 403", origin, w.Code)
		}
		if code := responseErrorCode(t, w); code != string(codeForbidden) {
			t.Errorf("Origin %q error.code = %q", origin, code)
		}
	}
	// Browser fetch metadata marked cross-site / same-site is rejected.
	for _, site := range []string{"cross-site", "same-site"} {
		w := c.do(http.MethodPost, "/api/ui/sessions", `{"title":"x"}`, map[string]string{
			"X-Mote-Web": "1", "Sec-Fetch-Site": site,
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("Sec-Fetch-Site %q = %d, want 403", site, w.Code)
		}
	}
	if got := host.eventCount(); got != before {
		t.Fatalf("rejected CSRF writes reached the Host: events %d -> %d", before, got)
	}

	// Accepted shapes: bare custom header, same-origin Origin, same-origin fetch
	// metadata. Each accepted write reaches the Host exactly once.
	allowed := []struct {
		body    string
		headers map[string]string
	}{
		{`{"title":"bare header"}`, map[string]string{"X-Mote-Web": "1"}},
		{`{"title":"origin"}`, map[string]string{"X-Mote-Web": "1", "Origin": "http://example.com"}},
		{`{"title":"fetch metadata"}`, map[string]string{"X-Mote-Web": "1", "Sec-Fetch-Site": "same-origin"}},
	}
	for i, tc := range allowed {
		w := c.do(http.MethodPost, "/api/ui/sessions", tc.body, tc.headers)
		if w.Code != http.StatusCreated {
			t.Errorf("allowed write #%d = %d: %s", i, w.Code, w.Body.String())
		}
	}
	if got := host.eventCount(); got != before+len(allowed) {
		t.Errorf("Host events after allowed writes = %d, want %d", got, before+len(allowed))
	}
}

func TestBrowserAPIFlow(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "已有会话",
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "看看文件"}),
		testLogEntry(2, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{
			Content:      "我来读一下。",
			Reasoning:    "先看看 notes.txt\n再回答",
			ToolCalls:    []llm.ToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"notes.txt"}`}},
			FinishReason: "tool_calls",
		}),
		testLogEntry(3, sessionlog.TypeToolCall, sessionlog.ToolCallData{CallID: "call-1", Name: "read_file", Arguments: `{"path":"notes.txt"}`}),
		testLogEntry(4, sessionlog.TypeToolResult, sessionlog.ToolResultData{CallID: "call-1", Name: "read_file", Content: "第一行\n第二行"}),
		testLogEntry(5, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "完成"}),
		testLogEntry(6, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: `<img src=x onerror="alert(1)">`}),
	)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// --- Host status -------------------------------------------------------
	w := c.get("/api/ui/status")
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", w.Code, w.Body.String())
	}
	var st statusAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	if st.Status != "ok" || st.PID != fakeHostPID || st.StartedAt != "2026-01-02T03:04:05Z" ||
		st.Version != fakeHostVer || st.Protocol != version.Current.String() ||
		st.SchemaVersion != 2 || st.WebVersion != version.App || st.Locked {
		t.Errorf("status payload = %+v", st)
	}
	if _, ok := rawStatusField(t, w, "locked"); !ok {
		t.Error("status payload must include the locked boolean")
	}
	requireNoHostSecret(t, "GET status", w.Body.String())

	// --- Redacted config read ---------------------------------------------
	w = c.get("/api/ui/config")
	if w.Code != http.StatusOK {
		t.Fatalf("GET config = %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), fakeAPIKey) {
		t.Fatal("GET config leaked the stored API key")
	}
	var rawCfg map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &rawCfg); err != nil {
		t.Fatal(err)
	}
	// The multi-provider contract adds the redacted providers list and the
	// active provider id to the 13 legacy fields (see wire.ConfigResponse).
	if len(rawCfg) != 15 {
		t.Errorf("GET config fields = %v, want the 13 legacy fields plus providers and active_provider_id", rawCfg)
	}
	for _, k := range []string{"base_url", "model", "api_key_set", "protocol", "reasoning_effort", "system_prompt", "context_limit_tokens", "compact_after_tokens", "keep_recent_messages", "send_reasoning", "streaming", "password_set", "cli_language", "providers", "active_provider_id"} {
		if _, ok := rawCfg[k]; !ok {
			t.Errorf("GET config missing %q", k)
		}
	}
	if _, ok := rawCfg["api_key"]; ok {
		t.Error("GET config must never expose an api_key field")
	}
	if _, ok := rawCfg["password"]; ok {
		t.Error("GET config must never expose a password field")
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.BaseURL != "https://llm.example.test/v1" || cfg.Model != "test-model" || !cfg.APIKeySet {
		t.Errorf("GET config = %+v", cfg)
	}
	if cfg.ContextLimitTokens != 128000 || cfg.CompactAfterTokens != 96000 || cfg.KeepRecentMessages != 100 || cfg.SendReasoning {
		t.Errorf("GET config context defaults = %+v, want 128000/96000/100/false", cfg)
	}
	if cfg.ActiveProviderID != "default" || len(cfg.Providers) != 1 || !cfg.Providers[0].Active || !cfg.Providers[0].APIKeySet {
		t.Errorf("GET config provider mirror = active=%q providers=%+v", cfg.ActiveProviderID, cfg.Providers)
	}
	if strings.Contains(w.Body.String(), `"api_key"`) {
		t.Error("GET config providers must never expose an api_key field")
	}

	// --- Sessions and messages --------------------------------------------
	w = c.get("/api/ui/sessions")
	if w.Code != http.StatusOK {
		t.Fatalf("GET sessions = %d: %s", w.Code, w.Body.String())
	}
	var sessions sessionsAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions.Sessions) != 1 || sessions.Sessions[0].ID != "sess-a" || sessions.Sessions[0].Title != "已有会话" {
		t.Errorf("sessions = %+v", sessions.Sessions)
	}

	w = c.get("/api/ui/sessions/sess-a/messages")
	if w.Code != http.StatusOK {
		t.Fatalf("GET messages = %d: %s", w.Code, w.Body.String())
	}
	var listed wire.MessageListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Session.ID != "sess-a" || len(listed.Messages) != 5 {
		t.Fatalf("messages payload = %+v", listed)
	}
	if len(listed.Entries) != 6 {
		t.Fatalf("entries payload = %+v", listed.Entries)
	}
	for i, e := range listed.Entries {
		if e.Seq != int64(i+1) {
			t.Errorf("entries[%d].Seq = %d, want %d (ascending)", i, e.Seq, i+1)
		}
	}
	var assistantLog sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(listed.Entries[1], &assistantLog); err != nil {
		t.Fatal(err)
	}
	if assistantLog.Reasoning != "先看看 notes.txt\n再回答" || assistantLog.Content != "我来读一下。" {
		t.Errorf("assistant log entry = %+v", assistantLog)
	}
	if listed.Entries[2].Type != sessionlog.TypeToolCall || listed.Entries[3].Type != sessionlog.TypeToolResult {
		t.Errorf("tool log order = %s, %s; want tool/call then tool/result", listed.Entries[2].Type, listed.Entries[3].Type)
	}
	var listedCall sessionlog.ToolCallData
	if err := sessionlog.DecodeData(listed.Entries[2], &listedCall); err != nil {
		t.Fatal(err)
	}
	var listedResult sessionlog.ToolResultData
	if err := sessionlog.DecodeData(listed.Entries[3], &listedResult); err != nil {
		t.Fatal(err)
	}
	if listedCall.CallID != "call-1" || listedCall.Name != "read_file" || listedCall.Arguments != `{"path":"notes.txt"}` ||
		listedResult.CallID != "call-1" || listedResult.Content != "第一行\n第二行" {
		t.Errorf("tool log pair = %+v / %+v", listedCall, listedResult)
	}
	if listed.Messages[1].Role != llm.RoleAssistant || len(listed.Messages[1].ToolCalls) != 1 {
		t.Errorf("assistant tool call not passed through: %+v", listed.Messages[1])
	}
	if listed.Messages[1].Reasoning != "" {
		t.Error("model-visible messages must not carry reasoning; it belongs to entries only")
	}
	if tc := listed.Messages[1].ToolCalls[0]; tc.Name != "read_file" || tc.Arguments != `{"path":"notes.txt"}` || tc.ID != "call-1" {
		t.Errorf("tool call = %+v", tc)
	}
	if listed.Messages[2].Role != llm.RoleTool || listed.Messages[2].Name != "read_file" || listed.Messages[2].ToolCallID != "call-1" {
		t.Errorf("tool result = %+v", listed.Messages[2])
	}
	if strings.Contains(w.Body.String(), "<img") {
		t.Error("message payload should be JSON-escaped data, not raw HTML markup")
	}
	requireNoHostSecret(t, "GET messages", w.Body.String())

	// --- Create session ----------------------------------------------------
	before := host.eventCount()
	w = c.write(http.MethodPost, "/api/ui/sessions", `{"title":"新会话"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST session = %d: %s", w.Code, w.Body.String())
	}
	var created sessionAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Session.ID == "" || created.Session.Title != "新会话" {
		t.Errorf("created session = %+v", created.Session)
	}
	ev := host.lastEvent()
	if ev.Method != http.MethodPost || ev.Path != "/api/v1/sessions" ||
		ev.Auth != "Bearer "+hostSecret || ev.Proto != version.Current.String() ||
		!strings.Contains(ev.Body, "新会话") {
		t.Errorf("create session Host request = %+v", ev)
	}
	if host.eventCount() != before+1 {
		t.Errorf("create session Host event count = %d, want %d", host.eventCount(), before+1)
	}

	// A brand-new session has no log yet: entries are an empty array, not null,
	// and the page must be able to show its empty state without panicking.
	id := created.Session.ID
	w = c.get("/api/ui/sessions/" + id + "/messages")
	if w.Code != http.StatusOK {
		t.Fatalf("GET empty messages = %d: %s", w.Code, w.Body.String())
	}
	var emptyLog wire.MessageListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &emptyLog); err != nil {
		t.Fatal(err)
	}
	if emptyLog.Entries == nil || len(emptyLog.Entries) != 0 || emptyLog.Messages == nil || len(emptyLog.Messages) != 0 {
		t.Errorf("empty session log = entries %#v messages %#v, want empty arrays", emptyLog.Entries, emptyLog.Messages)
	}

	// --- Send message ------------------------------------------------------
	w = c.write(http.MethodPost, "/api/ui/sessions/"+id+"/messages", `{"text":"你好"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST message = %d: %s", w.Code, w.Body.String())
	}
	var sent wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Content != "回声：你好" || len(sent.Messages) != 2 || len(sent.Entries) != 2 {
		t.Errorf("send response = %+v", sent)
	}
	if sent.Entries[0].Type != sessionlog.TypeUser || sent.Entries[0].Seq != 1 ||
		sent.Entries[1].Type != sessionlog.TypeAssistant || sent.Entries[1].Seq != 2 {
		t.Errorf("send response entries = %+v", sent.Entries)
	}
	var sentReply sessionlog.AssistantMessageData
	if err := sessionlog.DecodeData(sent.Entries[1], &sentReply); err != nil || sentReply.Content != "回声：你好" {
		t.Errorf("send response reply entry = %+v (err=%v)", sentReply, err)
	}
	if sent.Messages[0].Role != llm.RoleUser || sent.Messages[0].Content != "你好" {
		t.Errorf("send history = %+v", sent.Messages)
	}
	ev = host.lastEvent()
	if ev.Method != http.MethodPost || ev.Path != "/api/v1/sessions/"+id+"/messages" ||
		ev.Auth != "Bearer "+hostSecret || ev.Proto != version.Current.String() ||
		!strings.Contains(ev.Body, `"text":"你好"`) {
		t.Errorf("send Host request = %+v", ev)
	}
	requireNoHostSecret(t, "POST message", w.Body.String())

	// The complete log is also what a later GET returns for the same session.
	w = c.get("/api/ui/sessions/" + id + "/messages")
	if w.Code != http.StatusOK {
		t.Fatalf("GET messages after send = %d: %s", w.Code, w.Body.String())
	}
	var afterSend wire.MessageListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &afterSend); err != nil {
		t.Fatal(err)
	}
	if len(afterSend.Entries) != 2 || afterSend.Entries[1].Type != sessionlog.TypeAssistant {
		t.Errorf("GET messages entries after send = %+v", afterSend.Entries)
	}

	// Empty text is rejected locally; the Host is not called.
	before = host.eventCount()
	w = c.write(http.MethodPost, "/api/ui/sessions/"+id+"/messages", `{"text":"   "}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("empty text = %d %s", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Error("empty message text should not reach the Host")
	}

	// Host errors are relayed with their failure code and HTTP status.
	for _, tc := range []struct {
		method, target, body string
		wantStatus           int
	}{
		{http.MethodGet, "/api/ui/sessions/does-not-exist/messages", "", http.StatusNotFound},
		{http.MethodPost, "/api/ui/sessions/does-not-exist/messages", `{"text":"hi"}`, http.StatusNotFound},
	} {
		var wr *httptest.ResponseRecorder
		if tc.method == http.MethodGet {
			wr = c.get(tc.target)
		} else {
			wr = c.write(tc.method, tc.target, tc.body)
		}
		if wr.Code != tc.wantStatus || responseErrorCode(t, wr) != string(failure.NotFound) {
			t.Errorf("%s %s = %d %s", tc.method, tc.target, wr.Code, wr.Body.String())
		}
	}

	// --- Update config -----------------------------------------------------
	// Empty api_key keeps the stored key; the response stays redacted.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config = %d: %s", w.Code, w.Body.String())
	}
	var updated wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.BaseURL != "https://next.example.test/v1" || updated.Model != "next-model" || !updated.APIKeySet {
		t.Errorf("updated config = %+v", updated)
	}
	if strings.Contains(w.Body.String(), fakeAPIKey) || strings.Contains(w.Body.String(), `"api_key"`) {
		t.Error("PUT config response leaked key material")
	}
	_, _, keyNow := host.configSnapshot()
	if keyNow != fakeAPIKey {
		t.Errorf("empty api_key should keep the stored key, got %q", keyNow)
	}

	// A new api_key reaches the Host (never echoed back) and flips state on.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":"`+newAPIKey+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config with key = %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), newAPIKey) || strings.Contains(w.Body.String(), fakeAPIKey) {
		t.Fatal("PUT config response leaked an API key")
	}
	var updated2 wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &updated2)
	if !updated2.APIKeySet {
		t.Error("api_key_set should be true after setting a key")
	}
	_, _, keyNow = host.configSnapshot()
	if keyNow != newAPIKey {
		t.Errorf("stored Host key = %q, want new key", keyNow)
	}
	ev = host.lastEvent()
	if ev.Method != http.MethodPut || ev.Path != "/api/v1/config" || ev.Auth != "Bearer "+hostSecret ||
		!strings.Contains(ev.Body, `"api_key":"`+newAPIKey+`"`) {
		t.Errorf("update config Host request = %+v", ev)
	}

	// GET config reflects the update and still never contains a key.
	w = c.get("/api/ui/config")
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.BaseURL != "https://next.example.test/v1" || cfg.Model != "next-model" || !cfg.APIKeySet {
		t.Errorf("GET config after update = %+v", cfg)
	}
	if strings.Contains(w.Body.String(), newAPIKey) {
		t.Fatal("GET config after update leaked the key")
	}

	// Phase 8 settings: protocol, reasoning effort and system prompt travel to
	// the Host and come back on the redacted config response.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":"","protocol":"gemini","reasoning_effort":"high","system_prompt":"Be terse."}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config phase 8 fields = %d: %s", w.Code, w.Body.String())
	}
	var updated3 wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &updated3)
	if updated3.Protocol != "gemini" || updated3.ReasoningEffort != "high" || updated3.SystemPrompt != "Be terse." {
		t.Errorf("updated phase 8 config = %+v", updated3)
	}
	protocolNow, effortNow, promptNow, _ := host.configRuntimeSnapshot()
	if protocolNow != "gemini" || effortNow != "high" || promptNow != "Be terse." {
		t.Errorf("Host phase 8 config = %q/%q/%q", protocolNow, effortNow, promptNow)
	}
	ev = host.lastEvent()
	for _, want := range []string{`"protocol":"gemini"`, `"reasoning_effort":"high"`, `"system_prompt":"Be terse."`} {
		if ev.Method != http.MethodPut || ev.Path != "/api/v1/config" || !strings.Contains(ev.Body, want) {
			t.Errorf("phase 8 config Host request missing %s: %+v", want, ev)
		}
	}

	// Omitting the optional phase 8 fields (older clients) must preserve them.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config preserve phase 8 fields = %d: %s", w.Code, w.Body.String())
	}
	protocolNow, effortNow, promptNow, _ = host.configRuntimeSnapshot()
	if protocolNow != "gemini" || effortNow != "high" || promptNow != "Be terse." {
		t.Errorf("omitted phase 8 fields were not preserved: %q/%q/%q", protocolNow, effortNow, promptNow)
	}

	// Explicit empty reasoning_effort/system_prompt clear the stored values.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":"","protocol":"anthropic","reasoning_effort":"","system_prompt":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config clear phase 8 fields = %d: %s", w.Code, w.Body.String())
	}
	var cleared wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cleared)
	if cleared.Protocol != "anthropic" || cleared.ReasoningEffort != "" || cleared.SystemPrompt != "" {
		t.Errorf("cleared phase 8 config = %+v", cleared)
	}
	protocolNow, effortNow, promptNow, _ = host.configRuntimeSnapshot()
	if protocolNow != "anthropic" || effortNow != "" || promptNow != "" {
		t.Errorf("Host cleared phase 8 config = %q/%q/%q", protocolNow, effortNow, promptNow)
	}

	// Per-model context settings and send_reasoning pass through the browser API.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":"","context_limit_tokens":200000,"compact_after_tokens":150000,"keep_recent_messages":50,"send_reasoning":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT context settings = %d: %s", w.Code, w.Body.String())
	}
	var ctxCfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &ctxCfg)
	if ctxCfg.ContextLimitTokens != 200000 || ctxCfg.CompactAfterTokens != 150000 || ctxCfg.KeepRecentMessages != 50 || !ctxCfg.SendReasoning {
		t.Errorf("updated context config = %+v", ctxCfg)
	}
	ev = host.lastEvent()
	for _, want := range []string{`"context_limit_tokens":200000`, `"compact_after_tokens":150000`, `"keep_recent_messages":50`, `"send_reasoning":true`} {
		if ev.Method != http.MethodPut || ev.Path != "/api/v1/config" || !strings.Contains(ev.Body, want) {
			t.Errorf("context settings Host request missing %s: %+v", want, ev)
		}
	}
	// A different model starts with its own built-in defaults and does not
	// inherit next-model's context values.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"other-model","api_key":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT other model = %d: %s", w.Code, w.Body.String())
	}
	var otherCfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &otherCfg)
	if otherCfg.ContextLimitTokens != 128000 || otherCfg.CompactAfterTokens != 96000 || otherCfg.KeepRecentMessages != 100 || otherCfg.SendReasoning {
		t.Errorf("other-model defaults = %+v", otherCfg)
	}
	// Switching back without context fields preserves next-model's saved values.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"https://next.example.test/v1","model":"next-model","api_key":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT back next model = %d: %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ctxCfg)
	if ctxCfg.ContextLimitTokens != 200000 || ctxCfg.CompactAfterTokens != 150000 || ctxCfg.KeepRecentMessages != 50 || !ctxCfg.SendReasoning {
		t.Errorf("next-model context was not preserved: %+v", ctxCfg)
	}

	// Invalid config is rejected by the Host and relayed as 400 BAD_REQUEST.
	w = c.write(http.MethodPut, "/api/ui/config", `{"base_url":"","model":""}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("invalid config = %d %s", w.Code, w.Body.String())
	}

	// --- Routing and error shapes ------------------------------------------
	w = c.get("/api/ui/nope")
	if w.Code != http.StatusNotFound || responseErrorCode(t, w) != string(failure.NotFound) {
		t.Errorf("unknown API route = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodDelete, "/api/ui/sessions", "", map[string]string{"X-Mote-Web": "1", "Origin": "http://example.com"})
	if w.Code != http.StatusMethodNotAllowed || responseErrorCode(t, w) != string(failure.MethodNotAllowed) {
		t.Errorf("DELETE sessions = %d %s", w.Code, w.Body.String())
	}
	if allow := w.Header().Get("Allow"); allow != "GET, POST" {
		t.Errorf("DELETE sessions Allow = %q", allow)
	}
	w = c.do(http.MethodDelete, "/api/ui/config", "", map[string]string{"X-Mote-Web": "1", "Origin": "http://example.com"})
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE config = %d", w.Code)
	}
	w = c.get("/api/ui/sessions/sess-a/messages/extra")
	if w.Code != http.StatusNotFound {
		t.Errorf("malformed session path = %d", w.Code)
	}
	before = host.eventCount()
	w = c.write(http.MethodPost, "/api/ui/sessions", `{"title":`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("malformed JSON = %d %s", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Error("malformed JSON should not reach the Host")
	}

	// Host errors are redacted before they reach the browser.
	host.failRoute("GET", "/api/v1/sessions/sess-a/messages", failure.New(failure.Internal, "boom "+hostSecret))
	w = c.get("/api/ui/sessions/sess-a/messages")
	if w.Code != http.StatusBadGateway {
		t.Errorf("Host error status = %d, want 502", w.Code)
	}
	if responseErrorCode(t, w) != string(failure.Internal) {
		t.Errorf("Host error code = %q", responseErrorCode(t, w))
	}
	if strings.Contains(w.Body.String(), hostSecret) || !strings.Contains(w.Body.String(), "[redacted]") {
		t.Errorf("Host error was not redacted: %s", w.Body.String())
	}

	// Every request the fake Host saw carried its bearer token and protocol.
	for i, e := range host.eventsSnapshot() {
		if e.Auth != "Bearer "+hostSecret {
			t.Errorf("Host event %d %s %s auth = %q", i, e.Method, e.Path, e.Auth)
		}
		if e.Proto != version.Current.String() {
			t.Errorf("Host event %d %s %s protocol = %q", i, e.Method, e.Path, e.Proto)
		}
	}
}
