// Package apiclient is the small HTTP client shared by Starter and the built-in Clients.
package apiclient

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/version"
	"github.com/qeggs-dev/mote/internal/wire"
)

// Client talks to one Host. Token is empty for unauthenticated /version calls.
type Client struct {
	BaseURL  string
	Token    string
	Protocol version.Protocol
	HTTP     *http.Client
}

// New builds a client for baseURL. The client begins with the protocol version
// of this binary; a custom client can set Protocol before handshaking.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		Token:    token,
		Protocol: version.Current,
		HTTP:     &http.Client{Timeout: 10 * time.Second},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) do(ctx context.Context, method, path string, protected bool, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, nil)
	if err != nil {
		return failure.Wrap(failure.HostUnreachable, err, "build host request")
	}
	if protected {
		if c.Token == "" {
			return failure.New(failure.EnvMissing, "host token is not configured")
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set(wire.ProtocolHeader, c.Protocol.String())
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return failure.Wrap(failure.HostUnreachable, ctx.Err(), "request host %s %s", method, path)
		}
		return failure.Wrap(failure.HostUnreachable, err, "request host %s %s", method, path)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return failure.Wrap(failure.HostUnreachable, err, "read host response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e, ok := failure.ParseJSON(body); ok {
			return e
		}
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return failure.New(failure.Internal, "host %s %s responded %d: %s", method, path, resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return failure.Wrap(failure.Internal, err, "decode host %s response", path)
		}
	}
	return nil
}

// Version reads the unauthenticated /version document.
func (c *Client) Version(ctx context.Context) (wire.VersionResponse, error) {
	var v wire.VersionResponse
	err := c.do(ctx, http.MethodGet, "/version", false, &v)
	return v, err
}

// Handshake fetches /version and checks whether this client can use the host.
func (c *Client) Handshake(ctx context.Context) (wire.VersionResponse, error) {
	v, err := c.Version(ctx)
	if err != nil {
		return v, err
	}
	if err := version.Compatible(v.Protocol, c.Protocol); err != nil {
		return v, failure.New(failure.ProtocolIncompatible, "%v", err)
	}
	return v, nil
}

// Status reads the authenticated host status document.
func (c *Client) Status(ctx context.Context) (wire.StatusResponse, error) {
	var st wire.StatusResponse
	err := c.do(ctx, http.MethodGet, "/api/v1/status", true, &st)
	return st, err
}

// Shutdown asks the host to stop gracefully. A 2xx response is success.
func (c *Client) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/api/v1/shutdown", true, nil)
}

// DebugString describes the client without exposing its bearer token.
func (c *Client) DebugString() string {
	return fmt.Sprintf("mote client %s (%s)", c.BaseURL, c.Protocol)
}
