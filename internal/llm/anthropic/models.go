package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm/modellist"
)

const (
	modelsPageLimit = 1000
	maxModelPages   = 20
)

// ListModels fetches the Anthropic model catalog. The endpoint follows the
// same base URL rules as messagesEndpoint (bare host, /v1, /v1/messages or an
// explicit /v1/models URL), authenticates with x-api-key and the standard
// anthropic-version header, and follows has_more/last_id pagination.
func ListModels(ctx context.Context, cfg Config) ([]string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("anthropic: base URL is required")
	}
	endpoint := modelsEndpoint(baseURL)
	headers := map[string]string{"anthropic-version": anthropicVersion}
	if cfg.APIKey != "" {
		headers["x-api-key"] = cfg.APIKey
	}
	client := modellist.Client(cfg.HTTPClient)
	ids := []string{}
	afterID := ""
	for page := 0; page < maxModelPages; page++ {
		pageURL, err := withQuery(endpoint, map[string]string{
			"limit":    strconv.Itoa(modelsPageLimit),
			"after_id": afterID,
		})
		if err != nil {
			return nil, errors.New("invalid base URL")
		}
		body, err := modellist.Fetch(ctx, client, pageURL, headers, cfg.APIKey)
		if err != nil {
			return nil, err
		}
		var decoded struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(body, &decoded); err != nil {
			return nil, errors.New("invalid JSON response")
		}
		for _, item := range decoded.Data {
			ids = append(ids, item.ID)
		}
		if !decoded.HasMore || decoded.LastID == "" || decoded.LastID == afterID {
			break
		}
		afterID = decoded.LastID
	}
	return modellist.Clean(ids, cfg.APIKey), nil
}

// withQuery merges non-empty query parameters into endpoint without disturbing
// any existing query string.
func withQuery(endpoint string, params map[string]string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for name, value := range params {
		if value != "" {
			q.Set(name, value)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
