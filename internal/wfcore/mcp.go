package wfcore

import (
	"context"
	"encoding/json"
)

// McpClient connects to an MCP server and injects its tools (0603). One client
// owns exactly one server.
type McpClient interface {
	// Connect performs the initialize handshake; ListTools before this returns
	// WF6601.
	Connect(ctx context.Context) (*McpHandshake, error)
	// ListTools returns the server's tools with namespaced names and descriptions
	// already capped at the configured length.
	ListTools(ctx context.Context) ([]McpTool, error)
	// Call invokes a namespaced tool id.
	Call(ctx context.Context, id McpToolID, args json.RawMessage) (*McpResult, error)
	// Server is the configured name.
	Server() string
	// Close releases the transport.
	Close() error
}

// McpHandshake records what the server negotiated.
type McpHandshake struct {
	ProtocolVersion string
	ServerName      string
	ServerVersion   string
	Capabilities    map[string]any
}

// McpTool is one server tool in namespaced form.
type McpTool struct {
	// ID is the encoded, namespaced identifier used in Call.
	ID McpToolID
	// Name is the model-facing name: mcp__<server>__<tool>.
	Name string
	// Server and OriginalName keep the mapping for `wf mcp list`.
	Server       string
	OriginalName string
	Description  string
	InputSchema  json.RawMessage
	// ReadOnly is the server's own annotations.readOnlyHint. It is advisory and
	// false by default, so an unannotated tool stays conservatively writable.
	ReadOnly bool
}

// McpToolID names one tool across the whole pool, so two servers cannot collide.
type McpToolID string

// McpResult is one tool result. Results go through the registry choke point, so
// redaction and 24 KB shaping apply to them like any other tool.
type McpResult struct {
	Content string
	IsError bool
}
