package auth_test

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/phathdt/buller/internal/auth"
	"github.com/stretchr/testify/require"
)

const testSecret = "test-secret-key"

func makeToken(t *testing.T, claims *auth.ExecutionClaims, secret string) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(secret))
	require.NoError(t, err)
	return signed
}

func validClaims() *auth.ExecutionClaims {
	return &auth.ExecutionClaims{
		OrgID:     "org-1",
		ProjectID: "proj-1",
		JobID:     "job-1",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-unique-123",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
}

func TestHMACValidator_ValidToken(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	token := makeToken(t, validClaims(), testSecret)

	claims, err := v.Validate(token)
	require.NoError(t, err)
	require.Equal(t, "org-1", claims.OrgID)
	require.Equal(t, "job-1", claims.JobID)
}

func TestHMACValidator_ExpiredToken(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	c := validClaims()
	c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Hour))
	token := makeToken(t, c, testSecret)

	_, err := v.Validate(token)
	require.Error(t, err)
}

func TestHMACValidator_WrongAudience(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	c := validClaims()
	c.Audience = jwt.ClaimStrings{"wrong-audience"}
	token := makeToken(t, c, testSecret)

	_, err := v.Validate(token)
	require.Error(t, err)
}

func TestHMACValidator_BadSignature(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	token := makeToken(t, validClaims(), "different-secret")

	_, err := v.Validate(token)
	require.Error(t, err)
}

func TestHMACValidator_MissingJTI(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	c := validClaims()
	c.ID = ""
	token := makeToken(t, c, testSecret)

	_, err := v.Validate(token)
	require.Error(t, err)
	require.Contains(t, err.Error(), "jti")
}

func TestHMACValidator_MissingExpiration(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	c := validClaims()
	c.ExpiresAt = nil
	token := makeToken(t, c, testSecret)

	_, err := v.Validate(token)
	require.Error(t, err)
}
