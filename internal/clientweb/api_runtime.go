package clientweb

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sessionlog"
	"github.com/qeggs-dev/mote/internal/wire"
)

// handleSteerMessage queues an interjection for an in-flight Host turn.
func (h *webHandler) handleSteerMessage(w http.ResponseWriter, r *http.Request, id string) {
	var in sendMessageAPIRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "text is required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	resp, err := h.api.SteerMessage(ctx, id, text)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, resp)
}

// handleExportSession relays the portable JSON session log to the browser.
func (h *webHandler) handleExportSession(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	log, err := h.api.ExportSession(ctx, id)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if log.Entries == nil {
		log.Entries = []sessionlog.Entry{}
	}
	writeJSON(w, http.StatusOK, log)
}

// handleUpdatePassword sets, changes or removes the Host lock password.
func (h *webHandler) handleUpdatePassword(w http.ResponseWriter, r *http.Request) {
	var in wire.PasswordUpdateRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	resp, err := h.api.UpdatePassword(ctx, in)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleLock asks the Host to encrypt its database and enter the locked state.
func (h *webHandler) handleLock(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := h.api.Lock(ctx)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleUnlock verifies the password and resumes the locked Host.
func (h *webHandler) handleUnlock(w http.ResponseWriter, r *http.Request) {
	var in wire.UnlockRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, err := h.api.Unlock(ctx, in.Password)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGetApproval relays the active turn's pending approval to the browser.
func (h *webHandler) handleGetApproval(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	resp, err := h.api.GetApproval(ctx, id)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleDecideApproval posts the user's approve/reject decision for the
// pending approval id. Validation mirrors the Host: both id and approve are
// required, and conflicts (no pending request / stale id) map to HTTP 409.
func (h *webHandler) handleDecideApproval(w http.ResponseWriter, r *http.Request, id string) {
	var in wire.ApprovalDecisionRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.ID) == "" || in.Approve == nil {
		writeAPIError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "id and approve (boolean) are required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	resp, err := h.api.DecideApproval(ctx, id, in.ID, *in.Approve)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
