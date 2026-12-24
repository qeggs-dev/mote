package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

func writeSSEChunks(t *testing.T, w http.ResponseWriter, chunks []string) {
	t.Helper()
	fl, _ := w.(http.Flusher)
	for _, c := range chunks {
		if _, err := io.WriteString(w, c); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
	}
}

func sseFrame(ev wire.StreamEvent) string {
	data, _ := json.Marshal(ev)
	return "event: " + ev.Type + "\ndata: " + string(data) + "\n\n"
}

func TestSendMessageStreamDeliversEventsAndReturnsDoneResponse(t *testing.T) {
	done := wire.SendMessageResponse{Content: "Hello world", Steps: 1}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions/sess-1/messages/stream" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get(wire.ProtocolHeader) != version.Current.String() {
			t.Errorf("auth/protocol headers missing")
		}
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		var in wire.SendMessageRequest
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &in); err != nil || in.Text != "hi" {
			t.Errorf("body = %s (%v)", body, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		payload := ": stream-open\n\n" +
			sseFrame(wire.StreamEvent{Type: wire.StreamEventStepStarted, Step: 1}) +
			sseFrame(wire.StreamEvent{Type: wire.StreamEventReasoningDelta, Step: 1, Delta: "think"}) +
			sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "Hel"}) +
			sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Step: 1, Delta: "lo"}) +
			sseFrame(wire.StreamEvent{Type: wire.StreamEventDone, Response: &done})
		// Split at awkward boundaries so the SSE reader must reassemble lines.
		for i := 0; i < len(payload); i += 11 {
			end := i + 11
			if end > len(payload) {
				end = len(payload)
			}
			writeSSEChunks(t, w, []string{payload[i:end]})
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	var got []string
	resp, err := c.SendMessageStream(context.Background(), "sess-1", "hi", func(ev wire.StreamEvent) error {
		got = append(got, ev.Type)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != "Hello world" || resp.Steps != 1 {
		t.Fatalf("response = %+v", resp)
	}
	want := []string{wire.StreamEventStepStarted, wire.StreamEventReasoningDelta, wire.StreamEventTextDelta, wire.StreamEventTextDelta}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("events = %v, want %v", got, want)
	}
}

func TestSendMessageStreamErrors(t *testing.T) {
	t.Run("error event", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSEChunks(t, w, []string{
				sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "partial"}),
				sseFrame(wire.StreamEvent{Type: wire.StreamEventError, Error: failure.New(failure.Internal, "provider exploded")}),
			})
		}))
		defer srv.Close()
		c := New(srv.URL, "tok")
		var events int
		_, err := c.SendMessageStream(context.Background(), "s", "hi", func(ev wire.StreamEvent) error { events++; return nil })
		if err == nil || failure.CodeOf(err) != failure.Internal || !strings.Contains(err.Error(), "provider exploded") {
			t.Fatalf("err = %v", err)
		}
		if events != 1 {
			t.Errorf("events before error = %d", events)
		}
	})
	t.Run("non-2xx JSON error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"BAD_REQUEST","message":"text is required"}}`)
		}))
		defer srv.Close()
		c := New(srv.URL, "tok")
		_, err := c.SendMessageStream(context.Background(), "s", "", nil)
		if err == nil || failure.CodeOf(err) != failure.BadRequest {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("EOF before done", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSEChunks(t, w, []string{sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "cut"})})
		}))
		defer srv.Close()
		c := New(srv.URL, "tok")
		_, err := c.SendMessageStream(context.Background(), "s", "hi", nil)
		if err == nil || !strings.Contains(err.Error(), "before done") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("callback error stops reading", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSEChunks(t, w, []string{sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "x"})})
			<-r.Context().Done()
		}))
		defer srv.Close()
		c := New(srv.URL, "tok")
		stop := errors.New("stop callback")
		_, err := c.SendMessageStream(context.Background(), "s", "hi", func(ev wire.StreamEvent) error { return stop })
		if err == nil || !strings.Contains(err.Error(), "stop callback") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("context cancellation", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, sseFrame(wire.StreamEvent{Type: wire.StreamEventTextDelta, Delta: "one"}))
			if fl != nil {
				fl.Flush()
			}
			<-r.Context().Done()
		}))
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		c := New(srv.URL, "tok")
		_, err := c.SendMessageStream(ctx, "s", "hi", func(ev wire.StreamEvent) error {
			cancel()
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("err = %v", err)
		}
	})
}
