package host

import (
	"errors"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/approval"
	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/wire"
)

// handleGetApproval reports the active turn's pending approval for a session.
// No active turn (or an active turn that isn't waiting) returns {"pending":null}.
func (a *api) handleGetApproval(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := a.store.GetSession(r.Context(), id); err != nil {
			writeFailure(w, err)
			return
		}
		var pending *wire.ApprovalRequest
		if t := a.currentTurn(id); t != nil && t.gate != nil {
			if p := t.gate.Pending(); p != nil {
				pending = wireApproval(p)
			}
		}
		writeJSON(w, http.StatusOK, wire.ApprovalResponse{Pending: pending})
	}
}

// handleDecideApproval resolves the pending request with a matching unique id.
// It responds 200 on the single accepted decision and 409 for no pending
// request, a stale/unknown id, or a gate that has already closed.
func (a *api) handleDecideApproval(id string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in wire.ApprovalDecisionRequest
		if err := decodeJSON(r, &in); err != nil {
			writeFailure(w, err)
			return
		}
		if strings.TrimSpace(in.ID) == "" || in.Approve == nil {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "id and approve (boolean) are required"))
			return
		}
		if _, err := a.store.GetSession(r.Context(), id); err != nil {
			writeFailure(w, err)
			return
		}
		t := a.currentTurn(id)
		if t == nil || t.gate == nil {
			writeError(w, http.StatusConflict, failure.New(failure.Conflict, "no pending approval for this session"))
			return
		}
		err := t.gate.Decide(in.ID, *in.Approve)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, wire.ApprovalDecisionResponse{OK: true, ID: in.ID, Approve: *in.Approve})
		case errors.Is(err, approval.ErrNoPending), errors.Is(err, approval.ErrStaleID), errors.Is(err, approval.ErrGateClosed):
			writeError(w, http.StatusConflict, failure.New(failure.Conflict, "%v", err))
		default:
			writeFailure(w, err)
		}
	}
}

// currentTurn returns the active turn for sessionID, or nil.
func (a *api) currentTurn(id string) *activeTurn {
	a.turnsMu.Lock()
	defer a.turnsMu.Unlock()
	return a.activeTurns[id]
}

func wireApproval(p *approval.Request) *wire.ApprovalRequest {
	if p == nil {
		return nil
	}
	return &wire.ApprovalRequest{
		ID:          p.ID,
		Tool:        p.Tool,
		Description: p.Description,
		Action:      p.Action,
		Target:      p.Target,
		Reason:      p.Reason,
		Workspace:   p.Workspace,
	}
}
