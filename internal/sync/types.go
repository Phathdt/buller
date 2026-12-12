// Package sync implements the periodic configuration pull from the Control
// Plane into the Edge Gateway's local ProviderCache.
package sync

// EdgeConfig is the payload returned by GET /api/edge/config on the Control
// Plane. The Edge Gateway uses it to update its in-memory provider state
// without a service restart.
type EdgeConfig struct {
	LLMProviders       []LLMProviderEntry       `json:"llm_providers"`
	MCPProviders       []MCPProviderEntry       `json:"mcp_providers"`
	ProjectLLMBindings []ProjectLLMBindingEntry `json:"project_llm_bindings"`
	ProjectMCPBindings []ProjectMCPBindingEntry `json:"project_mcp_bindings"`
}

// LLMProviderEntry is a single LLM provider record from the Control Plane.
type LLMProviderEntry struct {
	ID      string `json:"id"`
	OrgID   string `json:"org_id"`
	Alias   string `json:"alias"`
	BaseURL string `json:"base_url"`
	Enabled bool   `json:"enabled"`
}

// MCPProviderEntry is a single MCP provider record from the Control Plane.
type MCPProviderEntry struct {
	ID      string `json:"id"`
	OrgID   string `json:"org_id"`
	Alias   string `json:"alias"`
	MCPURL  string `json:"mcp_url"`
	Enabled bool   `json:"enabled"`
}

// ProjectLLMBindingEntry records which LLM provider a project may access and
// at what permission level.
type ProjectLLMBindingEntry struct {
	ID         string `json:"id"`
	ProjectID  string `json:"project_id"`
	ProviderID string `json:"provider_id"`
	Permission string `json:"permission"` // "read" or "write"
}

// ProjectMCPBindingEntry records which MCP provider a project may access and
// at what permission level.
type ProjectMCPBindingEntry struct {
	ID         string `json:"id"`
	ProjectID  string `json:"project_id"`
	ProviderID string `json:"provider_id"`
	Permission string `json:"permission"` // "read" or "write"
}
