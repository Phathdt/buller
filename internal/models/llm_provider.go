package models

import "time"

// LLMProvider represents an LLM provider configuration stored in the Control Plane.
type LLMProvider struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"org_id"`
	Alias     string    `json:"alias"`
	BaseURL   string    `json:"base_url"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// LLMBinding represents a project's access grant to an LLM provider.
type LLMBinding struct {
	ID         string    `json:"id"`
	ProjectID  string    `json:"project_id"`
	ProviderID string    `json:"provider_id"`
	Permission string    `json:"permission"` // "read" or "write"
	CreatedAt  time.Time `json:"created_at"`
}

// CreateLLMProviderRequest is the request body for POST /api/llm/providers.
type CreateLLMProviderRequest struct {
	OrgID   string `json:"org_id"`
	Alias   string `json:"alias"  binding:"required"`
	BaseURL string `json:"base_url"`
	Enabled *bool  `json:"enabled"` // nil → defaults to true
}

// CreateLLMBindingRequest is the request body for POST /api/projects/:id/llm-bindings.
type CreateLLMBindingRequest struct {
	ProviderID string `json:"provider_id" binding:"required"`
	Permission string `json:"permission"` // "read" (default) or "write"
}

// ListLLMProvidersResponse is the response for GET /api/llm/providers.
type ListLLMProvidersResponse struct {
	Providers []LLMProvider `json:"providers"`
}

// ListLLMBindingsResponse is the response for GET /api/projects/:id/llm-bindings.
type ListLLMBindingsResponse struct {
	Bindings []LLMBinding `json:"bindings"`
}
