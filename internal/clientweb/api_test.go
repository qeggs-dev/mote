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
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

var writeCases = []struct {
	name, method, target, body string
}{
	{"create session", http.MethodPost, "/api/ui/sessions", `{"title":"x"}`},
	{"send message", http.MethodPost, "/api/ui/sessions/sess-a/messages", `{"text":"hi"}`},
	{"update config", http.MethodPut, "/api/ui/config", `{"base_url":"https://a.example.test","model":"m"}`},
}

func TestAPIAuthAndCSRF(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "已有会话", llm.Message{Role: llm.RoleUser, Content: "你好"})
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
		llm.Message{Role: llm.RoleUser, Content: "看看文件"},
		llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"notes.txt"}`}}},
		llm.Message{Role: llm.RoleTool, Name: "read_file", ToolCallID: "call-1", Content: "第一行\n第二行"},
		llm.Message{Role: llm.RoleAssistant, Content: "完成"},
		llm.Message{Role: llm.RoleAssistant, Content: `<img src=x onerror="alert(1)">`},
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
		st.SchemaVersion != 2 || st.WebVersion != version.App {
		t.Errorf("status payload = %+v", st)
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
	if len(rawCfg) != 3 {
		t.Errorf("GET config fields = %v, want exactly base_url/model/api_key_set", rawCfg)
	}
	for _, k := range []string{"base_url", "model", "api_key_set"} {
		if _, ok := rawCfg[k]; !ok {
			t.Errorf("GET config missing %q", k)
		}
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.BaseURL != "https://llm.example.test/v1" || cfg.Model != "test-model" || !cfg.APIKeySet {
		t.Errorf("GET config = %+v", cfg)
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
	if listed.Messages[1].Role != llm.RoleAssistant || len(listed.Messages[1].ToolCalls) != 1 {
		t.Errorf("assistant tool call not passed through: %+v", listed.Messages[1])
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

	// --- Send message ------------------------------------------------------
	id := created.Session.ID
	w = c.write(http.MethodPost, "/api/ui/sessions/"+id+"/messages", `{"text":"你好"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST message = %d: %s", w.Code, w.Body.String())
	}
	var sent wire.SendMessageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Content != "回声：你好" || len(sent.Messages) != 2 {
		t.Errorf("send response = %+v", sent)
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
