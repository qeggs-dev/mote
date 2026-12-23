package apiclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/llm"
	"github.com/qeggs-dev/mote/internal/store"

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

func TestConfigSessionAndChatMethods(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "bad credentials"))
			return
		}
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/config":
			_ = json.NewEncoder(w).Encode(wire.ConfigResponse{BaseURL: "http://example.test/v1", Model: "m1", APIKeySet: true})
		case "PUT /api/v1/config":
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
			}
			var in wire.ConfigUpdateRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode config: %v", err)
			}
			if in.BaseURL != "http://example.test/v2" || in.Model != "m2" || in.APIKey != "sk-new" {
				t.Errorf("config request = %+v", in)
			}
			_ = json.NewEncoder(w).Encode(wire.ConfigResponse{BaseURL: in.BaseURL, Model: in.Model, APIKeySet: true})
		case "GET /api/v1/sessions":
			_ = json.NewEncoder(w).Encode(wire.SessionListResponse{Sessions: []store.Session{{ID: "ses_one", Title: "one"}}})
		case "POST /api/v1/sessions":
			var in wire.CreateSessionRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode create: %v", err)
			}
			if in.Title != "New chat" {
				t.Errorf("title = %q", in.Title)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(wire.SessionResponse{Session: store.Session{ID: "ses_new", Title: in.Title}})
		case "GET /api/v1/sessions/ses_one/messages":
			_ = json.NewEncoder(w).Encode(wire.MessageListResponse{Session: store.Session{ID: "ses_one"}, Messages: []llm.Message{{Role: llm.RoleUser, Content: "hi"}}})
		case "POST /api/v1/sessions/ses_one/messages":
			var in wire.SendMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode send: %v", err)
			}
			if in.Text != "edit it" {
				t.Errorf("text = %q", in.Text)
			}
			_ = json.NewEncoder(w).Encode(wire.SendMessageResponse{Content: "done", Steps: 2, ToolCalls: 1, Messages: []llm.Message{{Role: llm.RoleAssistant, Content: "done"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	cfg, err := c.GetConfig(context.Background())
	if err != nil || !cfg.APIKeySet || cfg.Model != "m1" {
		t.Fatalf("GetConfig = %+v, %v", cfg, err)
	}
	cfg, err = c.UpdateConfig(context.Background(), wire.ConfigUpdateRequest{BaseURL: "http://example.test/v2", Model: "m2", APIKey: "sk-new"})
	if err != nil || cfg.Model != "m2" {
		t.Fatalf("UpdateConfig = %+v, %v", cfg, err)
	}
	sessions, err := c.ListSessions(context.Background())
	if err != nil || len(sessions) != 1 || sessions[0].ID != "ses_one" {
		t.Fatalf("ListSessions = %+v, %v", sessions, err)
	}
	sess, err := c.CreateSession(context.Background(), "New chat")
	if err != nil || sess.ID != "ses_new" {
		t.Fatalf("CreateSession = %+v, %v", sess, err)
	}
	hist, err := c.ListMessages(context.Background(), "ses_one")
	if err != nil || len(hist.Messages) != 1 || hist.Messages[0].Content != "hi" {
		t.Fatalf("ListMessages = %+v, %v", hist, err)
	}
	res, err := c.SendMessage(context.Background(), "ses_one", "edit it")
	if err != nil || res.Content != "done" || res.Steps != 2 || res.ToolCalls != 1 {
		t.Fatalf("SendMessage = %+v, %v", res, err)
	}
	if len(seen) != 6 {
		t.Fatalf("server saw %v", seen)
	}
}

func TestUpdateConfigOmitsEmptyAPIKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "api_key") {
			t.Errorf("empty API key should be omitted, got %s", body)
		}
		_ = json.NewEncoder(w).Encode(wire.ConfigResponse{BaseURL: "u", Model: "m", APIKeySet: true})
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "tok").UpdateConfig(context.Background(), wire.ConfigUpdateRequest{BaseURL: "u", Model: "m"}); err != nil {
		t.Fatal(err)
	}
}
