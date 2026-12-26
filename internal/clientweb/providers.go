package clientweb

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/llm/modellist"
	"github.com/qeggs-dev/mote/internal/wire"
)

// providerProxyTimeout bounds one browser provider-management request relayed
// to the Host. Provider changes are small settings writes plus persistence.
const providerProxyTimeout = 15 * time.Second

// providerResource parses the escaped path segment after /api/ui/ as
// providers/{id} or providers/{id}/activate and returns the decoded id and
// the trailing action (empty for the profile itself). It mirrors the Host
// /api/v1/providers route shape without touching the Host implementation.
func providerResource(escaped string) (id, action string, ok bool) {
	rest, found := strings.CutPrefix(escaped, "providers/")
	if !found {
		return "", "", false
	}
	idPart, tail, hasTail := strings.Cut(rest, "/")
	if idPart == "" {
		return "", "", false
	}
	decoded, err := url.PathUnescape(idPart)
	if err != nil || decoded == "" {
		return "", "", false
	}
	if !hasTail {
		return decoded, "", true
	}
	if tail == "activate" {
		return decoded, tail, true
	}
	return "", "", false
}

// writeProviderError relays a Host provider error to the browser. It is the
// same redaction contract as model discovery: the Host never echoes API keys,
// and as defense in depth a submitted key is stripped from any error text.
func (h *webHandler) writeProviderError(w http.ResponseWriter, err error, submittedKey string) {
	e := h.safeError(err)
	if key := strings.TrimSpace(submittedKey); key != "" {
		e.Message = modellist.Redact(e.Message, key)
	}
	writeAPIError(w, statusForHostError(err), e)
}

func (h *webHandler) handleListProviders(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), providerProxyTimeout)
	defer cancel()
	out, err := h.api.ListProviders(ctx)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if out.Providers == nil {
		out.Providers = []wire.LLMProvider{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *webHandler) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in wire.ProviderRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerProxyTimeout)
	defer cancel()
	out, err := h.api.CreateProvider(ctx, in)
	if err != nil {
		h.writeProviderError(w, err, in.APIKey)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (h *webHandler) handleUpdateProvider(w http.ResponseWriter, r *http.Request, id string) {
	var in wire.ProviderRequest
	if !decodeAPIBody(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerProxyTimeout)
	defer cancel()
	out, err := h.api.UpdateProvider(ctx, id, in)
	if err != nil {
		h.writeProviderError(w, err, in.APIKey)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *webHandler) handleDeleteProvider(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), providerProxyTimeout)
	defer cancel()
	out, err := h.api.DeleteProvider(ctx, id)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	if out.Providers == nil {
		out.Providers = []wire.LLMProvider{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *webHandler) handleActivateProvider(w http.ResponseWriter, r *http.Request, id string) {
	ctx, cancel := context.WithTimeout(r.Context(), providerProxyTimeout)
	defer cancel()
	out, err := h.api.ActivateProvider(ctx, id)
	if err != nil {
		h.writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
