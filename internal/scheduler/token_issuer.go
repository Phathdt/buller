package scheduler

import (
	"fmt"
	"maps"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/auth"
)

// TokenIssuer signs execution JWTs for the Control Plane to hand to the Runner
// at job dispatch time. The resulting token is injected into the execution
// container as EDGE_JWT and validated by the Edge Gateway's HMACValidator.
type TokenIssuer struct {
	secret []byte
	ttl    time.Duration
}

// NewTokenIssuer returns a TokenIssuer bound to the given HMAC secret and TTL.
// A zero or unset TTL is replaced by a 15-minute default. A negative TTL is
// kept as-is so callers can produce already-expired tokens in tests.
func NewTokenIssuer(secret []byte, ttl time.Duration) *TokenIssuer {
	if ttl == 0 {
		ttl = 15 * time.Minute
	}
	return &TokenIssuer{secret: secret, ttl: ttl}
}

// IssueForJob builds and signs an HS256 execution JWT. Claims include:
//   - org_id, project_id, job_id as supplied by the caller
//   - allowed_providers from the caller's provider list
//   - tool_permissions from the caller's permission map (defaults "read" per provider)
//   - aud "edge-gateway", exp now+ttl, jti (UUID v4)
//
// The token is self-contained: the Edge Gateway enforces authorization from
// the claims alone without calling back to the Control Plane.
func (i *TokenIssuer) IssueForJob(
	orgID string,
	projectID string,
	jobID string,
	allowedProviders []string,
	toolPermissions map[string]string,
) (string, error) {
	if len(i.secret) == 0 {
		return "", fmt.Errorf("token issuer: EDGE_JWT_SECRET is not set")
	}

	// Default tool permissions to "read" for every allowed provider that the
	// caller did not supply an explicit entry for.
	perms := make(map[string]string, len(allowedProviders))
	for _, p := range allowedProviders {
		perms[p] = "read"
	}
	maps.Copy(perms, toolPermissions)

	claims := auth.ExecutionClaims{
		OrgID:            orgID,
		ProjectID:        projectID,
		JobID:            jobID,
		AllowedProviders: allowedProviders,
		ToolPermissions:  perms,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.New().String(),
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(i.ttl)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(i.secret)
	if err != nil {
		return "", fmt.Errorf("token issuer: sign: %w", err)
	}
	return signed, nil
}
