package clientweb

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm/modellist"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	codeModelListFailed  failure.Code = "MODEL_LIST_FAILED"
	codeModelListTimeout failure.Code = "MODEL_LIST_TIMEOUT"
	codeModelListEmpty   failure.Code = "MODEL_LIST_EMPTY"

	modelListProxyTimeout = 30 * time.Second
)

// handleListModels proxies model discovery to the Host. The API key travels
// only in this same-origin request body and the Host request; it is never
// logged or echoed. As defense in depth the submitted key is redacted from a
// relayed error message and from any returned model id.
func (h *webHandler) handleListModels(w http.ResponseWriter, r *http.Request) {
	var in wire.ModelListRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), modelListProxyTimeout)
	defer cancel()
	resp, err := h.api.ListModels(ctx, in)
	if err != nil {
		e := h.safeError(err)
		if key := strings.TrimSpace(in.APIKey); key != "" {
			e.Message = modellist.Redact(e.Message, key)
		}
		writeAPIError(w, statusForHostError(err), e)
		return
	}
	if key := strings.TrimSpace(in.APIKey); key != "" {
		for i, model := range resp.Models {
			resp.Models[i] = modellist.Redact(model, key)
		}
	}
	if resp.Models == nil {
		resp.Models = []string{}
	}
	writeJSON(w, http.StatusOK, resp)
}
