// Package providers defines the MCPProvider interface that every upstream MCP
// server adapter must implement. Epic 3 ships one adapter: github.
package providers

import (
	"context"

	"github.com/phathdt/buller/internal/mcp/protocol"
)

// MCPProvider is an upstream MCP server client. Each implementation wraps one
// upstream MCP server and translates JSON-RPC tool calls into HTTP requests.
type MCPProvider interface {
	// Name returns the provider alias used as the namespace prefix, e.g. "github".
	Name() string

	// ListTools returns every tool exposed by this upstream provider. The names
	// returned here are un-namespaced (upstream names), e.g. "create_pull_request".
	ListTools(ctx context.Context) ([]protocol.Tool, error)

	// CallTool invokes the named tool (upstream, un-namespaced) with the given
	// arguments and returns the result. The result is provider-specific but
	// must be JSON-serialisable.
	CallTool(ctx context.Context, toolName string, args map[string]any) (any, error)
}
