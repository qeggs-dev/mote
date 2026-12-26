package apiclient

import (
	"context"
	"net/http"
	"net/url"

	"github.com/qeggs-dev/mote/internal/wire"
)

// ListProviders returns every configured provider profile and the active id.
func (c *Client) ListProviders(ctx context.Context) (wire.ProviderListResponse, error) {
	var out wire.ProviderListResponse
	err := c.do(ctx, http.MethodGet, "/api/v1/providers", true, &out)
	return out, err
}

// CreateProvider adds a provider profile. Activate selects it in the same call.
func (c *Client) CreateProvider(ctx context.Context, in wire.ProviderRequest) (wire.ProviderResponse, error) {
	var out wire.ProviderResponse
	err := c.request(ctx, http.MethodPost, "/api/v1/providers", true, in, &out)
	return out, err
}

// UpdateProvider updates a provider profile; empty APIKey keeps the saved key.
func (c *Client) UpdateProvider(ctx context.Context, id string, in wire.ProviderRequest) (wire.ProviderResponse, error) {
	var out wire.ProviderResponse
	err := c.request(ctx, http.MethodPut, "/api/v1/providers/"+url.PathEscape(id), true, in, &out)
	return out, err
}

// DeleteProvider removes a provider profile and returns the new list.
func (c *Client) DeleteProvider(ctx context.Context, id string) (wire.ProviderListResponse, error) {
	var out wire.ProviderListResponse
	err := c.do(ctx, http.MethodDelete, "/api/v1/providers/"+url.PathEscape(id), true, &out)
	return out, err
}

// ActivateProvider switches which provider profile the Host uses for new turns.
func (c *Client) ActivateProvider(ctx context.Context, id string) (wire.ProviderResponse, error) {
	var out wire.ProviderResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/providers/"+url.PathEscape(id)+"/activate", true, &out)
	return out, err
}
