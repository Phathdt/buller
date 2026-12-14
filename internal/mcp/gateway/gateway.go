// Package gateway implements the MCP gateway handler for POST /mcp.
// It speaks JSON-RPC 2.0 over HTTP POST (MCP Streamable HTTP transport,
// non-streaming subset for Epic 3). Each request body carries one JSON-RPC
// message; each response is one JSON-RPC response object.
//
// Flow:
//  1. Extract ExecutionClaims from r.Context() — set by the Fiber auth
//     middleware via fasthttp user values.
//  2. Decode the JSON-RPC request from the body.
//  3. Dispatch by method: initialize, tools/list, tools/call, or error -32601.
//  4. For tools/call: namespace lookup → provider check → permission check →
//     upstream call → result.
package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/mcp/protocol"
	"github.com/phathdt/buller/internal/mcp/providers"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
)

// initializeResult is the static capabilities response for the initialize method.
var initializeResult = protocol.InitializeResult{
	ProtocolVersion: "2024-11-05",
	Capabilities:    protocol.Capabilities{},
	ServerInfo: protocol.ServerInfo{
		Name:    "buller-edge-mcp-gateway",
		Version: "0.1.0",
	},
}

// MCPGateway is an http.Handler for POST /mcp. It is mounted on the Fiber app
// via adaptor.HTTPHandler so claims from the Fiber auth middleware are
// accessible via r.Context().Value(auth.ClaimsContextKey).
type MCPGateway struct {
	registry     *registry.ToolRegistry
	providers    map[string]providers.MCPProvider
	argValidator *security.ArgValidator
	auditor      security.AuditLogger
	logger       zerolog.Logger
}

// New creates an MCPGateway.
func New(
	reg *registry.ToolRegistry,
	provs map[string]providers.MCPProvider,
	argValidator *security.ArgValidator,
	auditor security.AuditLogger,
	logger zerolog.Logger,
) *MCPGateway {
	return &MCPGateway{
		registry:     reg,
		providers:    provs,
		argValidator: argValidator,
		auditor:      auditor,
		logger:       logger.With().Str("component", "mcp-gateway").Logger(),
	}
}

// ServeHTTP handles POST /mcp.
func (g *MCPGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	traceID := uuid.New().String()
	w.Header().Set("X-Trace-ID", traceID)

	// 1. Extract claims — set by the Fiber auth middleware.
	claims, ok := r.Context().Value(auth.ClaimsContextKey).(*auth.ExecutionClaims)
	if !ok || claims == nil {
		writeJSON(w, http.StatusUnauthorized, protocol.NewError(nil, protocol.CodeInternalError, "unauthorized"))
		return
	}

	// 2. Decode JSON-RPC request.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.NewError(nil, protocol.CodeInvalidParams, "failed to read request body"))
		return
	}
	_ = r.Body.Close()

	var req protocol.Request
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, protocol.NewError(nil, protocol.CodeInvalidParams, "invalid JSON-RPC request: "+err.Error()))
		return
	}

	// 3. Dispatch.
	var resp protocol.Response
	switch req.Method {
	case "initialize":
		resp = g.handleInitialize(req)
	case "tools/list":
		resp = g.handleToolsList(req, claims)
	case "tools/call":
		resp = g.handleToolsCall(r, req, claims, traceID, start)
	default:
		resp = protocol.NewError(req.ID, protocol.CodeMethodNotFound, "method not found: "+req.Method)
	}

	writeJSON(w, http.StatusOK, resp)
}

func (g *MCPGateway) handleInitialize(req protocol.Request) protocol.Response {
	return protocol.NewResult(req.ID, initializeResult)
}

func (g *MCPGateway) handleToolsList(req protocol.Request, claims *auth.ExecutionClaims) protocol.Response {
	tools := g.registry.ListForProviders(claims.AllowedProviders)
	if tools == nil {
		tools = []protocol.Tool{}
	}
	return protocol.NewResult(req.ID, protocol.ListToolsResult{Tools: tools})
}

func (g *MCPGateway) handleToolsCall(r *http.Request, req protocol.Request, claims *auth.ExecutionClaims, traceID string, start time.Time) protocol.Response {
	if req.Params == nil {
		return protocol.NewError(req.ID, protocol.CodeInvalidParams, "tools/call requires params")
	}

	var params protocol.ToolCallParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return protocol.NewError(req.ID, protocol.CodeInvalidParams, "invalid tools/call params: "+err.Error())
	}
	if params.Name == "" {
		return protocol.NewError(req.ID, protocol.CodeInvalidParams, "tools/call params.name is required")
	}

	// Namespace lookup.
	entry, found := g.registry.Lookup(params.Name)
	if !found {
		return protocol.NewError(req.ID, protocol.CodeInvalidParams, "tool not found: "+params.Name)
	}

	// Provider allowlist check.
	if !registry.AllowedProviders(claims.AllowedProviders, entry.Provider) {
		return protocol.NewError(req.ID, protocol.CodeInvalidParams, "provider not allowed: "+entry.Provider)
	}

	// Write-op permission check.
	if registry.IsWriteOp(entry.UpstreamName) {
		if claims.ToolPermissions == nil || claims.ToolPermissions[entry.Provider] != "write" {
			return protocol.NewError(req.ID, protocol.CodeInvalidParams, "insufficient permissions: tool "+params.Name+" requires write permission for provider "+entry.Provider)
		}
	}

	// Resolve provider.
	prov, ok := g.providers[entry.Provider]
	if !ok {
		g.logger.Error().Str("provider", entry.Provider).Msg("provider registered in registry but missing from providers map")
		return protocol.NewError(req.ID, protocol.CodeInternalError, "provider not configured: "+entry.Provider)
	}

	// Arg validation: reject path traversal and injection patterns before
	// forwarding arguments to the upstream provider.
	if g.argValidator != nil && params.Arguments != nil {
		if err := g.argValidator.Validate(params.Arguments); err != nil {
			g.logger.Warn().Err(err).Str("tool", params.Name).Str("trace_id", traceID).Msg("arg validation blocked tool call")
			g.emitAuditEvent(traceID, claims, entry.Provider, params.Name,
				http.StatusBadRequest, time.Since(start).Milliseconds(), true, "arg_validation_failed")
			return protocol.NewError(req.ID, protocol.CodeInvalidParams, "invalid tool arguments: suspicious content detected")
		}
	}

	// Call upstream.
	result, err := prov.CallTool(r.Context(), entry.UpstreamName, params.Arguments)
	if err != nil {
		g.logger.Error().Err(err).Str("tool", params.Name).Msg("upstream tool call failed")
		g.emitAuditEvent(traceID, claims, entry.Provider, params.Name,
			http.StatusInternalServerError, time.Since(start).Milliseconds(), false, "")
		return protocol.NewError(req.ID, protocol.CodeInternalError, "tool call failed: "+err.Error())
	}

	g.emitAuditEvent(traceID, claims, entry.Provider, params.Name,
		http.StatusOK, time.Since(start).Milliseconds(), false, "")

	// Wrap in MCP tool result shape when the upstream returns a raw value that
	// is not already a CallToolResult.
	switch v := result.(type) {
	case protocol.CallToolResult:
		return protocol.NewResult(req.ID, v)
	case json.RawMessage:
		// Upstream returned its own JSON — embed as a text block so the client
		// always receives a consistent CallToolResult envelope.
		return protocol.NewResult(req.ID, protocol.CallToolResult{
			Content: []protocol.ContentBlock{
				{Type: "text", Text: string(v)},
			},
		})
	default:
		// Marshal the value and embed it as a text block.
		b, err := json.Marshal(result)
		if err != nil {
			return protocol.NewError(req.ID, protocol.CodeInternalError, "failed to encode tool result")
		}
		return protocol.NewResult(req.ID, protocol.CallToolResult{
			Content: []protocol.ContentBlock{
				{Type: "text", Text: string(b)},
			},
		})
	}
}

// emitAuditEvent writes a structured audit entry for an MCP tool call. It
// never includes JWT values, API keys, or raw argument values.
func (g *MCPGateway) emitAuditEvent(traceID string, claims *auth.ExecutionClaims, provider, toolName string, statusCode int, latencyMs int64, blocked bool, reason string) {
	if g.auditor == nil {
		return
	}
	g.auditor.Log(security.AuditEvent{
		TraceID:     traceID,
		JobID:       claims.JobID,
		OrgID:       claims.OrgID,
		Provider:    provider,
		RequestType: "mcp",
		ToolName:    toolName,
		StatusCode:  statusCode,
		LatencyMs:   latencyMs,
		Blocked:     blocked,
		BlockReason: reason,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Nothing useful can be done here — headers are already sent.
		return
	}
}
