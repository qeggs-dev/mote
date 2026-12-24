package clientweb

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

func rawStatusField(t *testing.T, w *httptest.ResponseRecorder, key string) (json.RawMessage, bool) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("response is not a JSON object: %v", err)
	}
	v, ok := raw[key]
	return v, ok
}

func TestRuntimeAPISteerRouteAndErrorMapping(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Session A",
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "hello"}),
		// a trailing slash is not a valid action
	)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// No active turn yet: the Host CONFLICT code maps to HTTP 409.
	w := c.write(http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"steer me"}`)
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("steer without active turn = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}
	if ev := host.lastEvent(); ev.Method != http.MethodPost || ev.Path != "/api/v1/sessions/sess-a/steer" || !strings.Contains(ev.Body, `"text":"steer me"`) {
		t.Errorf("conflict steer Host request = %+v", ev)
	}

	// An active turn accepts the interjection with 202 and trims the text.
	host.setActiveTurn("sess-a", true)
	w = c.write(http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"  steer me  "}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("steer = %d %s, want 202", w.Code, w.Body.String())
	}
	var accepted wire.SteerResponse
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil || !accepted.Accepted {
		t.Errorf("steer response = %+v (err=%v), want accepted=true", accepted, err)
	}
	ev := host.lastEvent()
	if ev.Method != http.MethodPost || ev.Path != "/api/v1/sessions/sess-a/steer" || !strings.Contains(ev.Body, `"text":"steer me"`) {
		t.Errorf("steer Host request = %+v", ev)
	}

	// Empty steer text is rejected before the Host is called.
	before := host.eventCount()
	w = c.write(http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"   "}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("empty steer = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Error("empty steer text should not reach the Host")
	}

	// Missing session and wrong methods still use the standard JSON shapes.
	w = c.write(http.MethodPost, "/api/ui/sessions/missing/steer", `{"text":"hi"}`)
	if w.Code != http.StatusNotFound || responseErrorCode(t, w) != string(failure.NotFound) {
		t.Errorf("steer missing session = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodGet, "/api/ui/sessions/sess-a/steer", "", map[string]string{"X-Mote-Web": "1"})
	if w.Code != http.StatusMethodNotAllowed || responseErrorCode(t, w) != string(failure.MethodNotAllowed) || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET steer = %d %s allow=%q", w.Code, w.Body.String(), w.Header().Get("Allow"))
	}

	// A Host HOST_LOCKED error maps to 423 and retains its stable code.
	host.failRoute("POST", "/api/v1/sessions/sess-a/steer", failure.New(failure.Locked, "host is locked"))
	w = c.write(http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"hi"}`)
	if w.Code != http.StatusLocked || responseErrorCode(t, w) != string(failure.Locked) {
		t.Errorf("mapped host-locked steer = %d %s, want 423 HOST_LOCKED", w.Code, w.Body.String())
	}
	host.failRoute("POST", "/api/v1/sessions/sess-a/steer", nil)
}

func TestRuntimeAPIExportRoute(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Export me",
		testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "hello"}),
		testLogEntry(2, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: "world"}),
	)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	w := c.get("/api/ui/sessions/sess-a/export")
	if w.Code != http.StatusOK {
		t.Fatalf("GET export = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("export content-type = %q, want application/json", ct)
	}
	var exported wire.SessionExport
	if err := json.Unmarshal(w.Body.Bytes(), &exported); err != nil {
		t.Fatalf("export JSON: %v", err)
	}
	if exported.Format != "mote-session-log" || exported.Version != 1 || exported.ExportedAt == "" ||
		exported.Session.ID != "sess-a" || len(exported.Entries) != 2 {
		t.Errorf("export payload = %+v", exported)
	}
	if ev := host.lastEvent(); ev.Method != http.MethodGet || ev.Path != "/api/v1/sessions/sess-a/export" || ev.Auth != "Bearer "+hostSecret {
		t.Errorf("export Host request = %+v", ev)
	}
	requireNoHostSecret(t, "GET export", w.Body.String())

	// A brand-new session exports an empty entries array, never null.
	host.seedSession("sess-empty", "Empty")
	w = c.get("/api/ui/sessions/sess-empty/export")
	if w.Code != http.StatusOK {
		t.Fatalf("GET empty export = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"entries":null`) {
		t.Errorf("empty export entries must be [] not null: %s", w.Body.String())
	}
	var empty wire.SessionExport
	if err := json.Unmarshal(w.Body.Bytes(), &empty); err != nil || empty.Entries == nil || len(empty.Entries) != 0 {
		t.Errorf("empty export = %+v (err=%v)", empty, err)
	}

	w = c.get("/api/ui/sessions/missing/export")
	if w.Code != http.StatusNotFound || responseErrorCode(t, w) != string(failure.NotFound) {
		t.Errorf("missing export = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodPost, "/api/ui/sessions/sess-a/export", "", map[string]string{"X-Mote-Web": "1"})
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
		t.Errorf("POST export = %d allow=%q", w.Code, w.Header().Get("Allow"))
	}
}

func TestRuntimeAPIPasswordLockUnlockFlow(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Locked session", testLogEntry(1, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "secret chat"}))
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// A Host without a password cannot be locked.
	w := c.write(http.MethodPost, "/api/ui/lock", `{}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("lock without password = %d %s, want 400", w.Code, w.Body.String())
	}

	// Set the first password (no current password is required yet).
	const firstPassword = "first-pass-123"
	w = c.write(http.MethodPut, "/api/ui/security/password", `{"current_password":"","new_password":"`+firstPassword+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set password = %d %s", w.Code, w.Body.String())
	}
	var passResp wire.PasswordResponse
	if err := json.Unmarshal(w.Body.Bytes(), &passResp); err != nil || !passResp.PasswordSet {
		t.Errorf("set password response = %+v (err=%v)", passResp, err)
	}
	if strings.Contains(w.Body.String(), firstPassword) {
		t.Error("password response echoed the password")
	}
	if ev := host.lastEvent(); ev.Method != http.MethodPut || ev.Path != "/api/v1/security/password" || !strings.Contains(ev.Body, `"new_password":"`+firstPassword+`"`) {
		t.Errorf("set password Host request = %+v", ev)
	}

	// A wrong current password is a 401 UNAUTHORIZED relayed to the browser.
	w = c.write(http.MethodPut, "/api/ui/security/password", `{"current_password":"wrong","new_password":"second-pass-456"}`)
	if w.Code != http.StatusUnauthorized || responseErrorCode(t, w) != string(failure.Unauthorized) {
		t.Errorf("wrong current password = %d %s, want 401 UNAUTHORIZED", w.Code, w.Body.String())
	}
	_, _, _, passwordSet := host.configRuntimeSnapshot()
	if !passwordSet {
		t.Error("failed password change should leave the Host password set")
	}

	// Changing the password uses both fields and reports password_set true.
	w = c.write(http.MethodPut, "/api/ui/security/password", `{"current_password":"`+firstPassword+`","new_password":"second-pass-456"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("change password = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &passResp); err != nil || !passResp.PasswordSet {
		t.Errorf("change password response = %+v (err=%v)", passResp, err)
	}

	// Lock the Host. The Host answers 200 with locked=true; status keeps 200.
	w = c.write(http.MethodPost, "/api/ui/lock", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("lock = %d %s", w.Code, w.Body.String())
	}
	var lockedResp wire.LockResponse
	if err := json.Unmarshal(w.Body.Bytes(), &lockedResp); err != nil || !lockedResp.Locked {
		t.Errorf("lock response = %+v (err=%v)", lockedResp, err)
	}
	w = c.get("/api/ui/status")
	if w.Code != http.StatusOK {
		t.Fatalf("locked status = %d %s, want 200", w.Code, w.Body.String())
	}
	var st statusAPIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || !st.Locked {
		t.Errorf("locked status payload = %+v (err=%v)", st, err)
	}
	if st.SchemaVersion != 0 {
		t.Errorf("locked status schema = %d, want fake Host schema 0", st.SchemaVersion)
	}

	// Every protected browser endpoint relays 423 HOST_LOCKED while locked.
	for _, tc := range []struct{ method, target, body string }{
		{http.MethodGet, "/api/ui/config", ""},
		{http.MethodPut, "/api/ui/config", `{"base_url":"https://a.test","model":"m"}`},
		{http.MethodGet, "/api/ui/sessions", ""},
		{http.MethodGet, "/api/ui/sessions/sess-a/messages", ""},
		{http.MethodPost, "/api/ui/sessions/sess-a/messages", `{"text":"hi"}`},
		{http.MethodPost, "/api/ui/sessions/sess-a/steer", `{"text":"hi"}`},
		{http.MethodGet, "/api/ui/sessions/sess-a/export", ""},
		{http.MethodPut, "/api/ui/security/password", `{"current_password":"second-pass-456","new_password":"x"}`},
	} {
		var wr *httptest.ResponseRecorder
		if tc.method == http.MethodGet {
			wr = c.get(tc.target)
		} else {
			wr = c.write(tc.method, tc.target, tc.body)
		}
		if wr.Code != http.StatusLocked || responseErrorCode(t, wr) != string(failure.Locked) {
			t.Errorf("%s %s while locked = %d %s, want 423 HOST_LOCKED", tc.method, tc.target, wr.Code, wr.Body.String())
		}
	}

	// Wrong unlock password is 401 UNAUTHORIZED and the Host stays locked.
	w = c.write(http.MethodPost, "/api/ui/unlock", `{"password":"wrong"}`)
	if w.Code != http.StatusUnauthorized || responseErrorCode(t, w) != string(failure.Unauthorized) {
		t.Errorf("wrong unlock = %d %s, want 401 UNAUTHORIZED", w.Code, w.Body.String())
	}
	w = c.get("/api/ui/status")
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if !st.Locked {
		t.Error("wrong unlock must leave the Host locked")
	}

	// Correct unlock returns {locked:false} and protected routes work again.
	w = c.write(http.MethodPost, "/api/ui/unlock", `{"password":"second-pass-456"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("unlock = %d %s", w.Code, w.Body.String())
	}
	var unlocked wire.UnlockResponse
	if err := json.Unmarshal(w.Body.Bytes(), &unlocked); err != nil || unlocked.Locked {
		t.Errorf("unlock response = %+v (err=%v)", unlocked, err)
	}
	w = c.get("/api/ui/status")
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	if st.Locked || st.SchemaVersion != 2 {
		t.Errorf("unlocked status = %+v, want locked=false schema=2", st)
	}
	w = c.get("/api/ui/config")
	assertCode200(t, w, "config after unlock")
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.PasswordSet {
		t.Error("config after unlock should report password_set=true")
	}

	// Removing the password requires the current one and clears password_set.
	w = c.write(http.MethodPut, "/api/ui/security/password", `{"current_password":"wrong","new_password":""}`)
	if w.Code != http.StatusUnauthorized || responseErrorCode(t, w) != string(failure.Unauthorized) {
		t.Errorf("remove with wrong current = %d %s", w.Code, w.Body.String())
	}
	w = c.write(http.MethodPut, "/api/ui/security/password", `{"current_password":"second-pass-456","new_password":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("remove password = %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &passResp); err != nil || passResp.PasswordSet {
		t.Errorf("remove password response = %+v (err=%v)", passResp, err)
	}
	_, _, _, passwordSet = host.configRuntimeSnapshot()
	if passwordSet {
		t.Error("Host password should be removed")
	}
	w = c.write(http.MethodPost, "/api/ui/lock", `{}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("lock after password removal = %d %s, want 400", w.Code, w.Body.String())
	}
}

func TestRuntimeAPIBodyLimitAndMethodGuards(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Session A")
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	before := host.eventCount()
	oversized := `{"password":"` + strings.Repeat("x", maxJSONBody+10) + `"}`
	w := c.write(http.MethodPost, "/api/ui/unlock", oversized)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Errorf("oversized unlock body = %d %s, want 400 BAD_REQUEST", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Error("oversized unlock body should not reach the Host")
	}

	for _, tc := range []struct{ method, target, allow string }{
		{http.MethodGet, "/api/ui/lock", "POST"},
		{http.MethodGet, "/api/ui/unlock", "POST"},
		{http.MethodGet, "/api/ui/security/password", "PUT"},
		{http.MethodDelete, "/api/ui/security/password", "PUT"},
	} {
		w := c.do(tc.method, tc.target, "", map[string]string{"X-Mote-Web": "1"})
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s = %d allow=%q, want 405 allow=%q", tc.method, tc.target, w.Code, w.Header().Get("Allow"), tc.allow)
		}
	}
}

func TestStatusForHostErrorMapsRuntimeCodes(t *testing.T) {
	cases := []struct {
		code failure.Code
		want int
	}{
		{failure.BadRequest, http.StatusBadRequest},
		{failure.Unauthorized, http.StatusUnauthorized},
		{failure.NotFound, http.StatusNotFound},
		{failure.MethodNotAllowed, http.StatusMethodNotAllowed},
		{failure.Conflict, http.StatusConflict},
		{failure.Locked, http.StatusLocked},
		{failure.Internal, http.StatusBadGateway},
	}
	for _, tc := range cases {
		if got := statusForHostError(failure.New(tc.code, "x")); got != tc.want {
			t.Errorf("statusForHostError(%s) = %d, want %d", tc.code, got, tc.want)
		}
	}
}

func assertCode200(t *testing.T, w *httptest.ResponseRecorder, label string) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s = %d: %s", label, w.Code, w.Body.String())
	}
}
