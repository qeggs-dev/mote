// Package gemini implements a non-streaming Google Gemini generateContent provider.
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

const (
	defaultAPIVersion = "v1beta"
	maxErrorBody      = 2048
)

// Config configures a Provider.
type Config struct {
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
	HTTPClient      *http.Client
}

// Provider calls a Gemini generateContent endpoint.
type Provider struct {
	cfg    Config
	client *http.Client
}

var _ llm.Provider = (*Provider)(nil)

// New constructs a Provider. A nil HTTPClient uses http.DefaultClient.
func New(cfg Config) *Provider {
	client := cfg.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	return &Provider{cfg: cfg, client: client}
}

// Chat sends one non-streaming generateContent request.
func (p *Provider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", err)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(p.cfg.BaseURL), "/")
	if baseURL == "" {
		return llm.Response{}, errors.New("gemini: base URL is required")
	}
	model := req.Model
	if model == "" {
		model = p.cfg.Model
	}
	if model == "" {
		return llm.Response{}, errors.New("gemini: model is required")
	}

	payload, err := buildGenerateContentRequest(p.cfg.ReasoningEffort, req)
	if err != nil {
		return llm.Response{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("gemini: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, generateContentEndpoint(baseURL, model), bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("gemini: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	// The API key travels only in the header, never in the URL.
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("x-goog-api-key", p.cfg.APIKey)
	}

	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("gemini: request failed: %s", redactSecret(err.Error(), p.cfg.APIKey))
	}
	defer httpResp.Body.Close()

	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", err)
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return llm.Response{}, p.statusError(httpResp)
	}

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("gemini: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("gemini: read response: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: %w", err)
	}

	var decoded generateContentResponse
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return llm.Response{}, fmt.Errorf("gemini: decode response: %w", err)
	}
	return decoded.llmResponse()
}

// normalizeBaseURL accepts the bare API host or a base that already carries a
// v1beta or v1 path. A bare host gets the v1beta default.
func normalizeBaseURL(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(baseURL, "/v1beta") || strings.HasSuffix(baseURL, "/v1") {
		return baseURL
	}
	return baseURL + "/" + defaultAPIVersion
}

// generateContentEndpoint builds the endpoint, escaping the model as one path
// segment. Colons introduced by the method suffix are not part of the model.
func generateContentEndpoint(baseURL, model string) string {
	return normalizeBaseURL(baseURL) + "/models/" + url.PathEscape(model) + ":generateContent"
}

// streamGenerateContentEndpoint builds the SSE streaming endpoint. The API key
// never appears in the URL; callers send it in the x-goog-api-key header.
func streamGenerateContentEndpoint(baseURL, model string) string {
	return normalizeBaseURL(baseURL) + "/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
}

// statusError formats a non-2xx response without ever exposing the API key.
func (p *Provider) statusError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody+1))
	truncated := len(body) > maxErrorBody
	if truncated {
		body = body[:maxErrorBody]
	}
	msg := strings.TrimSpace(strings.ToValidUTF8(string(body), ""))
	msg = redactSecret(msg, p.cfg.APIKey)
	if truncated {
		msg += "... (truncated)"
	}
	if msg == "" {
		if s := http.StatusText(resp.StatusCode); s != "" {
			msg = s
		} else {
			msg = "empty response body"
		}
	}
	return fmt.Errorf("gemini: HTTP %d: %s", resp.StatusCode, msg)
}

func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}
