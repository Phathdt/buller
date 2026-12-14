package githubmcp_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	githubmcp "github.com/phathdt/buller/internal/mcp/providers/github"
	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func discardLogger() zerolog.Logger { return zerolog.New(io.Discard) }

// TestAdapter_StubMode_ListTools verifies the stub tool list is returned when
// no upstream URL is configured. No network call must be made.
func TestAdapter_StubMode_ListTools(t *testing.T) {
	a := githubmcp.NewAdapter("", "", discardLogger())
	tools, err := a.ListTools(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, tools)

	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		names[tool.Name] = true
	}
	require.True(t, names["create_pull_request"], "expected create_pull_request in stub list")
	require.True(t, names["get_file_contents"], "expected get_file_contents in stub list")
	require.True(t, names["create_issue"], "expected create_issue in stub list")
	require.True(t, names["create_branch"], "expected create_branch in stub list")
	require.True(t, names["push_files"], "expected push_files in stub list")
	require.True(t, names["list_branches"], "expected list_branches in stub list")
}

// TestAdapter_StubMode_CallTool verifies the stub call returns a synthetic
// content block without hitting any network endpoint.
func TestAdapter_StubMode_CallTool(t *testing.T) {
	a := githubmcp.NewAdapter("", "", discardLogger())
	result, err := a.CallTool(context.Background(), "create_pull_request", map[string]any{"title": "test"})
	require.NoError(t, err)

	ctr, ok := result.(protocol.CallToolResult)
	require.True(t, ok, "expected CallToolResult from stub mode")
	require.Len(t, ctr.Content, 1)
	require.Equal(t, "text", ctr.Content[0].Type)
	require.Contains(t, ctr.Content[0].Text, "create_pull_request")
}

// TestAdapter_Name returns the expected provider alias.
func TestAdapter_Name(t *testing.T) {
	a := githubmcp.NewAdapter("", "", discardLogger())
	require.Equal(t, "github", a.Name())
}

// TestAdapter_Upstream_ListTools exercises the HTTP path against a local stub
// server. This test is skipped when GITHUB_MCP_URL is not set (integration
// guard), but here we provide our own httptest.Server so it always runs.
func TestAdapter_Upstream_ListTools(t *testing.T) {
	tools := []protocol.Tool{
		{Name: "create_pull_request", Description: "Open a PR"},
		{Name: "get_file_contents", Description: "Read a file"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))

		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		require.Equal(t, "tools/list", req.Method)

		result := map[string]any{"tools": tools}
		raw, _ := json.Marshal(result)
		resp := map[string]any{"jsonrpc": "2.0", "id": 1, "result": json.RawMessage(raw)}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(srv.Close)

	a := githubmcp.NewAdapter(srv.URL, "test-token", discardLogger())
	got, err := a.ListTools(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "create_pull_request", got[0].Name)
}

// TestAdapter_Upstream_CallTool exercises the HTTP path for tools/call.
func TestAdapter_Upstream_CallTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		require.Equal(t, "tools/call", req.Method)
		require.Equal(t, "get_file_contents", req.Params.Name)
		require.Equal(t, "README.md", req.Params.Arguments["path"])

		result := map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": "file contents here"},
			},
		}
		raw, _ := json.Marshal(result)
		resp := map[string]any{"jsonrpc": "2.0", "id": 1, "result": json.RawMessage(raw)}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(srv.Close)

	a := githubmcp.NewAdapter(srv.URL, "", discardLogger())
	result, err := a.CallTool(context.Background(), "get_file_contents", map[string]any{"path": "README.md"})
	require.NoError(t, err)

	raw, ok := result.(json.RawMessage)
	require.True(t, ok, "expected json.RawMessage from upstream call")
	require.Contains(t, string(raw), "file contents here")
}

// TestAdapter_Upstream_HTTPError verifies error propagation when the upstream
// returns a non-2xx status.
func TestAdapter_Upstream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	a := githubmcp.NewAdapter(srv.URL, "", discardLogger())
	_, err := a.ListTools(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "HTTP 500")
}

// TestAdapter_Upstream_RPCError verifies error propagation when the upstream
// returns a JSON-RPC error response.
func TestAdapter_Upstream_RPCError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(srv.Close)

	a := githubmcp.NewAdapter(srv.URL, "", discardLogger())
	_, err := a.ListTools(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "method not found")
}
