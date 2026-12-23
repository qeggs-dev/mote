package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const helperEnv = "MOTE_MCP_HELPER"

// TestMCPHelperProcess acts as an in-process MCP server when the test binary is
// re-executed with MOTE_MCP_HELPER=1. Otherwise it is a no-op test.
func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		return
	}
	runHelperServer()
	os.Exit(0)
}

type helperMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

func runHelperServer() {
	in := bufio.NewReaderSize(os.Stdin, 64<<10)
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	write := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper: marshal:", err)
			return false
		}
		if _, err := out.Write(b); err != nil {
			return false
		}
		if err := out.WriteByte('\n'); err != nil {
			return false
		}
		return out.Flush() == nil
	}
	errResult := func(id json.RawMessage, code int, message string) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}
	}
	okResult := func(id json.RawMessage, result any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
	}
	textResult := func(id json.RawMessage, text string) map[string]any {
		return okResult(id, map[string]any{"content": []map[string]any{{"type": "text", "text": text}}})
	}
	initialized := false
	initCount := 0

	for {
		line, readErr := in.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var msg helperMessage
			if err := json.Unmarshal(trimmed, &msg); err != nil {
				fmt.Fprintln(os.Stderr, "helper: invalid json:", err)
			} else if msg.Method != "" {
				switch msg.Method {
				case "initialize":
					initCount++
					// A notification is sent before the response to prove that
					// the client ignores unknown notifications.
					if !write(map[string]any{"jsonrpc": "2.0", "method": "notifications/message", "params": map[string]any{"level": "info", "data": "starting"}}) {
						return
					}
					if !write(okResult(msg.ID, map[string]any{
						"protocolVersion": "2025-06-18",
						"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
						"serverInfo":      map[string]any{"name": "mote-test-helper", "version": "1.0.0"},
						"instructions":    "test helper",
					})) {
						return
					}
				case "notifications/initialized":
					initialized = true
				case "tools/list":
					if !initialized {
						if !write(errResult(msg.ID, -32002, "server not initialized")) {
							return
						}
						break
					}
					var p struct {
						Cursor string `json:"cursor"`
					}
					_ = json.Unmarshal(msg.Params, &p)
					switch p.Cursor {
					case "":
						tools := []map[string]any{
							{"name": "echo", "description": "Echo the raw arguments as text.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"message": map[string]any{"type": "string"}}}},
							{"name": "init_count", "description": "Return how many initialize requests were received.", "inputSchema": map[string]any{"type": "object"}},
						}
						if !write(okResult(msg.ID, map[string]any{"tools": tools, "nextCursor": "page-2"})) {
							return
						}
					case "page-2":
						tools := []map[string]any{
							{"name": "fail", "description": "Return an isError tool result.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "structured", "description": "Return structured content.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "rpc_error", "description": "Return a JSON-RPC error.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "server_request", "description": "Send a server-initiated request first.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "exit", "description": "Exit immediately.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "hang", "description": "Do not answer.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "big", "description": "Return a large text payload.", "inputSchema": map[string]any{"type": "object"}},
							{"name": "env", "description": "Return an environment variable.", "inputSchema": map[string]any{"type": "object"}},
						}
						if !write(okResult(msg.ID, map[string]any{"tools": tools})) {
							return
						}
					default:
						if !write(errResult(msg.ID, -32602, "unknown cursor")) {
							return
						}
					}
				case "tools/call":
					var p struct {
						Name      string          `json:"name"`
						Arguments json.RawMessage `json:"arguments"`
					}
					if err := json.Unmarshal(msg.Params, &p); err != nil {
						if !write(errResult(msg.ID, -32602, "invalid params")) {
							return
						}
						break
					}
					switch p.Name {
					case "echo":
						var obj map[string]json.RawMessage
						if err := json.Unmarshal(p.Arguments, &obj); err != nil {
							if !write(errResult(msg.ID, -32602, "arguments must be a JSON object")) {
								return
							}
							break
						}
						if !write(textResult(msg.ID, string(p.Arguments))) {
							return
						}
					case "init_count":
						if !write(textResult(msg.ID, strconv.Itoa(initCount))) {
							return
						}
					case "fail":
						if !write(okResult(msg.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "tool failed"}}, "isError": true})) {
							return
						}
					case "structured":
						if !write(okResult(msg.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}, "structuredContent": map[string]any{"answer": 42, "tags": []string{"a", "b"}}})) {
							return
						}
					case "rpc_error":
						if !write(errResult(msg.ID, -32000, "boom")) {
							return
						}
					case "server_request":
						if !write(map[string]any{"jsonrpc": "2.0", "id": "srv-1", "method": "sampling/createMessage", "params": map[string]any{}}) {
							return
						}
						replyCode := 0
						gotReply := false
						for {
							respLine, err := in.ReadBytes('\n')
							if r := bytes.TrimSpace(respLine); len(r) > 0 {
								var rm helperMessage
								if json.Unmarshal(r, &rm) == nil && rm.Method == "" && string(rm.ID) == "\"srv-1\"" {
									gotReply = true
									var e struct {
										Code int `json:"code"`
									}
									_ = json.Unmarshal(rm.Error, &e)
									replyCode = e.Code
									break
								}
							}
							if err != nil {
								return
							}
						}
						text := "no reply"
						if gotReply {
							text = "handled: " + strconv.Itoa(replyCode)
						}
						if !write(textResult(msg.ID, text)) {
							return
						}
					case "exit":
						os.Exit(3)
					case "hang":
						// Intentionally never respond.
					case "big":
						n := 9 << 20
						var ap struct {
							Size int `json:"size"`
						}
						_ = json.Unmarshal(p.Arguments, &ap)
						if ap.Size > 0 {
							n = ap.Size
						}
						if !write(textResult(msg.ID, strings.Repeat("x", n))) {
							return
						}
					case "env":
						if !write(textResult(msg.ID, os.Getenv("MOTE_MCP_HELPER_ECHO"))) {
							return
						}
					default:
						if !write(errResult(msg.ID, -32601, "unknown tool: "+p.Name)) {
							return
						}
					}
				default:
					if len(msg.ID) > 0 {
						if !write(errResult(msg.ID, -32601, "Method not found")) {
							return
						}
					}
				}
			}
		}
		if readErr != nil {
			return
		}
	}
}

func testOptions() Options {
	return Options{
		Command:       os.Args[0],
		Args:          []string{"-test.run=^TestMCPHelperProcess$"},
		Env:           append(os.Environ(), helperEnv+"=1", "MOTE_MCP_HELPER_ECHO=explicit-env"),
		ClientName:    "mote-test",
		ClientVersion: "0.0.1",
	}
}

func newTestClient(t *testing.T) *Client {
	t.Helper()
	c, err := NewStdioClient(context.Background(), testOptions())
	if err != nil {
		t.Fatalf("NewStdioClient: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestNewStdioClientValidation(t *testing.T) {
	if _, err := NewStdioClient(context.Background(), Options{}); err == nil {
		t.Fatal("expected error for empty command")
	}
	if _, err := NewStdioClient(context.Background(), Options{Command: "mote-command-that-does-not-exist-xyz"}); err == nil {
		t.Fatal("expected error for missing executable")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewStdioClient(ctx, testOptions()); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestInitializeHandshake(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)

	res, err := c.CallTool(ctx, "init_count", nil)
	if err != nil {
		t.Fatalf("init_count before Initialize: %v", err)
	}
	if got := res.Text(); got != "0" {
		t.Fatalf("NewStdioClient performed a handshake: initialize count = %q", got)
	}

	initRes, err := c.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if initRes.ProtocolVersion != "2025-06-18" {
		t.Fatalf("ProtocolVersion = %q", initRes.ProtocolVersion)
	}
	var caps map[string]json.RawMessage
	if err := json.Unmarshal(initRes.Capabilities, &caps); err != nil {
		t.Fatalf("Capabilities not JSON: %v", err)
	}
	if _, ok := caps["tools"]; !ok {
		t.Fatalf("Capabilities missing tools: %s", initRes.Capabilities)
	}
	var info map[string]string
	if err := json.Unmarshal(initRes.ServerInfo, &info); err != nil || info["name"] != "mote-test-helper" {
		t.Fatalf("ServerInfo = %s (err %v)", initRes.ServerInfo, err)
	}
	if initRes.Instructions != "test helper" {
		t.Fatalf("Instructions = %q", initRes.Instructions)
	}

	initRes2, err := c.Initialize(ctx)
	if err != nil {
		t.Fatalf("second Initialize: %v", err)
	}
	if !reflect.DeepEqual(initRes, initRes2) {
		t.Fatalf("second Initialize = %#v, want %#v", initRes2, initRes)
	}

	// The helper rejects tools/list until it has seen notifications/initialized.
	if _, err := c.ListTools(ctx); err != nil {
		t.Fatalf("ListTools after Initialize: %v", err)
	}

	res, err = c.CallTool(ctx, "init_count", nil)
	if err != nil {
		t.Fatalf("init_count after Initialize: %v", err)
	}
	if got := res.Text(); got != "1" {
		t.Fatalf("initialize count = %q, want 1", got)
	}
}

func TestListToolsPagination(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	want := map[string]bool{
		"echo": true, "init_count": true, "fail": true, "structured": true,
		"rpc_error": true, "server_request": true, "exit": true, "hang": true,
		"big": true, "env": true,
	}
	if len(tools) != len(want) {
		t.Fatalf("got %d tools, want %d: %#v", len(tools), len(want), tools)
	}
	for _, tool := range tools {
		if !want[tool.Name] {
			t.Errorf("unexpected tool %q", tool.Name)
		}
		delete(want, tool.Name)
		if tool.Description == "" {
			t.Errorf("tool %q has no description", tool.Name)
		}
		if len(tool.InputSchema) == 0 {
			t.Errorf("tool %q has no inputSchema", tool.Name)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing tools: %v", want)
	}
}

func TestCallTool(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}

	args := json.RawMessage(`{"message":"hello","nested":{"n":1},"list":[1,2]}`)
	res, err := c.CallTool(ctx, "echo", args)
	if err != nil {
		t.Fatalf("CallTool echo: %v", err)
	}
	if res.IsError {
		t.Fatal("echo unexpectedly reported isError")
	}
	var gotObj, wantObj map[string]any
	if err := json.Unmarshal([]byte(res.Text()), &gotObj); err != nil {
		t.Fatalf("arguments were not forwarded as a JSON object: %q", res.Text())
	}
	if err := json.Unmarshal(args, &wantObj); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotObj, wantObj) {
		t.Fatalf("forwarded arguments = %v, want %v", gotObj, wantObj)
	}
	if strings.Contains(res.Text(), `\"message\"`) {
		t.Fatalf("arguments were double encoded: %s", res.Text())
	}

	res, err = c.CallTool(ctx, "echo", nil)
	if err != nil {
		t.Fatalf("CallTool echo with nil args: %v", err)
	}
	if res.Text() != "{}" {
		t.Fatalf("nil arguments forwarded as %q, want {}", res.Text())
	}

	failRes, err := c.CallTool(ctx, "fail", nil)
	if err != nil {
		t.Fatalf("CallTool fail returned Go error: %v", err)
	}
	if !failRes.IsError || failRes.Text() != "tool failed" {
		t.Fatalf("fail result = %#v", failRes)
	}

	st, err := c.CallTool(ctx, "structured", nil)
	if err != nil {
		t.Fatalf("CallTool structured: %v", err)
	}
	var structured struct {
		Answer int      `json:"answer"`
		Tags   []string `json:"tags"`
	}
	if err := json.Unmarshal(st.StructuredContent, &structured); err != nil {
		t.Fatalf("StructuredContent = %s: %v", st.StructuredContent, err)
	}
	if structured.Answer != 42 || !reflect.DeepEqual(structured.Tags, []string{"a", "b"}) {
		t.Fatalf("structured content = %#v", structured)
	}

	_, err = c.CallTool(ctx, "rpc_error", nil)
	if err == nil {
		t.Fatal("expected JSON-RPC error")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != -32000 {
		t.Fatalf("error = %v, want *RPCError with code -32000", err)
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error %q does not mention boom", err)
	}

	_, err = c.CallTool(ctx, "no_such_tool", nil)
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("unknown tool error = %v", err)
	}

	for _, bad := range []string{"{", "[]", "null", `"text"`, "42"} {
		if _, err := c.CallTool(ctx, "echo", json.RawMessage(bad)); err == nil {
			t.Errorf("CallTool accepted invalid arguments %q", bad)
		}
	}
	if _, err := c.CallTool(ctx, " ", nil); err == nil {
		t.Error("CallTool accepted an empty tool name")
	}
}

func TestServerRequestGetsMethodNotFound(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	res, err := c.CallTool(ctx, "server_request", nil)
	if err != nil {
		t.Fatalf("CallTool server_request: %v", err)
	}
	if got := res.Text(); got != "handled: -32601" {
		t.Fatalf("server request reply = %q, want handled: -32601", got)
	}
}

func TestProcessExitFailsPendingAndClose(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	start := time.Now()
	_, err := c.CallTool(ctx, "exit", nil)
	if err == nil {
		t.Fatal("expected an error when the server exits")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("pending request took too long to fail: %v", time.Since(start))
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	closedCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.CallTool(closedCtx, "echo", nil); err == nil {
		t.Fatal("expected error from CallTool after Close")
	}
}

func TestContextCancellation(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	short, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.CallTool(short, "hang", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CallTool error = %v, want context.DeadlineExceeded", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("cancellation took too long: %v", time.Since(start))
	}
	res, err := c.CallTool(ctx, "echo", json.RawMessage(`{"message":"still alive"}`))
	if err != nil {
		t.Fatalf("client unusable after cancellation: %v", err)
	}
	if !strings.Contains(res.Text(), "still alive") {
		t.Fatalf("unexpected echo result: %q", res.Text())
	}
}

func TestConcurrentCalls(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			args := json.RawMessage(fmt.Sprintf(`{"message":"m%d"}`, i))
			res, err := c.CallTool(ctx, "echo", args)
			if err != nil {
				errs <- err
				return
			}
			var got struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal([]byte(res.Text()), &got); err != nil || got.Message != fmt.Sprintf("m%d", i) {
				errs <- fmt.Errorf("response %q does not match request m%d", res.Text(), i)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestEnvAndLargePayload(t *testing.T) {
	ctx := testContext(t)
	c := newTestClient(t)
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	res, err := c.CallTool(ctx, "env", nil)
	if err != nil {
		t.Fatalf("CallTool env: %v", err)
	}
	if res.Text() != "explicit-env" {
		t.Fatalf("env = %q, want explicit-env", res.Text())
	}
	const size = 9 << 20
	res, err = c.CallTool(ctx, "big", json.RawMessage(fmt.Sprintf(`{"size":%d}`, size)))
	if err != nil {
		t.Fatalf("CallTool big: %v", err)
	}
	if len(res.Text()) != size {
		t.Fatalf("large payload length = %d, want %d", len(res.Text()), size)
	}
}

func TestCallResultText(t *testing.T) {
	r := CallResult{Content: []Content{
		{Type: "text", Text: "a"},
		{Type: "image", Data: "abc", MimeType: "image/png"},
		{Type: "text", Text: "b"},
	}}
	if got := r.Text(); got != "ab" {
		t.Fatalf("Text() = %q, want ab", got)
	}
}
