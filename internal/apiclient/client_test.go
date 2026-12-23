package apiclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestHandshakeAndStatusHeaders(t *testing.T) {
	var gotAuth, gotProtocol string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			if r.Header.Get("Authorization") != "" {
				t.Errorf("public /version must not require or receive auth")
			}
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "1.2.3", Protocol: version.Current})
		case "/api/v1/status":
			gotAuth = r.Header.Get("Authorization")
			gotProtocol = r.Header.Get(wire.ProtocolHeader)
			if gotAuth != "Bearer tok" || gotProtocol != version.Current.String() {
				w.WriteHeader(http.StatusUnauthorized)
				_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "bad credentials"))
				return
			}
			_ = json.NewEncoder(w).Encode(wire.StatusResponse{Status: "ok", PID: 7, Version: "1.2.3", Protocol: version.Current, SchemaVersion: 1})
		case "/api/v1/shutdown":
			if r.Method != http.MethodPost {
				t.Errorf("shutdown method = %s", r.Method)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"status":"shutting_down"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL+"/", "tok")
	v, err := c.Handshake(context.Background())
	if err != nil || v.Version != "1.2.3" {
		t.Fatalf("Handshake = %+v, %v", v, err)
	}
	st, err := c.Status(context.Background())
	if err != nil || st.PID != 7 || st.SchemaVersion != 1 {
		t.Fatalf("Status = %+v, %v", st, err)
	}
	if gotAuth != "Bearer tok" || gotProtocol != version.Current.String() {
		t.Fatalf("auth=%q protocol=%q", gotAuth, gotProtocol)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestHandshakeRejectsIncompatibleHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "9.0.0", Protocol: version.Protocol{Major: 9, Minor: 0, Patch: 0}})
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	if _, err := c.Handshake(context.Background()); failure.CodeOf(err) != failure.ProtocolIncompatible {
		t.Fatalf("Handshake error = %v (code %s)", err, failure.CodeOf(err))
	}
}

func TestStatusMapsHostFailureEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "bad token"))
	}))
	defer srv.Close()
	c := New(srv.URL, "wrong")
	_, err := c.Status(context.Background())
	if failure.CodeOf(err) != failure.Unauthorized {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}

func TestStatusMapsNonJSONFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "broken", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	_, err := c.Status(context.Background())
	if failure.CodeOf(err) != failure.Internal || !strings.Contains(err.Error(), "500") {
		t.Fatalf("error = %v", err)
	}
}

func TestHostUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()
	c := New(url, "tok")
	_, err := c.Version(context.Background())
	if failure.CodeOf(err) != failure.HostUnreachable {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}
