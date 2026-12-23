// Package mcp implements a client for the Model Context Protocol (MCP) over
// the stdio transport, using newline-delimited JSON-RPC 2.0 messages.
package mcp

import (
	"encoding/json"
	"strings"
)

// DefaultProtocolVersion is the protocol version requested by Initialize when
// Options.ProtocolVersion is empty.
const DefaultProtocolVersion = "2025-06-18"

const (
	defaultClientName    = "mote"
	defaultClientVersion = "0.1.0"
)

// Tool is a tool advertised by an MCP server through tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Content is one content block of a tools/call result.
type Content struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

// CallResult is the result of a tools/call request. IsError is true when the
// server reported a tool-level failure; transport and protocol failures are
// returned as Go errors instead.
type CallResult struct {
	Content           []Content       `json:"content"`
	IsError           bool            `json:"isError,omitempty"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
}

// Text concatenates the text of the text content blocks in the result.
// Non-text blocks are ignored.
func (r CallResult) Text() string {
	var b strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" || c.Text != "" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// InitializeResult is the result of an initialize request.
type InitializeResult struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    json.RawMessage `json:"capabilities,omitempty"`
	ServerInfo      json.RawMessage `json:"serverInfo,omitempty"`
	Instructions    string          `json:"instructions,omitempty"`
}

// Options configures a stdio MCP client.
type Options struct {
	// Command is the executable to start. It is required.
	Command string
	// Args are the arguments passed to Command.
	Args []string
	// Env is the complete environment for the child process. When empty, the
	// current process environment (os.Environ) is inherited.
	Env []string
	// Dir is the working directory of the child process; empty means the
	// current process working directory.
	Dir string
	// ClientName and ClientVersion are reported in clientInfo. Defaults are
	// "mote" and "0.1.0".
	ClientName    string
	ClientVersion string
	// ProtocolVersion is requested in initialize. It defaults to
	// DefaultProtocolVersion.
	ProtocolVersion string
}

// RPCError is a JSON-RPC error object returned by the server.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	if len(e.Data) > 0 && strings.TrimSpace(string(e.Data)) != "null" {
		return "mcp: JSON-RPC error " + itoa(e.Code) + ": " + e.Message + " (data: " + truncate(string(e.Data), 512) + ")"
	}
	return "mcp: JSON-RPC error " + itoa(e.Code) + ": " + e.Message
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// withDefaults fills unset optional fields of a copy of opts.
func withDefaults(opts Options) Options {
	if opts.ClientName == "" {
		opts.ClientName = defaultClientName
	}
	if opts.ClientVersion == "" {
		opts.ClientVersion = defaultClientVersion
	}
	if opts.ProtocolVersion == "" {
		opts.ProtocolVersion = DefaultProtocolVersion
	}
	return opts
}
