package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/phathdt/buller/internal/auth"
	mcpgateway "github.com/phathdt/buller/internal/mcp/gateway"
	"github.com/phathdt/buller/internal/mcp/protocol"
	mcpproviders "github.com/phathdt/buller/internal/mcp/providers"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func discardLogger() zerolog.Logger { return zerolog.New(io.Discard) }

// stubProvider satisfies providers.MCPProvider for gateway tests.
type stubProvider struct {
	name         string
	tools        []protocol.Tool
	lastToolName string
	lastArgs     map[string]any
	callErr      error
}

func (p *stubProvider) Name() string { return p.name }

func (p *stubProvider) ListTools(ctx context.Context) ([]protocol.Tool, error) {
	return p.tools, nil
}

func (p *stubProvider) CallTool(ctx context.Context, toolName string, args map[string]any) (any, error) {
	if p.callErr != nil {
		return nil, p.callErr
	}
	p.lastToolName = toolName
	p.lastArgs = args
	return protocol.CallToolResult{
		Content: []protocol.ContentBlock{{Type: "text", Text: "called " + toolName}},
	}, nil
}

// newTestGateway builds a registry populated with github + jira stub tools,
// a stub provider map, and an MCPGateway. Returns the github stub for
// asserting call-through behaviour.
func newTestGateway(t *testing.T) (*mcpgateway.MCPGateway, *stubProvider) {
	t.Helper()
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name: "github",
		tools: []protocol.Tool{
			{Name: "create_pull_request", Description: "Open a PR", InputSchema: schema},
			{Name: "get_file_contents", Description: "Read a file", InputSchema: schema},
		},
	}
	jira := &stubProvider{
		name: "jira",
		tools: []protocol.Tool{
			{Name: "create_issue", Description: "Open a Jira issue", InputSchema: schema},
		},
	}
	reg := registry.New()
	reg.Register("github", gh.tools)
	reg.Register("jira", jira.tools)
	gw := mcpgateway.New(reg, map[string]mcpproviders.MCPProvider{
		"github": gh,
		"jira":   jira,
	}, nil, nil, discardLogger())
	return gw, gh
}

// withClaims builds a request whose context carries the supplied claims, then
// invokes the gateway directly as a net/http handler.
func serveMCP(gw *mcpgateway.MCPGateway, claims *auth.ExecutionClaims, body string) *http.Response {
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(body))
	if claims != nil {
		req = req.WithContext(context.WithValue(req.Context(), auth.ClaimsContextKey, claims))
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec.Result()
}

func readJSON(t *testing.T, resp *http.Response) protocol.Response {
	t.Helper()
	defer resp.Body.Close()
	var out protocol.Response
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func claimsFor(allowed []string, perms map[string]string) *auth.ExecutionClaims {
	return &auth.ExecutionClaims{
		OrgID:            "org-1",
		JobID:            "job-1",
		AllowedProviders: allowed,
		ToolPermissions:  perms,
	}
}

func TestGateway_RequiresClaims(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, nil, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestGateway_InvalidJSON(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `not json`)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGateway_Initialize(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `{"jsonrpc":"2.0","id":7,"method":"initialize"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.Equal(t, float64(7), parsed.ID)
	require.Nil(t, parsed.Error)
	require.NotNil(t, parsed.Result)

	var init protocol.InitializeResult
	require.NoError(t, json.Unmarshal(parsed.Result, &init))
	require.Equal(t, "2024-11-05", init.ProtocolVersion)
	require.Equal(t, "buller-edge-mcp-gateway", init.ServerInfo.Name)
	require.Equal(t, "0.1.0", init.ServerInfo.Version)
}

func TestGateway_ToolsList_FilteredByAllowedProviders(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.Nil(t, parsed.Error)

	var list protocol.ListToolsResult
	require.NoError(t, json.Unmarshal(parsed.Result, &list))
	require.Len(t, list.Tools, 2)
	for _, tool := range list.Tools {
		require.Contains(t, tool.Name, "github__")
	}
}

func TestGateway_ToolsList_MultipleProviders(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github", "jira"}, nil), `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	var list protocol.ListToolsResult
	require.NoError(t, json.Unmarshal(parsed.Result, &list))
	require.Len(t, list.Tools, 3)
}

func TestGateway_ToolsList_EmptyAllowed(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor(nil, nil), `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	var list protocol.ListToolsResult
	require.NoError(t, json.Unmarshal(parsed.Result, &list))
	require.Empty(t, list.Tools)
}

func TestGateway_ToolsCall_Success_ReadTool(t *testing.T) {
	gw, gh := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"path":"README.md"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.Nil(t, parsed.Error)
	require.NotNil(t, parsed.Result)

	var result protocol.CallToolResult
	require.NoError(t, json.Unmarshal(parsed.Result, &result))
	require.Len(t, result.Content, 1)
	require.Equal(t, "text", result.Content[0].Type)
	require.Contains(t, result.Content[0].Text, "called get_file_contents")

	// The gateway forwarded the upstream (un-namespaced) name and arguments.
	require.Equal(t, "get_file_contents", gh.lastToolName)
	require.Equal(t, "README.md", gh.lastArgs["path"])
}

func TestGateway_ToolsCall_Success_WriteToolWithWritePermission(t *testing.T) {
	gw, gh := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"github__create_pull_request","arguments":{"title":"x"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, map[string]string{"github": "write"}), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.Nil(t, parsed.Error)

	var result protocol.CallToolResult
	require.NoError(t, json.Unmarshal(parsed.Result, &result))
	require.Contains(t, result.Content[0].Text, "called create_pull_request")
	require.Equal(t, "create_pull_request", gh.lastToolName)
}

func TestGateway_ToolsCall_ProviderNotAllowed(t *testing.T) {
	gw, gh := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"github__get_file_contents"}}`
	resp := serveMCP(gw, claimsFor([]string{"jira"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "provider not allowed")
	require.Empty(t, gh.lastToolName, "provider must not be called when disallowed")
}

func TestGateway_ToolsCall_WriteBlockedByReadPermission(t *testing.T) {
	gw, gh := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"github__create_pull_request"}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, map[string]string{"github": "read"}), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "insufficient permissions")
	require.Empty(t, gh.lastToolName, "provider must not be called without write permission")
}

func TestGateway_ToolsCall_WriteBlockedWhenPermissionsAbsent(t *testing.T) {
	gw, gh := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"github__create_pull_request"}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "insufficient permissions")
	require.Empty(t, gh.lastToolName)
}

func TestGateway_ToolsCall_UnknownTool(t *testing.T) {
	gw, _ := newTestGateway(t)
	body := `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"github__nonexistent"}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, map[string]string{"github": "write"}), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Equal(t, protocol.CodeInvalidParams, parsed.Error.Code)
	require.Contains(t, parsed.Error.Message, "tool not found")
}

func TestGateway_ToolsCall_MissingParams(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `{"jsonrpc":"2.0","id":11,"method":"tools/call"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "requires params")
}

func TestGateway_ToolsCall_MissingName(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "params.name is required")
}

func TestGateway_ToolsCall_ProviderNotConfigured(t *testing.T) {
	// Registry knows github tools, but the providers map has no github entry.
	reg := registry.New()
	reg.Register("github", []protocol.Tool{{Name: "get_file_contents"}})
	gw := mcpgateway.New(reg, map[string]mcpproviders.MCPProvider{}, nil, nil, discardLogger())

	body := `{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"github__get_file_contents"}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "provider not configured")
}

func TestGateway_ToolsCall_UpstreamError(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:    "github",
		tools:   []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
		callErr: context.DeadlineExceeded,
	}
	reg := registry.New()
	reg.Register("github", gh.tools)
	gw := mcpgateway.New(reg, map[string]mcpproviders.MCPProvider{"github": gh}, nil, nil, discardLogger())

	body := `{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"github__get_file_contents"}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "tool call failed")
}

func TestGateway_UnknownMethod(t *testing.T) {
	gw, _ := newTestGateway(t)
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), `{"jsonrpc":"2.0","id":15,"method":"resources/list"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Equal(t, protocol.CodeMethodNotFound, parsed.Error.Code)
	require.Contains(t, parsed.Error.Message, "method not found")
}

// --- security hooks: arg validation and audit logging ---

// buildSecuredGateway wires an MCPGateway with a real ArgValidator and an
// in-memory audit log so tests can assert blocked calls and audit entries.
func buildSecuredGateway(t *testing.T, gh *stubProvider) (*mcpgateway.MCPGateway, *security.InMemoryAuditLog) {
	t.Helper()
	reg := registry.New()
	reg.Register("github", gh.tools)
	auditor := security.NewInMemoryAuditLog()
	gw := mcpgateway.New(reg, map[string]mcpproviders.MCPProvider{"github": gh},
		security.NewArgValidator(), auditor, discardLogger())
	return gw, auditor
}

func TestGateway_ToolsCall_PathTraversalArgsBlocked(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:  "github",
		tools: []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
	}
	gw, auditor := buildSecuredGateway(t, gh)

	body := `{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"path":"../../etc/passwd"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Contains(t, parsed.Error.Message, "invalid tool arguments")
	require.Empty(t, gh.lastToolName, "provider must not be called when arg validation fails")

	events := auditor.Events()
	require.Len(t, events, 1)
	require.True(t, events[0].Blocked)
	require.Equal(t, "arg_validation_failed", events[0].BlockReason)
}

func TestGateway_ToolsCall_TemplateInjectionArgsBlocked(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:  "github",
		tools: []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
	}
	gw, auditor := buildSecuredGateway(t, gh)

	body := `{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"query":"{{.Secret}}"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Empty(t, gh.lastToolName)

	events := auditor.Events()
	require.Len(t, events, 1)
	require.True(t, events[0].Blocked)
}

func TestGateway_ToolsCall_CleanArgsAudited(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:  "github",
		tools: []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
	}
	gw, auditor := buildSecuredGateway(t, gh)

	body := `{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"path":"README.md"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.Nil(t, parsed.Error)

	events := auditor.Events()
	require.Len(t, events, 1)
	require.False(t, events[0].Blocked)
	require.Equal(t, "mcp", events[0].RequestType)
	require.Equal(t, "github__get_file_contents", events[0].ToolName)
	require.Equal(t, "github", events[0].Provider)
	require.Equal(t, "job-1", events[0].JobID)
	require.Equal(t, http.StatusOK, events[0].StatusCode)
	require.NotEmpty(t, events[0].TraceID)
}

func TestGateway_ToolsCall_MetadataEndpointArgsBlocked(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:  "github",
		tools: []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
	}
	gw, _ := buildSecuredGateway(t, gh)

	body := `{"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"url":"http://169.254.169.254/latest/meta-data"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	parsed := readJSON(t, resp)
	require.NotNil(t, parsed.Error)
	require.Empty(t, gh.lastToolName)
}

func TestGateway_ResponseCarriesTraceHeader(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	gh := &stubProvider{
		name:  "github",
		tools: []protocol.Tool{{Name: "get_file_contents", InputSchema: schema}},
	}
	gw, _ := buildSecuredGateway(t, gh)

	body := `{"jsonrpc":"2.0","id":24,"method":"tools/call","params":{"name":"github__get_file_contents","arguments":{"path":"README.md"}}}`
	resp := serveMCP(gw, claimsFor([]string{"github"}, nil), body)
	require.NotEmpty(t, resp.Header.Get("X-Trace-ID"))
}
