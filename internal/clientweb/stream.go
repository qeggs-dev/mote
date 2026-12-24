package clientweb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// handleSendMessageStream proxies one streaming turn from the Host to the
// browser as Server-Sent Events. It uses the same cookie authentication and
// X-Mote-Web same-origin check as every other browser write. Request
// validation happens before SSE headers are sent, so malformed requests keep
// ordinary JSON error responses. Once the stream is open, errors are relayed
// as terminal `error` events with the Host bearer token redacted. When the
// browser disconnects, r.Context is cancelled and the upstream Host request is
// aborted, which cancels the turn.
func (h *webHandler) handleSendMessageStream(w http.ResponseWriter, r *http.Request, id string) {
	var in sendMessageAPIRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	writeEvent := func(ev wire.StreamEvent) {
		data, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
		flush()
	}
	_, _ = io.WriteString(w, ": stream-open\n\n")
	flush()

	resp, err := h.api.SendMessageStream(r.Context(), id, text, func(ev wire.StreamEvent) error {
		// Re-marshal (rather than copying raw Host bytes) so Host-side secrets
		// cannot pass through unredacted even if an error payload contains one.
		if ev.Type == wire.StreamEventError {
			if ev.Error != nil {
				ev.Error = h.safeError(ev.Error)
			}
		}
		writeEvent(ev)
		return nil
	})
	if err != nil {
		if r.Context().Err() != nil || err == context.Canceled {
			return
		}
		writeEvent(wire.StreamEvent{Type: wire.StreamEventError, Error: h.safeError(err)})
		return
	}
	writeEvent(wire.StreamEvent{Type: wire.StreamEventDone, Response: &resp})
}
