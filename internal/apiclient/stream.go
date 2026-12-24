package apiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/qeggs-dev/mote/internal/failure"
	"github.com/qeggs-dev/mote/internal/sse"
	"github.com/qeggs-dev/mote/internal/wire"
)

// SendMessageStream runs one agent turn through the Host's streaming SSE
// endpoint. Every non-terminal event is delivered to onEvent (which may be
// nil) in order; the final done event's SendMessageResponse is returned. The
// HTTP client's overall Timeout is disabled for this request because a turn
// can legitimately run much longer than a normal JSON request; cancellation is
// still driven by ctx.
func (c *Client) SendMessageStream(ctx context.Context, sessionID, text string, onEvent func(wire.StreamEvent) error) (wire.SendMessageResponse, error) {
	var out wire.SendMessageResponse
	payload, err := json.Marshal(wire.SendMessageRequest{Text: text})
	if err != nil {
		return out, failure.Wrap(failure.Internal, err, "encode host request")
	}
	path := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/messages/stream"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return out, failure.Wrap(failure.HostUnreachable, err, "build host request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if c.Token == "" {
		return out, failure.New(failure.EnvMissing, "host token is not configured")
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set(wire.ProtocolHeader, c.Protocol.String())

	httpClient := *c.httpClient()
	httpClient.Timeout = 0
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return out, failure.Wrap(failure.HostUnreachable, ctx.Err(), "request host POST %s", path)
		}
		return out, failure.Wrap(failure.HostUnreachable, err, "request host POST %s", path)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if e, ok := failure.ParseJSON(bodyBytes); ok {
			return out, e
		}
		msg := strings.TrimSpace(string(bodyBytes))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return out, failure.New(failure.Internal, "host POST %s responded %d: %s", path, resp.StatusCode, msg)
	}

	reader := sse.NewReader(resp.Body)
	for {
		ev, readErr := reader.Next()
		if errors.Is(readErr, io.EOF) {
			if ctx.Err() != nil {
				return out, failure.Wrap(failure.HostUnreachable, ctx.Err(), "stream host message")
			}
			return out, failure.New(failure.HostUnreachable, "host stream ended before done event")
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return out, failure.Wrap(failure.HostUnreachable, ctx.Err(), "read host stream")
			}
			return out, failure.Wrap(failure.HostUnreachable, readErr, "read host stream")
		}
		data := strings.TrimSpace(ev.Data)
		if data == "" {
			continue
		}
		var se wire.StreamEvent
		if err := json.Unmarshal([]byte(data), &se); err != nil {
			return out, failure.Wrap(failure.Internal, err, "decode host stream event")
		}
		if se.Type == "" {
			se.Type = ev.Name
		}
		switch se.Type {
		case wire.StreamEventDone:
			if se.Response == nil {
				return out, failure.New(failure.Internal, "host stream done event has no response")
			}
			return *se.Response, nil
		case wire.StreamEventError:
			if se.Error != nil {
				return out, se.Error
			}
			return out, failure.New(failure.Internal, "host reported a stream error")
		default:
			if onEvent != nil {
				if err := onEvent(se); err != nil {
					return out, err
				}
			}
		}
	}
}
