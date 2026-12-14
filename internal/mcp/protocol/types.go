// Package protocol defines the MCP JSON-RPC 2.0 message types exchanged over
// the Streamable HTTP transport. Epic 3 implements the non-streaming subset:
// each POST /mcp body carries one JSON-RPC request and receives one JSON-RPC
// response object.
package protocol

import "encoding/json"

// JSON-RPC error codes used by the MCP gateway.
const (
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// Request is a JSON-RPC 2.0 request sent by the execution environment to the
// MCP gateway. Method is one of "initialize", "tools/list", "tools/call".
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response is a JSON-RPC 2.0 response returned by the MCP gateway.
// Exactly one of Result and Error is set.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is a JSON-RPC 2.0 error object.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// NewResult builds a success response whose result is the JSON encoding of v.
func NewResult(id any, v any) Response {
	raw, err := json.Marshal(v)
	if err != nil {
		return NewError(id, CodeInternalError, "failed to encode result: "+err.Error())
	}
	return Response{JSONRPC: "2.0", ID: id, Result: raw}
}

// NewError builds a JSON-RPC error response.
func NewError(id any, code int, message string) Response {
	return Response{JSONRPC: "2.0", ID: id, Error: &Error{Code: code, Message: message}}
}

// Error returns the MCP error message so callers can inspect failures without
// understanding JSON-RPC framing.
func (e *Error) Error() string { return e.Message }

// Tool is a tool definition as returned by tools/list.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// ToolCallParams are the params of a tools/call request.
type ToolCallParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

// ListToolsResult is the result payload of tools/list.
type ListToolsResult struct {
	Tools []Tool `json:"tools"`
}

// CallToolResult is the result payload of tools/call, shaped like the MCP
// tool-result content array.
type CallToolResult struct {
	Content []ContentBlock `json:"content"`
}

// ContentBlock is one MCP content block. Epic 3 only emits text blocks.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// InitializeResult is the result payload of initialize.
type InitializeResult struct {
	ProtocolVersion string       `json:"protocolVersion"`
	Capabilities    Capabilities `json:"capabilities"`
	ServerInfo      ServerInfo   `json:"serverInfo"`
}

// Capabilities advertises the MCP capabilities this gateway supports.
type Capabilities struct {
	Tools struct{} `json:"tools"`
}

// ServerInfo identifies this MCP server to the client.
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}
