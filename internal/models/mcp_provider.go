package models

import "time"

// MCPProvider represents an MCP provider configuration stored in the Control Plane.
type MCPProvider struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"org_id"`
	Alias     string    `json:"alias"`
	MCPURL    string    `json:"mcp_url"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// MCPBinding represents a project's access grant to an MCP provider.
type MCPBinding struct {
	ID         string    `json:"id"`
	ProjectID  string    `json:"project_id"`
	ProviderID string    `json:"provider_id"`
	Permission string    `json:"permission"` // "read" or "write"
	CreatedAt  time.Time `json:"created_at"`
}

// CreateMCPProviderRequest is the request body for POST /api/mcp/providers.
type CreateMCPProviderRequest struct {
	OrgID   string `json:"org_id"`
	Alias   string `json:"alias"   binding:"required"`
	MCPURL  string `json:"mcp_url" binding:"required"`
	Enabled *bool  `json:"enabled"` // nil → defaults to true
}

// CreateMCPBindingRequest is the request body for POST /api/projects/:id/mcp-bindings.
type CreateMCPBindingRequest struct {
	ProviderID string `json:"provider_id" binding:"required"`
	Permission string `json:"permission"` // "read" (default) or "write"
}

// ListMCPProvidersResponse is the response for GET /api/mcp/providers.
type ListMCPProvidersResponse struct {
	Providers []MCPProvider `json:"providers"`
}

// ListMCPBindingsResponse is the response for GET /api/projects/:id/mcp-bindings.
type ListMCPBindingsResponse struct {
	Bindings []MCPBinding `json:"bindings"`
}
