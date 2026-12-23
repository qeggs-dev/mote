package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// maxListToolsPages bounds tools/list pagination defensively.
	maxListToolsPages = 100
	// maxStderrTail is how much server stderr is kept for diagnostics.
	maxStderrTail = 64 << 10
)

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcErrorResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *RPCError       `json:"error"`
}

type rpcResponse struct {
	result json.RawMessage
	err    error
}

// lockedBuffer is a small concurrency-safe tail buffer used to retain the
// child process stderr without ever mixing it into the protocol stream.
type lockedBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		tail := make([]byte, b.limit)
		copy(tail, b.buf[len(b.buf)-b.limit:])
		b.buf = tail
	}
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// Client is a stdio MCP client. It is safe for concurrent requests, though
// servers usually process requests sequentially.
type Client struct {
	opts   Options
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stderr *lockedBuffer

	writeMu sync.Mutex

	mu         sync.Mutex
	pending    map[int64]chan rpcResponse
	readErr    error
	done       chan struct{}
	finishOnce sync.Once

	nextID atomic.Int64

	readerDone chan struct{}
	closeOnce  sync.Once

	initMu     sync.Mutex
	initResult *InitializeResult
}

// NewStdioClient starts the MCP server process described by opts and returns a
// client attached to its stdio. It does not perform the initialize handshake;
// call Initialize for that. ctx is only checked before the process starts.
// Close must be called to release the process and its pipes.
func NewStdioClient(ctx context.Context, opts Options) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(opts.Command) == "" {
		return nil, errors.New("mcp: command is required")
	}
	opts = withDefaults(opts)

	cmd := exec.Command(opts.Command, opts.Args...)
	cmd.Dir = opts.Dir
	if len(opts.Env) > 0 {
		cmd.Env = opts.Env
	} else {
		cmd.Env = os.Environ()
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: create stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp: create stdout pipe: %w", err)
	}
	stderr := &lockedBuffer{limit: maxStderrTail}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("mcp: start %q: %w", opts.Command, err)
	}
	c := &Client{
		opts:       opts,
		cmd:        cmd,
		stdin:      stdin,
		stderr:     stderr,
		pending:    make(map[int64]chan rpcResponse),
		done:       make(chan struct{}),
		readerDone: make(chan struct{}),
	}
	go c.readLoop(stdout)
	return c, nil
}

// readLoop reads newline-delimited JSON-RPC messages from the server stdout and
// dispatches them to pending requests. It never reads stderr.
func (c *Client) readLoop(r io.Reader) {
	defer close(c.readerDone)
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			c.handleLine(trimmed)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				c.finish(c.connectionError("connection closed by server: EOF"))
			} else {
				c.finish(c.connectionError("read stdout: " + err.Error()))
			}
			return
		}
	}
}

// handleLine processes one JSON-RPC message received from the server.
func (c *Client) handleLine(line []byte) {
	var env rpcEnvelope
	if err := json.Unmarshal(line, &env); err != nil {
		// Ignore lines that are not valid JSON-RPC rather than killing the
		// connection; a well-behaved server never sends them.
		return
	}
	hasID := len(env.ID) > 0 && string(bytes.TrimSpace(env.ID)) != "null"

	if env.Method != "" {
		// A notification (no id) is ignored. A request from the server (with
		// an id) is answered with Method not found. Write asynchronously so a
		// slow or non-reading peer can never block the read loop.
		if hasID {
			id := append(json.RawMessage(nil), env.ID...)
			go func() {
				resp := rpcErrorResponse{JSONRPC: "2.0", ID: id, Error: &RPCError{Code: -32601, Message: "Method not found"}}
				if err := c.writeJSON(resp); err != nil {
					c.finish(err)
				}
			}()
		}
		return
	}
	if !hasID {
		return
	}
	var id int64
	if err := json.Unmarshal(env.ID, &id); err != nil {
		// Not an id we issued; ignore.
		return
	}
	resp := rpcResponse{result: env.Result}
	if len(env.Error) > 0 && string(bytes.TrimSpace(env.Error)) != "null" {
		var rpcErr RPCError
		if err := json.Unmarshal(env.Error, &rpcErr); err != nil {
			resp.err = fmt.Errorf("mcp: invalid JSON-RPC error object: %s", truncate(string(env.Error), 512))
		} else {
			resp.err = &rpcErr
		}
	}
	c.mu.Lock()
	ch := c.pending[id]
	delete(c.pending, id)
	c.mu.Unlock()
	if ch != nil {
		ch <- resp
	}
}

func (c *Client) connectionError(msg string) error {
	stderr := strings.TrimSpace(c.stderr.String())
	if stderr != "" {
		return fmt.Errorf("mcp: %s (stderr: %s)", msg, truncate(stderr, 2048))
	}
	return fmt.Errorf("mcp: %s", msg)
}

// finish records the terminal transport error and fails all pending requests.
func (c *Client) finish(err error) {
	c.finishOnce.Do(func() {
		c.mu.Lock()
		c.readErr = err
		pending := c.pending
		c.pending = make(map[int64]chan rpcResponse)
		c.mu.Unlock()
		for _, ch := range pending {
			ch <- rpcResponse{err: err}
		}
		close(c.done)
	})
}

// transportError returns the terminal transport error, or a generic error if
// the client has been closed.
func (c *Client) transportError() error {
	c.mu.Lock()
	err := c.readErr
	c.mu.Unlock()
	if err != nil {
		return err
	}
	return errors.New("mcp: client closed")
}

// writeJSON marshals v as a single line and writes it to the server stdin.
func (c *Client) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("mcp: encode message: %w", err)
	}
	b = append(b, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := c.stdin.Write(b); err != nil {
		return fmt.Errorf("mcp: write to server: %w", err)
	}
	return nil
}

// request sends a JSON-RPC request and waits for the matching response, a
// transport failure, or ctx cancellation.
func (c *Client) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-c.done:
		return nil, c.transportError()
	default:
	}

	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return nil, c.transportError()
	default:
	}
	c.pending[id] = ch
	c.mu.Unlock()

	req := rpcRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params}
	if err := c.writeJSON(req); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		c.finish(err)
		return nil, err
	}

	select {
	case resp := <-ch:
		if resp.err != nil {
			return nil, resp.err
		}
		return resp.result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

// notify sends a JSON-RPC notification (no id, no response expected).
func (c *Client) notify(method string, params any) error {
	if err := c.writeJSON(rpcNotification{JSONRPC: "2.0", Method: method, Params: params}); err != nil {
		c.finish(err)
		return err
	}
	return nil
}

// Initialize performs the MCP initialize handshake: it sends initialize,
// validates the result, then sends notifications/initialized. Repeated calls
// return the cached result without sending another initialize request.
func (c *Client) Initialize(ctx context.Context) (InitializeResult, error) {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.initResult != nil {
		return *c.initResult, nil
	}
	params := map[string]any{
		"protocolVersion": c.opts.ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    c.opts.ClientName,
			"version": c.opts.ClientVersion,
		},
	}
	raw, err := c.request(ctx, "initialize", params)
	if err != nil {
		return InitializeResult{}, fmt.Errorf("mcp: initialize: %w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return InitializeResult{}, fmt.Errorf("mcp: initialize: result is not a JSON object: %s", truncate(string(raw), 512))
	}
	var res InitializeResult
	if err := json.Unmarshal(trimmed, &res); err != nil {
		return InitializeResult{}, fmt.Errorf("mcp: initialize: decode result: %w", err)
	}
	if strings.TrimSpace(res.ProtocolVersion) == "" {
		return InitializeResult{}, errors.New("mcp: initialize: result is missing protocolVersion")
	}
	if err := c.notify("notifications/initialized", nil); err != nil {
		return InitializeResult{}, fmt.Errorf("mcp: send notifications/initialized: %w", err)
	}
	c.initResult = &res
	return res, nil
}

// ListTools fetches all tools from tools/list, following nextCursor pagination
// (at most maxListToolsPages pages).
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	seen := make(map[string]bool)
	for page := 0; page < maxListToolsPages; page++ {
		var params any = struct{}{}
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := c.request(ctx, "tools/list", params)
		if err != nil {
			return nil, fmt.Errorf("mcp: tools/list: %w", err)
		}
		var res struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("mcp: tools/list: decode result: %w", err)
		}
		all = append(all, res.Tools...)
		if res.NextCursor == "" {
			return all, nil
		}
		if seen[res.NextCursor] {
			return nil, fmt.Errorf("mcp: tools/list: server repeated cursor %q", res.NextCursor)
		}
		seen[res.NextCursor] = true
		cursor = res.NextCursor
	}
	return nil, fmt.Errorf("mcp: tools/list: pagination exceeded %d pages", maxListToolsPages)
}

// normalizeArguments validates that raw is a JSON object and defaults empty
// arguments to {}. The original JSON is forwarded as-is, never re-encoded as a
// string.
func normalizeArguments(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage("{}"), nil
	}
	if !json.Valid(trimmed) {
		return nil, errors.New("mcp: tool arguments are not valid JSON")
	}
	if trimmed[0] != '{' {
		return nil, errors.New("mcp: tool arguments must be a JSON object")
	}
	return json.RawMessage(trimmed), nil
}

// CallTool invokes a tool through tools/call. arguments must be a JSON object
// (or empty for {}); it is forwarded as a JSON object, not a string. A tool
// result with isError=true is returned as a CallResult with err == nil; JSON-RPC
// and transport failures are returned as errors.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (CallResult, error) {
	if strings.TrimSpace(name) == "" {
		return CallResult{}, errors.New("mcp: tool name is required")
	}
	args, err := normalizeArguments(arguments)
	if err != nil {
		return CallResult{}, err
	}
	params := struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}{Name: name, Arguments: args}
	raw, err := c.request(ctx, "tools/call", params)
	if err != nil {
		return CallResult{}, fmt.Errorf("mcp: tools/call %q: %w", name, err)
	}
	var res CallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return CallResult{}, fmt.Errorf("mcp: tools/call %q: decode result: %w", name, err)
	}
	return res, nil
}

// Close closes stdin, terminates the server process, and waits for it and the
// read loop to finish. It is idempotent and always returns nil.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		_ = c.stdin.Close()
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		_ = c.cmd.Wait()
		<-c.readerDone
		c.finish(errors.New("mcp: client closed"))
		c.initMu.Lock()
		c.initResult = nil
		c.initMu.Unlock()
	})
	return nil
}
