package notionmcp_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	notionmcp "github.com/phathdt/buller/internal/mcp/providers/notion"
	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func discardLogger() zerolog.Logger { return zerolog.New(io.Discard) }

// TestAdapter_StubMode_ListTools verifies the stub tool list is returned when
// no upstream URL is configured. No network call must be made.
func TestAdapter_StubMode_ListTools(t *testing.T) {
	a := notionmcp.NewAdapter("", discardLogger())
	tools, err := a.ListTools(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, tools)

	names := make(map[string]bool, len(tools))
	for _, tool := range tools {
		names[tool.Name] = true
	}
	require.True(t, names["API-run-notioncom-search"], "expected API-run-notioncom-search in stub list")
	require.True(t, names["API-retrieve-a-page"], "expected API-retrieve-a-page in stub list")
	require.True(t, names["API-create-a-page"], "expected API-create-a-page in stub list")
	require.True(t, names["API-query-a-database"], "expected API-query-a-database in stub list")
	require.True(t, names["API-append-block-children"], "expected API-append-block-children in stub list")
}

// TestAdapter_StubMode_CallTool verifies the stub call returns a synthetic
// content block without hitting any network endpoint.
func TestAdapter_StubMode_CallTool(t *testing.T) {
	a := notionmcp.NewAdapter("", discardLogger())
	result, err := a.CallTool(context.Background(), "API-create-a-page", map[string]any{"parent": "page-id"})
	require.NoError(t, err)

	ctr, ok := result.(protocol.CallToolResult)
	require.True(t, ok, "expected CallToolResult from stub mode")
	require.Len(t, ctr.Content, 1)
	require.Equal(t, "text", ctr.Content[0].Type)
	require.Contains(t, ctr.Content[0].Text, "API-create-a-page")
}

// TestAdapter_Name verifies the expected provider alias.
func TestAdapter_Name(t *testing.T) {
	a := notionmcp.NewAdapter("", discardLogger())
	require.Equal(t, "notion", a.Name())
}

// TestAdapter_Upstream_ListTools exercises the HTTP path against a local stub
// server.
func TestAdapter_Upstream_ListTools(t *testing.T) {
	tools := []protocol.Tool{
		{Name: "API-run-notioncom-search", Description: "Search pages and databases"},
		{Name: "API-create-a-page", Description: "Create a new page"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)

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

	a := notionmcp.NewAdapter(srv.URL, discardLogger())
	got, err := a.ListTools(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "API-run-notioncom-search", got[0].Name)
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
		require.Equal(t, "API-retrieve-a-page", req.Params.Name)
		require.Equal(t, "page-abc", req.Params.Arguments["page_id"])

		result := map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": "page contents here"},
			},
		}
		raw, _ := json.Marshal(result)
		resp := map[string]any{"jsonrpc": "2.0", "id": 1, "result": json.RawMessage(raw)}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(resp))
	}))
	t.Cleanup(srv.Close)

	a := notionmcp.NewAdapter(srv.URL, discardLogger())
	result, err := a.CallTool(context.Background(), "API-retrieve-a-page", map[string]any{"page_id": "page-abc"})
	require.NoError(t, err)

	raw, ok := result.(json.RawMessage)
	require.True(t, ok, "expected json.RawMessage from upstream call")
	require.Contains(t, string(raw), "page contents here")
}

// TestAdapter_Upstream_HTTPError verifies error propagation when the upstream
// returns a non-2xx status.
func TestAdapter_Upstream_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	a := notionmcp.NewAdapter(srv.URL, discardLogger())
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

	a := notionmcp.NewAdapter(srv.URL, discardLogger())
	_, err := a.ListTools(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "method not found")
}
