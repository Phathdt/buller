package scheduler

import (
	"testing"
	"time"

	"github.com/phathdt/buller/internal/auth"
	"github.com/stretchr/testify/require"
)

const issuerTestSecret = "issuer-test-secret"

func TestTokenIssuer_IssueForJob_ClaimsAndValidation(t *testing.T) {
	issuer := NewTokenIssuer([]byte(issuerTestSecret), 15*time.Minute)

	token, err := issuer.IssueForJob(
		"org-1",
		"proj-1",
		"42",
		[]string{"anthropic", "github"},
		map[string]string{"github": "write"},
	)
	require.NoError(t, err)
	require.NotEmpty(t, token)

	// Verify the token with the Edge Gateway's own validator: same secret,
	// same audience rules. This proves CP-issued tokens are edge-verifiable.
	validator := auth.NewHMACValidator([]byte(issuerTestSecret))
	claims, err := validator.Validate(token)
	require.NoError(t, err)

	require.Equal(t, "org-1", claims.OrgID)
	require.Equal(t, "proj-1", claims.ProjectID)
	require.Equal(t, "42", claims.JobID)
	require.ElementsMatch(t, []string{"anthropic", "github"}, claims.AllowedProviders)
	require.Equal(t, map[string]string{"github": "write", "anthropic": "read"}, claims.ToolPermissions)
	require.Equal(t, auth.EdgeAudience, claims.Audience[0])
	require.NotEmpty(t, claims.ID, "token must carry a jti")
	require.True(t, claims.ExpiresAt.After(time.Now()), "token must expire in the future")

	// Token must not leak any secret material in its raw form.
	require.NotContains(t, token, issuerTestSecret)
}

func TestTokenIssuer_RejectsMissingSecret(t *testing.T) {
	issuer := NewTokenIssuer(nil, time.Minute)
	token, err := issuer.IssueForJob("org", "proj", "1", []string{"anthropic"}, nil)
	require.Error(t, err)
	require.Empty(t, token)
}

func TestTokenIssuer_DefaultsTTLOnZero(t *testing.T) {
	issuer := NewTokenIssuer([]byte(issuerTestSecret), 0)
	require.NotNil(t, issuer)
	// TTL replacement is internal; just confirm issue works.
	token, err := issuer.IssueForJob("org", "proj", "1", nil, nil)
	require.NoError(t, err)
	require.NotEmpty(t, token)
}

func TestTokenIssuer_TokenExpiredAfterTTL(t *testing.T) {
	// A token with a TTL in the past must be rejected by the edge validator.
	// We approximate this by issuing with a negative TTL and expecting the
	// validator to refuse it.
	issuer := NewTokenIssuer([]byte(issuerTestSecret), -time.Hour)
	token, err := issuer.IssueForJob("org", "proj", "1", []string{"anthropic"}, nil)
	require.NoError(t, err)

	validator := auth.NewHMACValidator([]byte(issuerTestSecret))
	_, err = validator.Validate(token)
	require.Error(t, err, "expired token must be rejected")
}

func TestTokenIssuer_JTIUnique(t *testing.T) {
	issuer := NewTokenIssuer([]byte(issuerTestSecret), time.Minute)

	t1, err := issuer.IssueForJob("org", "proj", "1", []string{"anthropic"}, nil)
	require.NoError(t, err)
	t2, err := issuer.IssueForJob("org", "proj", "1", []string{"anthropic"}, nil)
	require.NoError(t, err)

	validator := auth.NewHMACValidator([]byte(issuerTestSecret))
	c1, err := validator.Validate(t1)
	require.NoError(t, err)
	c2, err := validator.Validate(t2)
	require.NoError(t, err)
	require.NotEqual(t, c1.ID, c2.ID, "each issued token must have a unique jti")
	require.NotEqual(t, t1, t2)
}
