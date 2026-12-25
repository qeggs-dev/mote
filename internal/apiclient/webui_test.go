package apiclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func TestWebUIClientMethods(t *testing.T) {
	const webURL1 = "http://127.0.0.1:43210/?key=abc123"
	const webURL2 = "http://127.0.0.1:43211/?key=def456"

	var mu sync.Mutex
	var current string
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(body))
		mu.Unlock()
		if r.URL.Path != "/api/v1/webui" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			w.WriteHeader(http.StatusUnauthorized)
			_ = failure.WriteJSON(w, failure.New(failure.Unauthorized, "bad credentials"))
			return
		}
		switch r.Method {
		case http.MethodGet:
			mu.Lock()
			u := current
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wire.WebUIResponse{Available: u != "", URL: u})
		case http.MethodPut:
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("PUT Content-Type = %q, want application/json", r.Header.Get("Content-Type"))
			}
			var in wire.WebUIURLRequest
			if err := json.Unmarshal(body, &in); err != nil {
				t.Errorf("decode PUT body %q: %v", body, err)
			}
			mu.Lock()
			current = in.URL
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wire.WebUIResponse{Available: true, URL: in.URL})
		case http.MethodDelete:
			if r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("DELETE Content-Type = %q, want application/json", r.Header.Get("Content-Type"))
			}
			var in wire.WebUIURLRequest
			if err := json.Unmarshal(body, &in); err != nil {
				t.Errorf("decode DELETE body %q: %v", body, err)
			}
			mu.Lock()
			if in.URL == current {
				current = ""
			}
			u := current
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wire.WebUIResponse{Available: u != "", URL: u})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()
	c := New(srv.URL+"/", "tok")

	got, err := c.GetWebUI(context.Background())
	if err != nil || got.Available || got.URL != "" {
		t.Fatalf("GetWebUI before register = %+v, %v; want unavailable", got, err)
	}
	got, err = c.RegisterWebUI(context.Background(), webURL1)
	if err != nil || !got.Available || got.URL != webURL1 {
		t.Fatalf("RegisterWebUI = %+v, %v; want %q", got, err, webURL1)
	}
	got, err = c.GetWebUI(context.Background())
	if err != nil || !got.Available || got.URL != webURL1 {
		t.Fatalf("GetWebUI after register = %+v, %v; want %q", got, err, webURL1)
	}
	// Registering again replaces the previous link.
	got, err = c.RegisterWebUI(context.Background(), webURL2)
	if err != nil || !got.Available || got.URL != webURL2 {
		t.Fatalf("RegisterWebUI replace = %+v, %v; want %q", got, err, webURL2)
	}
	if err := c.UnregisterWebUI(context.Background(), webURL1); err != nil {
		t.Fatalf("UnregisterWebUI stale: %v", err)
	}
	got, err = c.GetWebUI(context.Background())
	if err != nil || !got.Available || got.URL != webURL2 {
		t.Fatalf("GetWebUI after stale unregister = %+v, %v; want %q", got, err, webURL2)
	}
	if err := c.UnregisterWebUI(context.Background(), webURL2); err != nil {
		t.Fatalf("UnregisterWebUI: %v", err)
	}
	got, err = c.GetWebUI(context.Background())
	if err != nil || got.Available || got.URL != "" {
		t.Fatalf("GetWebUI after unregister = %+v, %v; want unavailable", got, err)
	}

	mu.Lock()
	log := append([]string(nil), requests...)
	mu.Unlock()
	want := []string{
		"GET /api/v1/webui  ",
		"PUT /api/v1/webui application/json {\"url\":\"" + webURL1 + "\"}",
		"GET /api/v1/webui  ",
		"PUT /api/v1/webui application/json {\"url\":\"" + webURL2 + "\"}",
		"DELETE /api/v1/webui application/json {\"url\":\"" + webURL1 + "\"}",
		"GET /api/v1/webui  ",
		"DELETE /api/v1/webui application/json {\"url\":\"" + webURL2 + "\"}",
		"GET /api/v1/webui  ",
	}
	if len(log) != len(want) {
		t.Fatalf("request log has %d entries, want %d:\n%s", len(log), len(want), strings.Join(log, "\n"))
	}
	for i := range want {
		if log[i] != want[i] {
			t.Errorf("request[%d] = %q, want %q", i, log[i], want[i])
		}
	}
}

func TestWebUIClientMapsHostErrors(t *testing.T) {
	status := http.StatusBadRequest
	code := failure.BadRequest
	msg := "invalid WebUI url: url scheme must be http"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_ = failure.WriteJSON(w, failure.New(code, "%s", msg))
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")

	_, err := c.GetWebUI(context.Background())
	if failure.CodeOf(err) != code || !strings.Contains(err.Error(), msg) {
		t.Fatalf("GetWebUI error = %v (code %s), want %s", err, failure.CodeOf(err), code)
	}
	_, err = c.RegisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x")
	if failure.CodeOf(err) != code {
		t.Fatalf("RegisterWebUI error = %v (code %s), want %s", err, failure.CodeOf(err), code)
	}
	err = c.UnregisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x")
	if failure.CodeOf(err) != code {
		t.Fatalf("UnregisterWebUI error = %v (code %s), want %s", err, failure.CodeOf(err), code)
	}

	status, code, msg = http.StatusUnauthorized, failure.Unauthorized, "missing or invalid bearer token"
	_, err = c.GetWebUI(context.Background())
	if failure.CodeOf(err) != failure.Unauthorized {
		t.Fatalf("GET unauthorized error = %v (code %s)", err, failure.CodeOf(err))
	}
	status, code, msg = http.StatusLocked, failure.Locked, "host is locked"
	_, err = c.RegisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x")
	if failure.CodeOf(err) != failure.Locked {
		t.Fatalf("PUT locked error = %v (code %s)", err, failure.CodeOf(err))
	}
	err = c.UnregisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x")
	if failure.CodeOf(err) != failure.Locked {
		t.Fatalf("DELETE locked error = %v (code %s)", err, failure.CodeOf(err))
	}

	// Without a configured bearer token the protected calls fail locally.
	noToken := New(srv.URL, "")
	if _, err := noToken.GetWebUI(context.Background()); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("GetWebUI without token error = %v (code %s), want ENV_MISSING", err, failure.CodeOf(err))
	}
	if _, err := noToken.RegisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x"); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("RegisterWebUI without token error = %v (code %s), want ENV_MISSING", err, failure.CodeOf(err))
	}
	if err := noToken.UnregisterWebUI(context.Background(), "http://127.0.0.1:1/?key=x"); failure.CodeOf(err) != failure.EnvMissing {
		t.Fatalf("UnregisterWebUI without token error = %v (code %s), want ENV_MISSING", err, failure.CodeOf(err))
	}
}
