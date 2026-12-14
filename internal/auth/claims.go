package auth

import "github.com/golang-jwt/jwt/v5"

// ExecutionClaims carries the execution-scoped identity issued by the control
// plane to the edge gateway. Each token authorizes exactly one job execution.
type ExecutionClaims struct {
	OrgID            string            `json:"org_id"`
	ProjectID        string            `json:"project_id"`
	JobID            string            `json:"job_id"`
	AllowedProviders []string          `json:"allowed_providers"`
	ToolPermissions  map[string]string `json:"tool_permissions"`
	jwt.RegisteredClaims
}

// claimsKey is an unexported type to prevent context key collisions across packages.
type claimsKey struct{}

// ClaimsContextKey is used to store and retrieve *ExecutionClaims in a request
// context. The auth middleware stores claims under this key so that net/http
// handlers mounted via the Fiber adaptor can retrieve them from r.Context().
var ClaimsContextKey = claimsKey{}
