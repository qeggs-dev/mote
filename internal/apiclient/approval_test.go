package apiclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestApprovalClientMethods(t *testing.T) {
	const path = "/api/v1/sessions/sess-1/approval"
	var sawGet, sawPost bool
	var lastDecision wire.ApprovalDecisionRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			t.Errorf("approval request missing auth/protocol: %v", r.Header)
		}
		if r.URL.Path != path {
			t.Errorf("approval path = %q", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			sawGet = true
			if r.URL.Query().Get("empty") == "1" {
				_ = json.NewEncoder(w).Encode(wire.ApprovalResponse{})
				return
			}
			_ = json.NewEncoder(w).Encode(wire.ApprovalResponse{Pending: &wire.ApprovalRequest{
				ID: "apr-1", Tool: "shell", Description: "Run outside", Action: "shell",
				Target: "ls /etc", Reason: "outside", Workspace: "/ws",
			}})
		case http.MethodPost:
			sawPost = true
			_ = json.NewDecoder(r.Body).Decode(&lastDecision)
			if lastDecision.ID == "stale" {
				w.WriteHeader(http.StatusConflict)
				_ = failure.WriteJSON(w, failure.New(failure.Conflict, "approval id is stale"))
				return
			}
			if lastDecision.Approve == nil {
				t.Error("approve pointer missing from decision request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.ApprovalDecisionResponse{OK: true, ID: lastDecision.ID, Approve: *lastDecision.Approve})
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.GetApproval(ctx, "sess-1")
	if err != nil || !sawGet || resp.Pending == nil || resp.Pending.ID != "apr-1" || resp.Pending.Description != "Run outside" || resp.Pending.Workspace != "/ws" {
		t.Fatalf("GetApproval = %+v, %v (sawGet=%v)", resp, err, sawGet)
	}
	dec, err := c.DecideApproval(ctx, "sess-1", "apr-1", true)
	if err != nil || !sawPost || !dec.OK || dec.ID != "apr-1" || !dec.Approve || lastDecision.Approve == nil || !*lastDecision.Approve {
		t.Fatalf("DecideApproval = %+v, %v (last=%+v)", dec, err, lastDecision)
	}
	reject, err := c.DecideApproval(ctx, "sess-1", "apr-1", false)
	if err != nil || reject.Approve || lastDecision.Approve == nil || *lastDecision.Approve {
		t.Fatalf("reject = %+v, %v (last=%+v)", reject, err, lastDecision)
	}
	// A host 409 maps to the stable CONFLICT code.
	if _, err := c.DecideApproval(ctx, "sess-1", "stale", true); err == nil || failure.CodeOf(err) != failure.Conflict {
		t.Fatalf("stale decision err = %v, want CONFLICT", err)
	}

	// ApprovalContext bounds polling with a deadline when the parent has none,
	// and keeps an earlier parent deadline.
	actx, acancel := ApprovalContext(context.Background())
	if _, ok := actx.Deadline(); !ok {
		t.Error("ApprovalContext has no deadline")
	}
	acancel()
	parent, pcancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer pcancel()
	early, ecancel := ApprovalContext(parent)
	defer ecancel()
	if d, ok := early.Deadline(); !ok || time.Until(d) > time.Second {
		t.Errorf("ApprovalContext did not keep the earlier parent deadline: %v %v", d, ok)
	}
}

func TestApprovalClientHonorsContextCancellation(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	c.Protocol = version.Current
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, err := c.GetApproval(ctx, "sess-1")
	if err == nil {
		t.Fatal("GetApproval returned nil error on context cancellation")
	}
	if !strings.Contains(err.Error(), "context deadline exceeded") && failure.CodeOf(err) != failure.HostUnreachable {
		t.Errorf("canceled GetApproval error = %v", err)
	}
	select {
	case <-started:
	default:
		t.Error("request did not reach the server")
	}
}
