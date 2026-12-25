// Package anthropic implements a non-streaming Anthropic Messages API provider.
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm"
)

const (
	anthropicVersion = "2023-06-01"
	maxErrorBody     = 2048
)

// Config configures a Provider.
type Config struct {
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
	HTTPClient      *http.Client
}

// Provider calls an Anthropic Messages endpoint.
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

// Chat sends one non-streaming Messages API request.
func (p *Provider) Chat(ctx context.Context, req llm.Request) (llm.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", err)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(p.cfg.BaseURL), "/")
	if baseURL == "" {
		return llm.Response{}, errors.New("anthropic: base URL is required")
	}
	model := req.Model
	if model == "" {
		model = p.cfg.Model
	}
	if model == "" {
		return llm.Response{}, errors.New("anthropic: model is required")
	}

	payload, err := buildMessagesRequest(model, p.cfg.ReasoningEffort, req)
	if err != nil {
		return llm.Response{}, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, messagesEndpoint(baseURL), bytes.NewReader(body))
	if err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("x-api-key", p.cfg.APIKey)
	}

	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("anthropic: request failed: %s", redactSecret(err.Error(), p.cfg.APIKey))
	}
	defer httpResp.Body.Close()

	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", err)
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return llm.Response{}, p.statusError(httpResp)
	}

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return llm.Response{}, fmt.Errorf("anthropic: %w", ctxErr)
		}
		return llm.Response{}, fmt.Errorf("anthropic: read response: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: %w", err)
	}

	var decoded messagesResponse
	if err := json.Unmarshal(respBody, &decoded); err != nil {
		return llm.Response{}, fmt.Errorf("anthropic: decode response: %w", err)
	}
	return decoded.llmResponse()
}

// apiRoot normalizes an operator-supplied base URL to the /v1 API root. It
// accepts a bare host, a URL ending in /v1, the full /v1/messages endpoint or
// the full /v1/models endpoint. messagesEndpoint and modelsEndpoint both build
// on it so the accepted base URL shapes cannot diverge.
func apiRoot(baseURL string) string {
	switch {
	case strings.HasSuffix(baseURL, "/v1/messages"):
		return strings.TrimSuffix(baseURL, "/messages")
	case strings.HasSuffix(baseURL, "/v1/models"):
		return strings.TrimSuffix(baseURL, "/models")
	case strings.HasSuffix(baseURL, "/v1"):
		return baseURL
	default:
		return baseURL + "/v1"
	}
}

// messagesEndpoint normalizes an operator-supplied base URL to the Messages
// endpoint. It accepts a bare host, a URL ending in /v1, and the full endpoint.
func messagesEndpoint(baseURL string) string {
	return apiRoot(baseURL) + "/messages"
}

// modelsEndpoint normalizes the same accepted base URL shapes to the Models
// catalog endpoint.
func modelsEndpoint(baseURL string) string {
	return apiRoot(baseURL) + "/models"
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
	return fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, msg)
}

func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[REDACTED]")
}
