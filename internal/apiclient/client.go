// Package apiclient is the small HTTP client shared by Starter and the built-in Clients.
package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/store"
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
		HTTP:     &http.Client{Timeout: 2 * time.Minute},
	}
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) request(ctx context.Context, method, path string, protected bool, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return failure.Wrap(failure.Internal, err, "encode host request")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return failure.Wrap(failure.HostUnreachable, err, "build host request")
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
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
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return failure.Wrap(failure.HostUnreachable, err, "read host response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if e, ok := failure.ParseJSON(bodyBytes); ok {
			return e
		}
		msg := strings.TrimSpace(string(bodyBytes))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return failure.New(failure.Internal, "host %s %s responded %d: %s", method, path, resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(bodyBytes, out); err != nil {
			return failure.Wrap(failure.Internal, err, "decode host %s response", path)
		}
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, protected bool, out any) error {
	return c.request(ctx, method, path, protected, nil, out)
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

// GetConfig reads the redacted LLM configuration.
func (c *Client) GetConfig(ctx context.Context) (wire.ConfigResponse, error) {
	var out wire.ConfigResponse
	err := c.do(ctx, http.MethodGet, "/api/v1/config", true, &out)
	return out, err
}

// UpdateConfig writes LLM settings. An empty APIKey leaves the stored key intact.
func (c *Client) UpdateConfig(ctx context.Context, cfg wire.ConfigUpdateRequest) (wire.ConfigResponse, error) {
	var out wire.ConfigResponse
	err := c.request(ctx, http.MethodPut, "/api/v1/config", true, cfg, &out)
	return out, err
}

// ListModels asks the Host to fetch the provider's model catalog. An empty
// APIKey lets the Host reuse the saved key only when base_url and protocol
// match the saved configuration.
func (c *Client) ListModels(ctx context.Context, in wire.ModelListRequest) (wire.ModelListResponse, error) {
	var out wire.ModelListResponse
	err := c.request(ctx, http.MethodPost, "/api/v1/config/models", true, in, &out)
	return out, err
}

// ListSessions returns sessions in most-recently-updated order.
func (c *Client) ListSessions(ctx context.Context) ([]store.Session, error) {
	var out wire.SessionListResponse
	if err := c.do(ctx, http.MethodGet, "/api/v1/sessions", true, &out); err != nil {
		return nil, err
	}
	return out.Sessions, nil
}

// CreateSession creates an empty conversation.
func (c *Client) CreateSession(ctx context.Context, title string) (store.Session, error) {
	var out wire.SessionResponse
	in := wire.CreateSessionRequest{Title: title}
	err := c.request(ctx, http.MethodPost, "/api/v1/sessions", true, in, &out)
	return out.Session, err
}

// ListMessages returns the session and its persisted messages in sequence order.
func (c *Client) ListMessages(ctx context.Context, sessionID string) (wire.MessageListResponse, error) {
	var out wire.MessageListResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/messages"
	err := c.do(ctx, http.MethodGet, path, true, &out)
	return out, err
}

// SendMessage runs one agent turn and returns the assistant result and history.
func (c *Client) SendMessage(ctx context.Context, sessionID, text string) (wire.SendMessageResponse, error) {
	var out wire.SendMessageResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/messages"
	err := c.request(ctx, http.MethodPost, path, true, wire.SendMessageRequest{Text: text}, &out)
	return out, err
}

// SteerMessage injects a user message into an active turn (202 Accepted).
func (c *Client) SteerMessage(ctx context.Context, sessionID, text string) (wire.SteerResponse, error) {
	var out wire.SteerResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/steer"
	err := c.request(ctx, http.MethodPost, path, true, wire.SteerRequest{Text: text}, &out)
	return out, err
}

// ApprovalPollTimeout is the per-request timeout clients should apply to a
// pending-approval poll when their context has no earlier deadline.
const ApprovalPollTimeout = 5 * time.Second

// GetApproval reads the active turn's pending approval for sessionID. The
// Host returns {"pending":null} when there is no pending request.
func (c *Client) GetApproval(ctx context.Context, sessionID string) (wire.ApprovalResponse, error) {
	var out wire.ApprovalResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/approval"
	err := c.do(ctx, http.MethodGet, path, true, &out)
	return out, err
}

// DecideApproval posts approve/reject for the pending approval identified by
// id. A stale id or no pending request is the Host CONFLICT error (HTTP 409).
func (c *Client) DecideApproval(ctx context.Context, sessionID, id string, approve bool) (wire.ApprovalDecisionResponse, error) {
	var out wire.ApprovalDecisionResponse
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/approval"
	answer := approve
	err := c.request(ctx, http.MethodPost, path, true, wire.ApprovalDecisionRequest{ID: id, Approve: &answer}, &out)
	return out, err
}

// ApprovalContext bounds an approval poll/decision call with the standard
// per-request timeout unless the parent already has an earlier deadline.
func ApprovalContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, ApprovalPollTimeout)
}

// ExportSession reads the portable session-log export document.
func (c *Client) ExportSession(ctx context.Context, sessionID string) (wire.SessionExport, error) {
	var out wire.SessionExport
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/export"
	err := c.do(ctx, http.MethodGet, path, true, &out)
	return out, err
}

// UpdatePassword sets, changes or removes the Host lock password.
func (c *Client) UpdatePassword(ctx context.Context, in wire.PasswordUpdateRequest) (wire.PasswordResponse, error) {
	var out wire.PasswordResponse
	err := c.request(ctx, http.MethodPut, "/api/v1/security/password", true, in, &out)
	return out, err
}

// Lock switches the Host into the locked state and encrypts its database.
func (c *Client) Lock(ctx context.Context) (wire.LockResponse, error) {
	var out wire.LockResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/lock", true, &out)
	return out, err
}

// Unlock verifies the password, decrypts the database and resumes the Host.
func (c *Client) Unlock(ctx context.Context, password string) (wire.UnlockResponse, error) {
	var out wire.UnlockResponse
	err := c.request(ctx, http.MethodPost, "/api/v1/unlock", true, wire.UnlockRequest{Password: password}, &out)
	return out, err
}

// DebugString describes the client without exposing its bearer token.
func (c *Client) DebugString() string {
	return fmt.Sprintf("mote client %s (%s)", c.BaseURL, c.Protocol)
}
