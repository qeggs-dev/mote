// Package modellist shares the HTTP, redaction and normalization helpers used
// by the LLM providers' model-catalog endpoints. Every supported provider lists
// models with a GET to a provider-specific URL and authentication header; only
// the URL shape, headers and response decoding live in each provider package.
package modellist

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

const (
	// maxResponseBody bounds a model catalog response (a few hundred kilobytes
	// in practice), so a misbehaving endpoint cannot exhaust Host memory.
	maxResponseBody = 4 << 20
	// maxErrorBody mirrors the chat providers' bounded upstream error preview.
	maxErrorBody = 2048
)

// HTTPError is a non-2xx provider response. StatusCode is the upstream status;
// Message is a bounded preview whose secret material is already redacted.
type HTTPError struct {
	StatusCode int
	Message    string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message) }

// DefaultClient returns an HTTP client that refuses redirects. Provider API
// keys travel in headers and Go only strips Authorization across redirects, so
// following a redirect could replay x-api-key / x-goog-api-key to another
// origin. Model discovery treats a 3xx response as a failure instead.
func DefaultClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Client returns the caller-supplied test/embedding client or the safe default.
func Client(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return DefaultClient()
}

// Redact replaces every non-empty secret in text with a fixed marker.
func Redact(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

// Fetch performs one authenticated GET and returns the body. A non-2xx status
// becomes an *HTTPError whose body preview is truncated and redacted. Network
// errors are redacted as well; when the context itself ended its error is
// returned so callers can distinguish timeout from an upstream failure.
func Fetch(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, secrets ...string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid request: %s", Redact(err.Error(), secrets...))
	}
	req.Header.Set("Accept", "application/json")
	for name, value := range headers {
		if value != "" {
			req.Header.Set(name, value)
		}
	}
	resp, err := Client(client).Do(req)
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("request failed: %s", Redact(err.Error(), secrets...))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody+1))
		truncated := len(body) > maxErrorBody
		if truncated {
			body = body[:maxErrorBody]
		}
		msg := strings.TrimSpace(strings.ToValidUTF8(string(body), ""))
		msg = Redact(msg, secrets...)
		if truncated {
			msg += "... (truncated)"
		}
		if msg == "" {
			if statusText := http.StatusText(resp.StatusCode); statusText != "" {
				msg = statusText
			} else {
				msg = "empty response body"
			}
		}
		return nil, &HTTPError{StatusCode: resp.StatusCode, Message: msg}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("read response: %s", Redact(err.Error(), secrets...))
	}
	if len(body) > maxResponseBody {
		return nil, fmt.Errorf("response too large")
	}
	return body, nil
}

// Clean trims model ids, removes empty values and duplicates, redacts any
// accidental secret echo, and returns the ids in deterministic sorted order.
func Clean(models []string, secrets ...string) []string {
	seen := make(map[string]bool, len(models))
	out := make([]string, 0, len(models))
	for _, model := range models {
		model = strings.TrimSpace(Redact(model, secrets...))
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	sort.Strings(out)
	return out
}
