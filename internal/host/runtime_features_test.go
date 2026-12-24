package host

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func jsonRequest(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set(wire.ProtocolHeader, version.Current.String())
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestConfigProtocolEffortPromptAndPasswordFlag(t *testing.T) {
	a, _ := newTestAPI(t)
	h := a.Handler()

	w := jsonRequest(t, h, http.MethodPut, "/api/v1/config", `{"base_url":"https://api.anthropic.com/v1","model":"claude-x","api_key":"sk-secret","protocol":"anthropic","reasoning_effort":"high","system_prompt":"Custom prompt\nline two"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update config = %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-secret") {
		t.Fatal("config response leaked API key")
	}
	var cfg wire.ConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Protocol != "anthropic" || cfg.ReasoningEffort != "high" || cfg.SystemPrompt != "Custom prompt\nline two" || !cfg.APIKeySet || cfg.PasswordSet {
		t.Fatalf("config response = %+v", cfg)
	}

	// Old-style callers omit the new pointer fields: saved values must survive.
	w = jsonRequest(t, h, http.MethodPut, "/api/v1/config", `{"base_url":"https://api.anthropic.com/v1","model":"claude-y"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("legacy update = %d %s", w.Code, w.Body.String())
	}
	cfg = wire.ConfigResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Model != "claude-y" || cfg.Protocol != "anthropic" || cfg.ReasoningEffort != "high" || cfg.SystemPrompt != "Custom prompt\nline two" {
		t.Fatalf("legacy update cleared new fields: %+v", cfg)
	}

	// Explicit empty strings clear the optional values.
	w = jsonRequest(t, h, http.MethodPut, "/api/v1/config", `{"base_url":"https://api.anthropic.com/v1","model":"claude-y","protocol":"gemini","reasoning_effort":"","system_prompt":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear update = %d %s", w.Code, w.Body.String())
	}
	cfg = wire.ConfigResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Protocol != "gemini" || cfg.ReasoningEffort != "" || cfg.SystemPrompt != "" {
		t.Fatalf("clear update = %+v", cfg)
	}
	for _, body := range []string{
		`{"base_url":"https://example.com/v1","model":"m","protocol":"bogus"}`,
		`{"base_url":"https://example.com/v1","model":"m","reasoning_effort":"extreme"}`,
	} {
		w = jsonRequest(t, h, http.MethodPut, "/api/v1/config", body)
		if w.Code != http.StatusBadRequest || errorCode(t, w.Body.Bytes()) != failure.BadRequest {
			t.Fatalf("invalid config update = %d %s", w.Code, w.Body.String())
		}
	}
}

func TestHostLockEncryptsAndRequiresPasswordToUnlock(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	path := st.Path()
	ctx := context.Background()
	sess, err := a.store.CreateSession(ctx, "persist across lock")
	if err != nil {
		t.Fatal(err)
	}
	if w := jsonRequest(t, h, http.MethodPost, "/api/v1/lock", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("lock without password = %d %s", w.Code, w.Body.String())
	}
	w := jsonRequest(t, h, http.MethodPut, "/api/v1/security/password", `{"new_password":"s3cret"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("set password = %d %s", w.Code, w.Body.String())
	}
	if w := jsonRequest(t, h, http.MethodPut, "/api/v1/security/password", `{"current_password":"bad","new_password":"x"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong current password = %d %s", w.Code, w.Body.String())
	}
	w = jsonRequest(t, h, http.MethodGet, "/api/v1/config", "")
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.PasswordSet {
		t.Fatal("config.password_set must be true after setting a password")
	}
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/lock", "")
	if w.Code != http.StatusOK {
		t.Fatalf("lock = %d %s", w.Code, w.Body.String())
	}
	enc, err := store.IsEncryptedFile(path)
	if err != nil || !enc {
		t.Fatalf("database not encrypted after lock: enc=%v err=%v", enc, err)
	}
	w = jsonRequest(t, h, http.MethodGet, "/api/v1/status", "")
	var status wire.StatusResponse
	_ = json.Unmarshal(w.Body.Bytes(), &status)
	if w.Code != http.StatusOK || !status.Locked {
		t.Fatalf("locked status = %d %+v", w.Code, status)
	}
	w = jsonRequest(t, h, http.MethodGet, "/api/v1/config", "")
	if w.Code != http.StatusLocked || errorCode(t, w.Body.Bytes()) != failure.Locked {
		t.Fatalf("locked config = %d %s", w.Code, w.Body.String())
	}

	// Simulate a real Host restart against the encrypted file.
	a2 := newLockedAPI(path, testToken, time.Now().UTC())
	h2 := a2.Handler()
	w = jsonRequest(t, h2, http.MethodPost, "/api/v1/unlock", `{"password":"wrong"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong unlock = %d %s", w.Code, w.Body.String())
	}
	enc, _ = store.IsEncryptedFile(path)
	if !enc {
		t.Fatal("wrong unlock modified the encrypted file")
	}
	w = jsonRequest(t, h2, http.MethodPost, "/api/v1/unlock", `{"password":"s3cret"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("unlock = %d %s", w.Code, w.Body.String())
	}
	w = jsonRequest(t, h2, http.MethodGet, "/api/v1/sessions/"+sess.ID+"/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export after unlock = %d %s", w.Code, w.Body.String())
	}
	// Change password (requires the current one), then lock/unlock with the new.
	w = jsonRequest(t, h2, http.MethodPut, "/api/v1/security/password", `{"current_password":"s3cret","new_password":"n3wpass"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("change password = %d %s", w.Code, w.Body.String())
	}
	if w := jsonRequest(t, h2, http.MethodPost, "/api/v1/lock", ""); w.Code != http.StatusOK {
		t.Fatalf("second lock = %d %s", w.Code, w.Body.String())
	}
	if w := jsonRequest(t, h2, http.MethodPost, "/api/v1/unlock", `{"password":"s3cret"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password still unlocks: %d", w.Code)
	}
	if w := jsonRequest(t, h2, http.MethodPost, "/api/v1/unlock", `{"password":"n3wpass"}`); w.Code != http.StatusOK {
		t.Fatalf("unlock with new password = %d %s", w.Code, w.Body.String())
	}
	if err := a2.shutdownStorage(); err != nil {
		t.Fatalf("shutdownStorage: %v", err)
	}
	enc, _ = store.IsEncryptedFile(path)
	if !enc {
		t.Fatal("shutdown with password did not leave the database encrypted")
	}
}

func TestSessionExportAndSteerQueue(t *testing.T) {
	a, st := newTestAPI(t)
	h := a.Handler()
	ctx := context.Background()
	sess, err := st.CreateSession(ctx, "export me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendLog(ctx, sess.ID, sessionlog.TypeUser, sessionlog.UserMessageData{Text: "hello export"}); err != nil {
		t.Fatal(err)
	}
	w := jsonRequest(t, h, http.MethodGet, "/api/v1/sessions/"+sess.ID+"/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export = %d %s", w.Code, w.Body.String())
	}
	var exp wire.SessionExport
	if err := json.Unmarshal(w.Body.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Format != "mote-session-log" || exp.Version != 1 || exp.Session.ID != sess.ID || len(exp.Entries) != 1 || exp.ExportedAt == "" {
		t.Fatalf("export document = %+v", exp)
	}
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/sessions/"+sess.ID+"/steer", `{"text":"interrupt"}`)
	if w.Code != http.StatusConflict || errorCode(t, w.Body.Bytes()) != failure.Conflict {
		t.Fatalf("steer without active turn = %d %s", w.Code, w.Body.String())
	}
	if w = jsonRequest(t, h, http.MethodPost, "/api/v1/sessions/"+sess.ID+"/steer", `{"text":"   "}`); w.Code != http.StatusBadRequest {
		t.Fatalf("blank steer = %d %s", w.Code, w.Body.String())
	}
	turn := a.registerTurn(sess.ID)
	w = jsonRequest(t, h, http.MethodPost, "/api/v1/sessions/"+sess.ID+"/steer", `{"text":"interrupt"}`)
	if w.Code != http.StatusAccepted {
		t.Fatalf("active steer = %d %s", w.Code, w.Body.String())
	}
	var steered wire.SteerResponse
	_ = json.Unmarshal(w.Body.Bytes(), &steered)
	if !steered.Accepted {
		t.Fatalf("steer response = %+v", steered)
	}
	if got := <-turn.steer; got != "interrupt" {
		t.Fatalf("queued steer = %q", got)
	}
	a.unregisterTurn(sess.ID, turn)
	if w = jsonRequest(t, h, http.MethodPost, "/api/v1/sessions/"+sess.ID+"/steer", `{"text":"late"}`); w.Code != http.StatusConflict {
		t.Fatalf("steer after turn end = %d %s", w.Code, w.Body.String())
	}
}
