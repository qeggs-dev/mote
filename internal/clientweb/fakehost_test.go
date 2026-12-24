package clientweb

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/store"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	hostSecret  = "host-secret-token"
	browserKey  = "browser-key-0123456789"
	fakeHostVer = "0.1.0-test"
	fakeHostPID = 4242
	fakeAPIKey  = "sk-host-stored-secret-7f3a"
	newAPIKey   = "sk-updated-agent-secret-b91c"
)

// hostEvent is one request observed by the fake Host.
type hostEvent struct {
	Method string
	Path   string
	Auth   string
	Proto  string
	Body   string
}

// fakeHost is an in-memory Host HTTP API used only by tests. It never dials
// the network and records every authenticated request it receives.
type fakeHost struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	events   []hostEvent
	sessions []store.Session
	entries  map[string][]sessionlog.Entry
	baseURL  string
	model    string
	apiKey   string
	nextID   int
	errors   map[string]*failure.Error
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	f := &fakeHost{
		t:       t,
		entries: map[string][]sessionlog.Entry{},
		baseURL: "https://llm.example.test/v1",
		model:   "test-model",
		apiKey:  fakeAPIKey,
		nextID:  1,
		errors:  map[string]*failure.Error{},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.srv.Close)
	return f
}

// testLogEntry builds one append-only session log entry for fake Host fixtures.
func testLogEntry(seq int64, typ sessionlog.Type, data any) sessionlog.Entry {
	raw, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	return sessionlog.Entry{Seq: seq, Type: typ, Time: "2026-01-02T03:04:05Z", Data: raw}
}

// seedSession adds a session at the top of the most-recently-updated list.
// entries is the complete append-only session log the Host returns for it.
func (f *fakeHost) seedSession(id, title string, entries ...sessionlog.Entry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions = append([]store.Session{{
		ID: id, Title: title,
		CreatedAt: "2026-01-02T03:04:05Z", UpdatedAt: "2026-01-03T04:05:06Z",
	}}, f.sessions...)
	f.entries[id] = append([]sessionlog.Entry{}, entries...)
}

// failRoute makes the next matching Host route answer with an error envelope.
func (f *fakeHost) failRoute(method, path string, err *failure.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errors[method+" "+path] = err
}

func (f *fakeHost) eventCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func (f *fakeHost) eventsSnapshot() []hostEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hostEvent{}, f.events...)
}

func (f *fakeHost) lastEvent() hostEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) == 0 {
		f.t.Fatal("fake host received no requests")
	}
	return f.events[len(f.events)-1]
}

func (f *fakeHost) configSnapshot() (baseURL, model, apiKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.baseURL, f.model, f.apiKey
}

func (f *fakeHost) findSessionLocked(id string) (store.Session, bool) {
	for _, s := range f.sessions {
		if s.ID == id {
			return s, true
		}
	}
	return store.Session{}, false
}

func (f *fakeHost) serveHTTP(w http.ResponseWriter, r *http.Request) {
	bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	path := r.URL.Path
	if path == "/version" {
		writeTestJSON(w, http.StatusOK, wire.VersionResponse{Version: fakeHostVer, Protocol: version.Current})
		return
	}
	ev := hostEvent{
		Method: r.Method, Path: path,
		Auth:  r.Header.Get("Authorization"),
		Proto: r.Header.Get(wire.ProtocolHeader),
		Body:  string(bodyBytes),
	}
	f.mu.Lock()
	f.events = append(f.events, ev)
	injected := f.errors[r.Method+" "+path]
	f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+hostSecret || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
		writeTestError(w, http.StatusUnauthorized, failure.New(failure.Unauthorized, "missing or invalid bearer token"))
		return
	}
	if injected != nil {
		writeTestError(w, http.StatusInternalServerError, injected)
		return
	}

	switch {
	case r.Method == http.MethodGet && path == "/api/v1/status":
		writeTestJSON(w, http.StatusOK, wire.StatusResponse{
			Status: "ok", PID: fakeHostPID, StartedAt: "2026-01-02T03:04:05Z",
			Version: fakeHostVer, Protocol: version.Current, SchemaVersion: 2,
		})
	case r.Method == http.MethodGet && path == "/api/v1/config":
		f.mu.Lock()
		cfg := wire.ConfigResponse{BaseURL: f.baseURL, Model: f.model, APIKeySet: f.apiKey != ""}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, cfg)
	case r.Method == http.MethodPut && path == "/api/v1/config":
		var in wire.ConfigUpdateRequest
		if err := json.Unmarshal(bodyBytes, &in); err != nil {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
			return
		}
		in.BaseURL = strings.TrimSpace(in.BaseURL)
		in.Model = strings.TrimSpace(in.Model)
		in.APIKey = strings.TrimSpace(in.APIKey)
		if in.BaseURL == "" || in.Model == "" {
			writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url and model are required"))
			return
		}
		f.mu.Lock()
		f.baseURL = in.BaseURL
		f.model = in.Model
		if in.APIKey != "" {
			f.apiKey = in.APIKey
		}
		cfg := wire.ConfigResponse{BaseURL: f.baseURL, Model: f.model, APIKeySet: f.apiKey != ""}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusOK, cfg)
	case r.Method == http.MethodGet && path == "/api/v1/sessions":
		f.mu.Lock()
		list := append([]store.Session{}, f.sessions...)
		f.mu.Unlock()
		if list == nil {
			list = []store.Session{}
		}
		writeTestJSON(w, http.StatusOK, wire.SessionListResponse{Sessions: list})
	case r.Method == http.MethodPost && path == "/api/v1/sessions":
		var in wire.CreateSessionRequest
		if len(bodyBytes) > 0 {
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = "New chat"
		}
		f.mu.Lock()
		id := fmt.Sprintf("sess-%d", f.nextID)
		f.nextID++
		now := "2026-01-05T06:07:08Z"
		sess := store.Session{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}
		f.sessions = append([]store.Session{sess}, f.sessions...)
		if f.entries[id] == nil {
			f.entries[id] = []sessionlog.Entry{}
		}
		f.mu.Unlock()
		writeTestJSON(w, http.StatusCreated, wire.SessionResponse{Session: sess})
	default:
		id, ok := testSessionMessagesID(path)
		if !ok {
			writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "no such endpoint: %s", path))
			return
		}
		switch r.Method {
		case http.MethodGet:
			f.mu.Lock()
			sess, found := f.findSessionLocked(id)
			entries := append([]sessionlog.Entry(nil), f.entries[id]...)
			f.mu.Unlock()
			if !found {
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			msgs, err := sessionlog.ModelMessages(entries)
			if err != nil {
				writeTestError(w, http.StatusInternalServerError, failure.New(failure.Internal, "project messages: %v", err))
				return
			}
			writeTestJSON(w, http.StatusOK, wire.MessageListResponse{Session: sess, Messages: msgs, Entries: entries})
		case http.MethodPost:
			var in wire.SendMessageRequest
			if err := json.Unmarshal(bodyBytes, &in); err != nil {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "invalid JSON request body"))
				return
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				writeTestError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
				return
			}
			f.mu.Lock()
			sess, found := f.findSessionLocked(id)
			if !found {
				f.mu.Unlock()
				writeTestError(w, http.StatusNotFound, failure.New(failure.NotFound, "session not found: %s", id))
				return
			}
			reply := "回声：" + text
			next := int64(len(f.entries[id]) + 1)
			f.entries[id] = append(f.entries[id],
				testLogEntry(next, sessionlog.TypeUser, sessionlog.UserMessageData{Text: text}),
				testLogEntry(next+1, sessionlog.TypeAssistant, sessionlog.AssistantMessageData{Content: reply}),
			)
			sess.UpdatedAt = "2026-01-05T06:07:09Z"
			for i := range f.sessions {
				if f.sessions[i].ID == id {
					f.sessions[i] = sess
				}
			}
			entries := append([]sessionlog.Entry{}, f.entries[id]...)
			msgs, err := sessionlog.ModelMessages(entries)
			if err != nil {
				f.mu.Unlock()
				writeTestError(w, http.StatusInternalServerError, failure.New(failure.Internal, "project messages: %v", err))
				return
			}
			resp := wire.SendMessageResponse{Content: reply, Steps: 1, Messages: msgs, Entries: entries}
			f.mu.Unlock()
			writeTestJSON(w, http.StatusOK, resp)
		default:
			writeTestError(w, http.StatusMethodNotAllowed, failure.New(failure.MethodNotAllowed, "method not allowed"))
		}
	}
}

// testSessionMessagesID mirrors the Host route shape without touching the
// production helper, so tests exercise the WebUI proxy independently.
func testSessionMessagesID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/v1/sessions/")
	if !ok {
		return "", false
	}
	id, tail, ok := strings.Cut(rest, "/")
	return id, ok && id != "" && tail == "messages"
}

func writeTestJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeTestError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = failure.WriteJSON(w, err)
}

// webClient drives the WebUI handler with an exchanged loopback cookie.
type webClient struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

// newWebClient performs the real /?key= exchange and keeps the cookie.
func newWebClient(t *testing.T, h http.Handler) *webClient {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/?key="+browserKey, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("key exchange = %d, want 303", w.Code)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("key exchange did not set the browser session cookie")
	}
	return &webClient{t: t, h: h, cookie: cookie}
}

func (c *webClient) get(target string) *httptest.ResponseRecorder {
	return c.do(http.MethodGet, target, "", nil)
}

func (c *webClient) do(method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	// Every browser-visible response is checked for Host bearer material.
	requireNoHostSecret(c.t, method+" "+target, w.Body.String())
	return w
}

// write sends a browser write with the mandatory custom header and same-origin
// metadata that a real browser fetch would attach.
func (c *webClient) write(method, target, body string) *httptest.ResponseRecorder {
	return c.do(method, target, body, map[string]string{
		"X-Mote-Web":     "1",
		"Origin":         "http://example.com",
		"Sec-Fetch-Site": "same-origin",
	})
}

func decodeBodyMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("response is not a JSON object: %v; body=%q", err, w.Body.String())
	}
	return m
}

func responseErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := decodeBodyMap(t, w)
	env, _ := m["error"].(map[string]any)
	code, _ := env["code"].(string)
	return code
}

func requireNoHostSecret(t *testing.T, label, body string) {
	t.Helper()
	for _, secret := range []string{hostSecret, "MOTE_HOST_TOKEN"} {
		if strings.Contains(body, secret) {
			t.Fatalf("%s leaked Host token material %q", label, secret)
		}
	}
}
