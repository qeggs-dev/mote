package apiclient

import (
	"context"
	"net/http"

	"github.com/qeggs-dev/mote/internal/wire"
)

// RegisterWebUI publishes this instance's browser login link on the Host. It
// replaces any previously registered link and returns the Host's current
// registration.
func (c *Client) RegisterWebUI(ctx context.Context, webURL string) (wire.WebUIResponse, error) {
	var out wire.WebUIResponse
	err := c.request(ctx, http.MethodPut, "/api/v1/webui", true, wire.WebUIURLRequest{URL: webURL}, &out)
	return out, err
}

// UnregisterWebUI asks the Host to clear this instance's registration. The URL
// is sent for compare-and-delete, so a stale WebUI cannot clear a newer link.
func (c *Client) UnregisterWebUI(ctx context.Context, webURL string) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/webui", true, wire.WebUIURLRequest{URL: webURL}, nil)
}

// GetWebUI reads the currently registered browser login link. Available is
// false when no WebUI Client has registered one for this Host instance.
func (c *Client) GetWebUI(ctx context.Context) (wire.WebUIResponse, error) {
	var out wire.WebUIResponse
	err := c.do(ctx, http.MethodGet, "/api/v1/webui", true, &out)
	return out, err
}
