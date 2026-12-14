// Package publish drives the worker-side GitHub publish flow: branch creation,
// file push, and pull-request creation via the Edge Gateway MCP endpoint.
// All GitHub credentials are held by the Edge Gateway; the runner authenticates
// only with the per-job execution JWT (EDGE_JWT).
package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/phathdt/buller/internal/mcp/protocol"
)

// MCPClient posts JSON-RPC tool calls to the Edge Gateway POST /mcp endpoint,
// authenticating with a Bearer execution JWT. The token is never logged.
type MCPClient struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewMCPClient returns an MCPClient targeting baseURL (e.g. http://edge-gateway:9090).
func NewMCPClient(baseURL, token string) *MCPClient {
	return &MCPClient{
		baseURL:    baseURL,
		token:      token,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// mcpRPCRequest is the JSON-RPC 2.0 envelope sent to POST /mcp.
type mcpRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// mcpRPCResponse is the JSON-RPC 2.0 envelope returned by POST /mcp.
type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// CallTool sends a tools/call JSON-RPC request for the given namespaced tool
// name (e.g. "github__create_branch") with the supplied arguments and returns
// the raw result bytes.
func (c *MCPClient) CallTool(ctx context.Context, toolName string, args map[string]any) (json.RawMessage, error) {
	reqBody := mcpRPCRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/call",
		Params: protocol.ToolCallParams{
			Name:      toolName,
			Arguments: args,
		},
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("mcp client: marshal request: %w", err)
	}

	url := c.baseURL + "/mcp"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mcp client: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp client: http: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20)) // 2 MB cap
	if err != nil {
		return nil, fmt.Errorf("mcp client: read body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp client: HTTP %d", resp.StatusCode)
	}

	var rpc mcpRPCResponse
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return nil, fmt.Errorf("mcp client: decode response: %w", err)
	}
	if rpc.Error != nil {
		return nil, fmt.Errorf("mcp client: RPC error %d: %s", rpc.Error.Code, rpc.Error.Message)
	}
	return rpc.Result, nil
}
