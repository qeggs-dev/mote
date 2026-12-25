package host

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/llm/anthropic"
	"github.com/qeggs-dev/mote/internal/llm/gemini"
	"github.com/qeggs-dev/mote/internal/llm/modellist"
	"github.com/qeggs-dev/mote/internal/llm/openai"
	"github.com/qeggs-dev/mote/internal/wire"
)

const (
	defaultModelListTimeout = 20 * time.Second

	codeModelListFailed  failure.Code = "MODEL_LIST_FAILED"
	codeModelListTimeout failure.Code = "MODEL_LIST_TIMEOUT"
	codeModelListEmpty   failure.Code = "MODEL_LIST_EMPTY"
)

// ListModels fetches the provider's model catalog for the settings UI. It uses
// the caller-supplied API key, or safely reuses the saved key only when the
// requested base URL and protocol match the saved configuration. The key is
// never logged, returned or included in an error (upstream previews are
// truncated and redacted).
func (a *api) handleListModels(w http.ResponseWriter, r *http.Request) {
	var in wire.ModelListRequest
	if err := decodeJSON(r, &in); err != nil {
		writeFailure(w, err)
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if baseURL == "" {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url is required for model discovery"))
		return
	}
	if !validLLMBaseURL(baseURL) {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "base_url must be an http(s) URL with a host"))
		return
	}
	protocol := strings.ToLower(strings.TrimSpace(in.Protocol))
	if protocol == "" {
		protocol = llmProtocolOpenAI
	}
	if !validLLMProtocol(protocol) {
		writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "protocol must be openai, anthropic or gemini"))
		return
	}
	apiKey := strings.TrimSpace(in.APIKey)
	if apiKey == "" {
		saved, err := a.readLLMConfig(r.Context())
		if err != nil {
			writeFailure(w, err)
			return
		}
		if savesKeyForCatalog(saved, baseURL, protocol) {
			apiKey = saved.APIKey
		} else {
			writeError(w, http.StatusBadRequest, failure.New(failure.BadRequest, "api_key is required unless base_url and protocol match the saved configuration"))
			return
		}
	}

	timeout := a.modelsTimeout
	if timeout <= 0 {
		timeout = defaultModelListTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	models, err := listProviderModels(ctx, protocol, baseURL, apiKey)
	if err != nil {
		status := http.StatusBadGateway
		code := codeModelListFailed
		message := modellist.Redact(err.Error(), apiKey)
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
			status, code, message = http.StatusGatewayTimeout, codeModelListTimeout, "model list request timed out"
		case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			status, code, message = http.StatusBadGateway, codeModelListFailed, "model list request cancelled"
		}
		writeError(w, status, failure.New(code, "%s", message))
		return
	}
	if len(models) == 0 {
		writeError(w, http.StatusBadGateway, failure.New(codeModelListEmpty, "provider returned no models"))
		return
	}
	writeJSON(w, http.StatusOK, wire.ModelListResponse{Models: models})
}

// savesKeyForCatalog reports whether an empty request key may reuse the saved
// key: the saved key must exist, and the requested base URL (ignoring trailing
// slashes) and protocol must equal the saved configuration. This prevents a
// request from steering the saved key to another origin.
func savesKeyForCatalog(saved llmConfig, baseURL, protocol string) bool {
	if saved.APIKey == "" {
		return false
	}
	savedBase := strings.TrimRight(strings.TrimSpace(saved.BaseURL), "/")
	savedProtocol := strings.ToLower(strings.TrimSpace(saved.Protocol))
	if savedProtocol == "" {
		savedProtocol = llmProtocolOpenAI
	}
	return savedBase == baseURL && savedProtocol == protocol
}

func listProviderModels(ctx context.Context, protocol, baseURL, apiKey string) ([]string, error) {
	switch protocol {
	case llmProtocolOpenAI:
		return openai.ListModels(ctx, openai.Config{BaseURL: baseURL, APIKey: apiKey})
	case llmProtocolAnthropic:
		return anthropic.ListModels(ctx, anthropic.Config{BaseURL: baseURL, APIKey: apiKey})
	case llmProtocolGemini:
		return gemini.ListModels(ctx, gemini.Config{BaseURL: baseURL, APIKey: apiKey})
	default:
		return nil, failure.New(failure.BadRequest, "unsupported LLM protocol %q", protocol)
	}
}
