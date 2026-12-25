package gemini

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
	modelsPageSize = 1000
	maxModelPages  = 20
)

// ListModels fetches the Gemini model catalog. normalizeBaseURL applies the
// same base URL rules as generateContent (a bare host gets /v1beta; an explicit
// /v1beta or /v1 suffix is kept), then /models is appended. The API key travels
// only in the x-goog-api-key header (never in the URL) and nextPageToken
// pagination is followed with pageSize=1000.
func ListModels(ctx context.Context, cfg Config) ([]string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("gemini: base URL is required")
	}
	endpoint := normalizeBaseURL(baseURL) + "/models"
	headers := map[string]string{}
	if cfg.APIKey != "" {
		headers["x-goog-api-key"] = cfg.APIKey
	}
	client := modellist.Client(cfg.HTTPClient)
	names := []string{}
	pageToken := ""
	for page := 0; page < maxModelPages; page++ {
		pageURL, err := geminiModelsURL(endpoint, pageToken)
		if err != nil {
			return nil, errors.New("invalid base URL")
		}
		body, err := modellist.Fetch(ctx, client, pageURL, headers, cfg.APIKey)
		if err != nil {
			return nil, err
		}
		var decoded struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(body, &decoded); err != nil {
			return nil, errors.New("invalid JSON response")
		}
		for _, model := range decoded.Models {
			names = append(names, strings.TrimPrefix(model.Name, "models/"))
		}
		if decoded.NextPageToken == "" || decoded.NextPageToken == pageToken {
			break
		}
		pageToken = decoded.NextPageToken
	}
	return modellist.Clean(names, cfg.APIKey), nil
}

func geminiModelsURL(endpoint, pageToken string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("pageSize", strconv.Itoa(modelsPageSize))
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
