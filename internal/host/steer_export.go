package host

import (
	"net/http"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

const maxSteerQueue = 32

func (a *api) registerTurn(sessionID string) *activeTurn {
	t := &activeTurn{steer: make(chan string, maxSteerQueue), gate: approval.NewGate(a.workdir)}
	a.turnsMu.Lock()
	a.activeTurns[sessionID] = t
	a.turnsMu.Unlock()
	return t
}

func (a *api) unregisterTurn(sessionID string, t *activeTurn) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.gate.Close()
	a.turnsMu.Lock()
	if a.activeTurns[sessionID] == t {
		delete(a.activeTurns, sessionID)
	}
	a.turnsMu.Unlock()
}

func (a *api) queueSteer(sessionID, text string) bool {
	a.turnsMu.Lock()
	t := a.activeTurns[sessionID]
	a.turnsMu.Unlock()
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	select {
	case t.steer <- text:
		return true
	default:
		return false
	}
}

func (a *api) handleSteer(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in wire.SteerRequest
		if err := decodeJSON(r, &in); err != nil {
			writeFailure(w, err)
			return
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
			return
		}
		ctx := r.Context()
		if _, err := a.store.GetSession(ctx, id); err != nil {
			writeFailure(w, err)
			return
		}
		if !a.queueSteer(id, text) {
			writeError(w, http.StatusConflict, failure.New(failure.Conflict, "no active turn is accepting steer messages for this session"))
			return
		}
		writeJSON(w, http.StatusAccepted, wire.SteerResponse{Accepted: true})
	}
}

func (a *api) handleExport(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		sess, err := a.store.GetSession(ctx, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		entries, err := a.store.ListLog(ctx, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
		if entries == nil {
			entries = []sessionlog.Entry{}
		}
		out := wire.SessionExport{
			Format: "mote-session-log", Version: 1,
			ExportedAt: time.Now().UTC().Format(time.RFC3339),
			Session:    sess, Entries: entries,
		}
		writeJSON(w, http.StatusOK, out)
	}
}
