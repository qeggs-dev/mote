package clientcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

type fakeState struct {
	config   wire.ConfigResponse
	apiKey   string
	sessions []store.Session
	messages map[string][]llm.Message
	next     int
}

func newFakeHost(t *testing.T) (*httptest.Server, *fakeState) {
	t.Helper()
	st := &fakeState{messages: map[string][]llm.Message{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "0.1.0-test", Protocol: version.Current})
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "denied"))
			return
		}
		switch {
		case r.URL.Path == "/api/v1/status":
			_ = json.NewEncoder(w).Encode(wire.StatusResponse{Status: "ok", PID: 4242, Version: "0.1.0-test", Protocol: version.Current, SchemaVersion: store.SchemaVersion, StartedAt: "2026-01-02T03:04:05Z"})
		case r.URL.Path == "/api/v1/config" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(st.config)
		case r.URL.Path == "/api/v1/config" && r.Method == http.MethodPut:
			var in wire.ConfigUpdateRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode config: %v", err)
			}
			if in.APIKey != "" {
				st.apiKey = in.APIKey
				st.config.APIKeySet = true
			}
			st.config.BaseURL, st.config.Model = in.BaseURL, in.Model
			_ = json.NewEncoder(w).Encode(st.config)
		case r.URL.Path == "/api/v1/sessions" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(wire.SessionListResponse{Sessions: st.sessions})
		case r.URL.Path == "/api/v1/sessions" && r.Method == http.MethodPost:
			var in wire.CreateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			st.next++
			sess := store.Session{ID: fmt.Sprintf("ses_%04d", st.next), Title: in.Title, CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-02T03:04:05Z"}
			st.sessions = append([]store.Session{sess}, st.sessions...)
			_ = json.NewEncoder(w).Encode(wire.SessionResponse{Session: sess})
		case strings.HasPrefix(r.URL.Path, "/api/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/messages"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/sessions/"), "/messages")
			var sess *store.Session
			for i := range st.sessions {
				if st.sessions[i].ID == id {
					sess = &st.sessions[i]
				}
			}
			if sess == nil {
				w.WriteHeader(http.StatusNotFound)
				_ = failure.WriteJSON(w, failure.New(failure.NotFound, "session not found"))
				return
			}
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(wire.MessageListResponse{Session: *sess, Messages: st.messages[id]})
				return
			}
			var in wire.SendMessageRequest
			_ = json.NewDecoder(r.Body).Decode(&in)
			st.messages[id] = append(st.messages[id], llm.Message{Role: llm.RoleUser, Content: in.Text})
			answer := llm.Message{Role: llm.RoleAssistant, Content: "echo: " + in.Text}
			st.messages[id] = append(st.messages[id], answer)
			_ = json.NewEncoder(w).Encode(wire.SendMessageResponse{Content: answer.Content, Steps: 1, Messages: st.messages[id]})
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, st
}

func TestRunHelpStatusVersion(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader("/help\n/status\n/version\n/quit\n"), Out: &out, Err: &errOut})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"connected to host 0.1.0-test", "Commands:", "/config", "schema version: 2", "host pid: 4242", "host version: 0.1.0-test"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr = %q", errOut.String())
	}
}

func TestRunConfigChatSessionsHistory(t *testing.T) {
	srv, state := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/config set https://llm.example.test/v1 model-x sk-secret\nhello there\n/sessions\n/history\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"base_url: https://llm.example.test/v1", "model: model-x", "api_key_set: true", "(new session ses_0001)", "echo: hello there", "[user] hello there", "[assistant] echo: hello there"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "sk-secret") || strings.Contains(errOut.String(), "sk-secret") {
		t.Fatal("CLI echoed the API key")
	}
	if state.apiKey != "sk-secret" || state.config.Model != "model-x" {
		t.Fatalf("saved config = %+v key=%q", state.config, state.apiKey)
	}
	if len(state.sessions) != 1 || state.sessions[0].Title != "hello there" {
		t.Fatalf("auto-created sessions = %+v", state.sessions)
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestRunNewAndUseSession(t *testing.T) {
	srv, state := newFakeHost(t)
	defer srv.Close()
	// Create and fill a session out of band so /use can be tested with a known id.
	state.sessions = append(state.sessions, store.Session{ID: "ses_known", Title: "Known", CreatedAt: "a", UpdatedAt: "b"})
	state.messages["ses_known"] = []llm.Message{{Role: llm.RoleUser, Content: "old"}}
	var out, errOut bytes.Buffer
	in := "/new My chat\nsecond message\n/use ses_known\n/history\n/sessions\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"created session ses_0001 (My chat)", "echo: second message", "current session: ses_known (Known), 1 message(s)", "[user] old", "* ses_known"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestRunCommandErrorsDoNotExit(t *testing.T) {
	srv, _ := newFakeHost(t)
	defer srv.Close()
	var out, errOut bytes.Buffer
	in := "/history\n/use does-not-exist\n/bogus\n/status\n/quit\n"
	if err := Run(context.Background(), Options{HostURL: srv.URL, Token: "tok", In: strings.NewReader(in), Out: &out, Err: &errOut}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"no current session", "session not found", "unknown command /bogus"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr missing %q: %s", want, errOut.String())
		}
	}
	if !strings.Contains(out.String(), "status: ok") {
		t.Errorf("CLI did not continue after command errors: %s", out.String())
	}
}

func TestRunEOFExitsSuccessfully(t *testing.T) {
	srv, _ := newFakeHost(t)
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
	t.Setenv("MOTE_HOST_URL", "")
	t.Setenv("MOTE_HOST_TOKEN", "")
	if err := Run(context.Background(), Options{In: strings.NewReader("")}); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("error = %v", err)
	}
}

func TestRunSurfacesAuthFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(wire.VersionResponse{Version: "x", Protocol: version.Current})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "denied"))
	}))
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
