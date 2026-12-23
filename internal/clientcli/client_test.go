package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func fakeHost(t *testing.T, failStatus failure.Code) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/version":
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
		case "/api/v1/status":
			if failStatus != "" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = failure.WriteJSON(w, failure.New(failStatus, "denied"))
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(wire.StatusResponse{Status: "ok", PID: 4242, Version: "0.1.0-test", Protocol: version.Current, SchemaVersion: 1, StartedAt: "2026-01-02T03:04:05Z"})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestRunCommands(t *testing.T) {
	srv := fakeHost(t, "")
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := strings.NewReader("/help\n/status\n/version\n/nope\nhello\nquit\n")
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: in, Out: &out, Err: &errOut})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"connected to host 0.1.0-test", "Commands:", "schema version: 1", "host pid: 4242", "host version: 0.1.0-test", "agent loop is not available"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(errOut.String(), "unknown command") {
		t.Errorf("unknown command feedback missing: %q", errOut.String())
	}
}

func TestRunEOFExitsSuccessfully(t *testing.T) {
	srv := fakeHost(t, "")
	defer srv.Close()
	var out bytes.Buffer
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "connected to host") {
		t.Fatalf("missing banner: %s", out.String())
	}
}

func TestRunMissingEnvironment(t *testing.T) {
	if err := Run(context.Background(), Options{In: strings.NewReader("")}); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}

func TestRunSurfacesAuthFailure(t *testing.T) {
	srv := fakeHost(t, failure.Unauthorized)
	defer srv.Close()
	var out bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &out})
	if failure.CodeOf(err) != failure.Unauthorized {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}

func TestRunRejectsIncompatibleHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "future", Protocol: version.Protocol{Major: 99, Minor: 0, Patch: 0}})
	}))
	defer srv.Close()
	var out bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(""), Out: &out, Err: &out})
	if failure.CodeOf(err) != failure.ProtocolIncompatible {
		t.Fatalf("error = %v (code %s)", err, failure.CodeOf(err))
	}
}
