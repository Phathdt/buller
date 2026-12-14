// Package githubmcp implements the MCPProvider interface for the GitHub MCP
// server. The package is named githubmcp (not github) to avoid import path
// conflicts with the standard "github.com/..." module prefix.
//
// When GITHUB_MCP_URL is empty the adapter runs in stub mode: it returns a
// small fixed tool list and synthetic call results. Stub mode exists only for
// flow testing when no upstream is available; it is not suitable for
// production use.
package githubmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/rs/zerolog"
)

// stubTools is the fixed tool list returned in stub mode. Tools are chosen to
// exercise both write and read paths in gateway tests.
//
// Stub mode only: these definitions are placeholders and do not reflect the
// real GitHub MCP server contract.
var stubTools = []protocol.Tool{
	{
		Name:        "create_pull_request",
		Description: "Open a pull request on a GitHub repository (write op — requires tool_permissions.github=write)",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"},"head":{"type":"string"},"base":{"type":"string"}},"required":["title","head","base"]}`),
	},
	{
		Name:        "create_branch",
		Description: "Create a new branch in a GitHub repository (write op — requires tool_permissions.github=write)",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"},"repo":{"type":"string"},"branch":{"type":"string"},"from_branch":{"type":"string"}},"required":["owner","repo","branch"]}`),
	},
	{
		Name:        "create_issue",
		Description: "Create a GitHub issue (write op — requires tool_permissions.github=write)",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"},"repo":{"type":"string"},"title":{"type":"string"}},"required":["owner","repo","title"]}`),
	},
	{
		Name:        "get_file_contents",
		Description: "Read a file from a GitHub repository",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"},"repo":{"type":"string"},"path":{"type":"string"}},"required":["owner","repo","path"]}`),
	},
	{
		Name:        "list_branches",
		Description: "List branches in a GitHub repository",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"},"repo":{"type":"string"}},"required":["owner","repo"]}`),
	},
	{
		Name:        "push_files",
		Description: "Push one or more files to a branch (write op — requires tool_permissions.github=write)",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"owner":{"type":"string"},"repo":{"type":"string"},"branch":{"type":"string"},"files":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}},"message":{"type":"string"}},"required":["owner","repo","branch","files","message"]}`),
	},
}

// jsonrpcRequest is the JSON-RPC 2.0 request shape sent to the upstream server.
type jsonrpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// jsonrpcResponse is the envelope returned by the upstream server.
type jsonrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Adapter is the GitHub MCP server client. When upstreamURL is empty it runs
// in stub mode and never makes network calls.
type Adapter struct {
	upstreamURL string
	token       string
	client      *http.Client
	logger      zerolog.Logger
}

// NewAdapter creates an Adapter. When upstreamURL is empty the adapter
// operates in stub mode.
func NewAdapter(upstreamURL, token string, logger zerolog.Logger) *Adapter {
	return &Adapter{
		upstreamURL: upstreamURL,
		token:       token,
		client:      &http.Client{Timeout: 30 * time.Second},
		logger:      logger.With().Str("component", "github-mcp-adapter").Logger(),
	}
}

// Name returns the provider alias used as the namespace prefix.
func (a *Adapter) Name() string { return "github" }

// ListTools returns the tool list from the upstream GitHub MCP server, or the
// static stub list when running in stub mode.
func (a *Adapter) ListTools(ctx context.Context) ([]protocol.Tool, error) {
	if a.upstreamURL == "" {
		a.logger.Debug().Msg("stub mode: returning fixed tool list")
		return stubTools, nil
	}

	resp, err := a.call(ctx, "tools/list", nil)
	if err != nil {
		return nil, fmt.Errorf("github mcp: tools/list: %w", err)
	}

	var result struct {
		Tools []protocol.Tool `json:"tools"`
	}
	if err := json.Unmarshal(resp, &result); err != nil {
		return nil, fmt.Errorf("github mcp: tools/list decode: %w", err)
	}
	return result.Tools, nil
}

// CallTool invokes toolName (upstream, un-namespaced) on the upstream GitHub
// MCP server. In stub mode it returns a synthetic result without network I/O.
func (a *Adapter) CallTool(ctx context.Context, toolName string, args map[string]any) (any, error) {
	if a.upstreamURL == "" {
		// Stub mode: return a synthetic result so callers can exercise the full
		// gateway flow without a live upstream. Not for production use.
		return protocol.CallToolResult{
			Content: []protocol.ContentBlock{
				{Type: "text", Text: "stub result for " + toolName},
			},
		}, nil
	}

	params := map[string]any{
		"name":      toolName,
		"arguments": args,
	}
	raw, err := a.call(ctx, "tools/call", params)
	if err != nil {
		return nil, fmt.Errorf("github mcp: tools/call %q: %w", toolName, err)
	}

	// Return the raw result as a json.RawMessage so the gateway can re-serialise
	// it without an extra encode/decode round-trip.
	return json.RawMessage(raw), nil
}

// call sends a JSON-RPC request to the upstream MCP server and returns the
// raw result bytes on success. It returns an error when the HTTP status is
// non-2xx or the upstream returns a JSON-RPC error.
func (a *Adapter) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	reqBody := jsonrpcRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  method,
		Params:  params,
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.upstreamURL, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if a.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.token)
	}

	httpResp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream returned HTTP %d", httpResp.StatusCode)
	}

	var rpcResp jsonrpcResponse
	if err := json.NewDecoder(httpResp.Body).Decode(&rpcResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}
