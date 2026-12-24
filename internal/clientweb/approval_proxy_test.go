package clientweb

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

func sampleApproval() *wire.ApprovalRequest {
	return &wire.ApprovalRequest{
		ID: "apr-1", Tool: "shell", Description: "Run the cleanup command",
		Action: "shell", Target: "del C:\\temp\\old.log",
		Reason: "references a path outside the workspace", Workspace: "C:\\work\\repo",
	}
}

func TestApprovalProxyGetAndDecision(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Session A")
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)
	pendingPath := "/api/ui/sessions/sess-a/approval"
	hostPath := "/api/v1/sessions/sess-a/approval"

	// A session with no pending approval returns pending:null.
	w := c.get(pendingPath)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"pending\":null") {
		t.Fatalf("GET no pending = %d %s", w.Code, w.Body.String())
	}
	ev := host.lastEvent()
	if ev.Method != http.MethodGet || ev.Path != hostPath || ev.Auth != "Bearer "+hostSecret || ev.Proto == "" {
		t.Errorf("GET approval Host request = %+v", ev)
	}

	host.setApproval("sess-a", sampleApproval())
	w = c.get(pendingPath)
	if w.Code != http.StatusOK {
		t.Fatalf("GET pending = %d %s", w.Code, w.Body.String())
	}
	var resp wire.ApprovalResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Pending == nil {
		t.Fatalf("GET pending body = %s (%v)", w.Body.String(), err)
	}
	if resp.Pending.ID != "apr-1" || resp.Pending.Tool != "shell" || resp.Pending.Description != "Run the cleanup command" ||
		resp.Pending.Action != "shell" || resp.Pending.Target != "del C:\\temp\\old.log" || resp.Pending.Workspace != "C:\\work\\repo" || resp.Pending.Reason == "" {
		t.Fatalf("pending proxied = %+v", resp.Pending)
	}

	// Writes need the CSRF header and same-origin metadata.
	before := host.eventCount()
	w = c.do(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":true}", nil)
	if w.Code != http.StatusForbidden || responseErrorCode(t, w) != string(codeForbidden) {
		t.Fatalf("POST without X-Mote-Web = %d %s, want 403", w.Code, w.Body.String())
	}
	w = c.do(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":true}", map[string]string{
		"X-Mote-Web": "1", "Origin": "http://evil.example", "Sec-Fetch-Site": "same-origin",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST cross-origin = %d %s, want 403", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("rejected CSRF writes must not reach the Host")
	}

	// Missing fields never reach the Host.
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"apr-1\"}")
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != string(failure.BadRequest) {
		t.Fatalf("POST missing approve = %d %s", w.Code, w.Body.String())
	}
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"\",\"approve\":false}")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST missing id = %d %s", w.Code, w.Body.String())
	}
	if host.eventCount() != before {
		t.Fatal("invalid approval writes must not reach the Host")
	}

	// Valid approve forwards to the Host with the id and boolean.
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":true}")
	if w.Code != http.StatusOK {
		t.Fatalf("POST approve = %d %s", w.Code, w.Body.String())
	}
	var decided wire.ApprovalDecisionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &decided); err != nil || !decided.OK || decided.ID != "apr-1" || !decided.Approve {
		t.Fatalf("decision response = %+v (%v)", decided, err)
	}
	ev = host.lastEvent()
	if ev.Method != http.MethodPost || ev.Path != hostPath || !strings.Contains(ev.Body, "\"id\":\"apr-1\"") || !strings.Contains(ev.Body, "\"approve\":true") {
		t.Errorf("POST approval Host request = %+v", ev)
	}
	if w := c.get(pendingPath); !strings.Contains(w.Body.String(), "\"pending\":null") {
		t.Fatalf("pending after decision = %s", w.Body.String())
	}

	// After the decision the same id is stale: Host 409 maps to browser 409 CONFLICT.
	host.setApproval("sess-a", sampleApproval())
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"stale-id\",\"approve\":true}")
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("stale decision = %d %s, want 409 CONFLICT", w.Code, w.Body.String())
	}

	// Reject also forwards approve:false and clears the pending approval.
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":false}")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "\"approve\":false") {
		t.Fatalf("POST reject = %d %s", w.Code, w.Body.String())
	}
	if w := c.write(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":true}"); w.Code != http.StatusConflict {
		t.Fatalf("POST after reject = %d %s, want 409", w.Code, w.Body.String())
	}

	// Host CONFLICT errors relay as 409, other Host failures as 502.
	host.failRoute("POST", hostPath, failure.New(failure.Conflict, "no pending approval for this session"))
	w = c.write(http.MethodPost, pendingPath, "{\"id\":\"apr-1\",\"approve\":true}")
	if w.Code != http.StatusConflict || responseErrorCode(t, w) != string(failure.Conflict) {
		t.Fatalf("mapped host conflict = %d %s", w.Code, w.Body.String())
	}
	host.failRoute("POST", hostPath, nil)
	host.failRoute("GET", hostPath, failure.New(failure.Internal, "boom"))
	w = c.get(pendingPath)
	if w.Code != http.StatusBadGateway || responseErrorCode(t, w) != string(failure.Internal) {
		t.Fatalf("mapped host internal = %d %s", w.Code, w.Body.String())
	}
	host.failRoute("GET", hostPath, nil)

	// Method, missing session and auth shapes.
	w = c.write(http.MethodPut, pendingPath, "{}")
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, POST" {
		t.Fatalf("PUT approval = %d allow=%q", w.Code, w.Header().Get("Allow"))
	}
	w = c.get("/api/ui/sessions/missing/approval")
	if w.Code != http.StatusNotFound || responseErrorCode(t, w) != string(failure.NotFound) {
		t.Fatalf("GET missing approval = %d %s", w.Code, w.Body.String())
	}

	// The WebUI API is cookie protected: no cookie means 401 before touching Host.
	before = host.eventCount()
	anonymous := &webClient{t: t, h: h}
	w = anonymous.get(pendingPath)
	if w.Code != http.StatusUnauthorized || host.eventCount() != before {
		t.Fatalf("approval without cookie = %d, host events delta=%d", w.Code, host.eventCount()-before)
	}
}

func TestApprovalStatusExposesWorkspace(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)
	w := c.get("/api/ui/status")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	var st struct {
		Workspace   string `json:"workspace"`
		SandboxMode string `json:"sandbox_mode"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Workspace != "/workspace/fake" {
		t.Fatalf("status workspace = %q, want /workspace/fake", st.Workspace)
	}
	if st.SandboxMode != "workspace" {
		t.Fatalf("status sandbox_mode = %q, want workspace", st.SandboxMode)
	}
}
