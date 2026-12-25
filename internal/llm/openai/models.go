package openai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qeggs-dev/mote/internal/llm/modellist"
)

// ListModels fetches the OpenAI-compatible model catalog at
// {base_url}/models. The base URL keeps any version path it already carries
// (for example https://api.example.test/v1) and trailing slashes are ignored.
// Authentication uses the same bearer header as chat completions.
func ListModels(ctx context.Context, cfg Config) ([]string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("openai: base URL is required")
	}
	headers := map[string]string{}
	if cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + cfg.APIKey
	}
	body, err := modellist.Fetch(ctx, modellist.Client(cfg.HTTPClient), baseURL+"/models", headers, cfg.APIKey)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, errors.New("invalid JSON response")
	}
	ids := make([]string, 0, len(decoded.Data))
	for _, item := range decoded.Data {
		ids = append(ids, item.ID)
	}
	return modellist.Clean(ids, cfg.APIKey), nil
}
