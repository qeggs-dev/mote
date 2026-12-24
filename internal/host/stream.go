package host

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/agent"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// sendMessageStream is the Server-Sent Events variant of sendMessage. Request
// validation and session lookup errors are returned as ordinary JSON HTTP
// errors before any SSE bytes are written. Once the 200 text/event-stream
// response has started, every failure is delivered as a terminal `error`
// event carrying the same failure envelope the JSON API would use. A
// successful turn ends with a `done` event whose response field is the full
// wire.SendMessageResponse.
//
// The stream shares runTurn with the legacy endpoint, so turnMu serialization,
// per-session active turn registration, steering via /steer, approval polling
// via /approval and cleanup on disconnect behave identically. The model's
// per-model streaming setting still applies: when it is false the turn runs
// non-streaming and only step and done events are emitted.
func (a *api) sendMessageStream(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in wire.SendMessageRequest
		if err := decodeJSON(r, &in); err != nil {
			writeFailure(w, err)
			return
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
			return
		}
		if _, err := a.store.GetSession(r.Context(), id); err != nil {
			writeFailure(w, err)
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
		// Establish the SSE stream immediately, even while the turn waits for
		// the global turn lock or the first token.
		_, _ = io.WriteString(w, ": stream-open\n\n")
		flush()

		resp, err := a.runTurn(w, r, id, text, true, func(ev agent.Event) {
			writeEvent(agentEventToWire(ev))
		})
		if err != nil {
			if r.Context().Err() != nil {
				// Client disconnected: the turn context was cancelled, the
				// turn was unregistered and its approval gate closed.
				return
			}
			writeEvent(wire.StreamEvent{Type: wire.StreamEventError, Error: failure.As(err)})
			return
		}
		writeEvent(wire.StreamEvent{Type: wire.StreamEventDone, Response: &resp})
	}
}

func agentEventToWire(ev agent.Event) wire.StreamEvent {
	return wire.StreamEvent{
		Type:         string(ev.Type),
		Step:         ev.Step,
		Index:        ev.Index,
		Delta:        ev.Delta,
		CallID:       ev.CallID,
		Name:         ev.Name,
		Arguments:    ev.Arguments,
		Content:      ev.Content,
		IsError:      ev.IsError,
		FinishReason: ev.FinishReason,
	}
}
