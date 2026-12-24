package clientweb

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/apiclient"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sse"
	"github.com/qeggs-dev/mote/internal/wire"
)

func decodeProxySSE(t *testing.T, body string) []wire.StreamEvent {
	t.Helper()
	reader := sse.NewReader(strings.NewReader(body))
	var out []wire.StreamEvent
	for {
		ev, err := reader.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("parse SSE: %v", err)
		}
		if ev.Data == "" {
			continue
		}
		var se wire.StreamEvent
		if err := json.Unmarshal([]byte(ev.Data), &se); err != nil {
			t.Fatalf("decode SSE data %q: %v", ev.Data, err)
		}
		if ev.Name != se.Type {
			t.Errorf("event name %q != type %q", ev.Name, se.Type)
		}
		out = append(out, se)
	}
}

func TestWebUIStreamingProxyForwardsSSEWithCSRFAndCookie(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Stream session",
		testLogEntry(1, "user/message", map[string]any{"text": "old"}),
		testLogEntry(2, "assistant/message", map[string]any{"content": "old reply"}),
	)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	// Missing same-origin write header is rejected before touching the Host.
	w := c.do(http.MethodPost, "/api/ui/sessions/sess-a/messages/stream", `{"text":"hello"}`, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing X-Mote-Web status = %d %s", w.Code, w.Body.String())
	}
	w = c.do(http.MethodPost, "/api/ui/sessions/sess-a/messages/stream", `{"text":"hello"}`, map[string]string{
		"X-Mote-Web": "1", "Origin": "http://evil.example",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin stream write status = %d", w.Code)
	}

	w = c.write(http.MethodPost, "/api/ui/sessions/sess-a/messages/stream", `{"text":"hello"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("stream proxy = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	events := decodeProxySSE(t, w.Body.String())
	if len(events) < 3 {
		t.Fatalf("events = %+v", events)
	}
	if events[len(events)-1].Type != wire.StreamEventDone || events[len(events)-1].Response == nil {
		t.Fatalf("last event = %+v, want done", events[len(events)-1])
	}
	done := events[len(events)-1].Response
	if done.Content != "回声：hello" || len(done.Entries) != 4 {
		t.Errorf("done response = %+v", done)
	}
	var streamed string
	for _, ev := range events {
		if ev.Type == wire.StreamEventTextDelta {
			streamed += ev.Delta
		}
	}
	if streamed != "回声：hello" {
		t.Errorf("streamed text = %q", streamed)
	}
	// The proxy must call the Host streaming endpoint with its bearer token.
	found := false
	for _, ev := range host.eventsSnapshot() {
		if ev.Method == http.MethodPost && ev.Path == "/api/v1/sessions/sess-a/messages/stream" {
			found = true
			if ev.Auth != "Bearer "+hostSecret || !strings.Contains(ev.Body, `"text":"hello"`) {
				t.Errorf("host stream request = %+v", ev)
			}
		}
	}
	if !found {
		t.Error("Host streaming endpoint was not called")
	}
}

func TestWebUIStreamingProxyValidationAndErrorEvent(t *testing.T) {
	host := newFakeHost(t)
	host.seedSession("sess-a", "Stream session")
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	w := c.write(http.MethodPost, "/api/ui/sessions/sess-a/messages/stream", `{"text":"   "}`)
	if w.Code != http.StatusBadRequest || responseErrorCode(t, w) != "BAD_REQUEST" {
		t.Fatalf("blank text stream = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("pre-stream validation Content-Type = %q", ct)
	}

	// Inject a Host failure on the stream route. The proxy has already sent SSE
	// headers, so the failure must arrive as a redacted terminal error event.
	host.failRoute(http.MethodPost, "/api/v1/sessions/sess-a/messages/stream",
		failure.New(failure.Internal, "upstream failed with token "+hostSecret))
	w = c.write(http.MethodPost, "/api/ui/sessions/sess-a/messages/stream", `{"text":"hello"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("error stream status = %d %s", w.Code, w.Body.String())
	}
	events := decodeProxySSE(t, w.Body.String())
	if len(events) == 0 || events[len(events)-1].Type != wire.StreamEventError {
		t.Fatalf("events = %+v, want terminal error", events)
	}
	e := events[len(events)-1].Error
	if e == nil || e.Code != failure.Internal || !strings.Contains(e.Message, "upstream failed") {
		t.Errorf("error event = %+v", e)
	}
	if strings.Contains(w.Body.String(), hostSecret) {
		t.Error("error event leaked the Host bearer token")
	}
	for _, ev := range events {
		if ev.Type == wire.StreamEventDone {
			t.Error("done event must not follow an error")
		}
	}

	// Unknown session also arrives as an error event after the stream opens,
	// or as a JSON error before if the Host answers before headers; accept
	// either as long as it is surfaced clearly and never hangs.
	w = c.write(http.MethodPost, "/api/ui/sessions/nope/messages/stream", `{"text":"hello"}`)
	if w.Code == http.StatusOK {
		events = decodeProxySSE(t, w.Body.String())
		if len(events) == 0 || events[len(events)-1].Type != wire.StreamEventError {
			t.Errorf("unknown session events = %+v", events)
		}
	} else if w.Code != http.StatusNotFound {
		t.Errorf("unknown session status = %d", w.Code)
	}
}

func TestWebUIConfigStreamingRoundTrip(t *testing.T) {
	host := newFakeHost(t)
	h := newHandler(browserKey, apiclient.New(host.srv.URL, hostSecret))
	c := newWebClient(t, h)

	w := c.get("/api/ui/config")
	if w.Code != http.StatusOK {
		t.Fatalf("GET config = %d", w.Code)
	}
	var cfg wire.ConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if !cfg.Streaming {
		t.Fatal("default config streaming = false, want true")
	}
	body := `{"base_url":"https://llm.example.test/v1","model":"test-model","streaming":false}`
	w = c.write(http.MethodPut, "/api/ui/config", body)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT config = %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Streaming {
		t.Error("PUT streaming=false did not turn streaming off")
	}
	// Omitting streaming keeps the stored false.
	body = `{"base_url":"https://llm.example.test/v1","model":"test-model"}`
	w = c.write(http.MethodPut, "/api/ui/config", body)
	_ = json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.Streaming {
		t.Error("omitting streaming cleared stored false")
	}
}
