package protocol_test

import (
	"encoding/json"
	"testing"

	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/stretchr/testify/require"
)

func TestRequest_UnmarshalRoundTrip(t *testing.T) {
	raw := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	var req protocol.Request
	require.NoError(t, json.Unmarshal([]byte(raw), &req))
	require.Equal(t, "2.0", req.JSONRPC)
	require.Equal(t, "tools/list", req.Method)
	require.Equal(t, float64(1), req.ID)
}

func TestRequest_WithParams(t *testing.T) {
	raw := `{"jsonrpc":"2.0","id":"abc","method":"tools/call","params":{"name":"github__create_pull_request","arguments":{"title":"test"}}}`
	var req protocol.Request
	require.NoError(t, json.Unmarshal([]byte(raw), &req))
	require.Equal(t, "tools/call", req.Method)
	require.Equal(t, "abc", req.ID)

	var params protocol.ToolCallParams
	require.NoError(t, json.Unmarshal(req.Params, &params))
	require.Equal(t, "github__create_pull_request", params.Name)
	require.Equal(t, "test", params.Arguments["title"])
}

func TestNewResult_MarshalRoundTrip(t *testing.T) {
	payload := protocol.ListToolsResult{
		Tools: []protocol.Tool{
			{Name: "github__get_file_contents", Description: "read a file"},
		},
	}
	resp := protocol.NewResult(42, payload)
	require.Equal(t, "2.0", resp.JSONRPC)
	require.Equal(t, 42, resp.ID)
	require.Nil(t, resp.Error)

	var got protocol.ListToolsResult
	require.NoError(t, json.Unmarshal(resp.Result, &got))
	require.Len(t, got.Tools, 1)
	require.Equal(t, "github__get_file_contents", got.Tools[0].Name)
}

func TestNewError_Fields(t *testing.T) {
	resp := protocol.NewError("req-1", protocol.CodeMethodNotFound, "method not found")
	require.Equal(t, "2.0", resp.JSONRPC)
	require.Equal(t, "req-1", resp.ID)
	require.Nil(t, resp.Result)
	require.NotNil(t, resp.Error)
	require.Equal(t, protocol.CodeMethodNotFound, resp.Error.Code)
	require.Equal(t, "method not found", resp.Error.Message)
}

func TestResponse_Marshal_OmitsNilError(t *testing.T) {
	resp := protocol.NewResult(1, map[string]string{"ok": "yes"})
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	require.NotContains(t, string(b), `"error"`)
}

func TestInitializeResult_Marshal(t *testing.T) {
	r := protocol.InitializeResult{
		ProtocolVersion: "2024-11-05",
		ServerInfo:      protocol.ServerInfo{Name: "buller-edge-mcp-gateway", Version: "0.1.0"},
	}
	b, err := json.Marshal(r)
	require.NoError(t, err)
	require.Contains(t, string(b), "2024-11-05")
	require.Contains(t, string(b), "buller-edge-mcp-gateway")
}
