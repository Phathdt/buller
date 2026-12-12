package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/phathdt/buller/cmd/edge/server"
	"github.com/phathdt/buller/cmd/edge/telemetry"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/config"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const serverTestSecret = "server-test-secret"

func newTestServer(t *testing.T) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder())
}

func signedExecToken(t *testing.T) string {
	t.Helper()
	claims := &auth.ExecutionClaims{
		OrgID:  "org-9",
		JobID:  "job-9",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-server-test",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(serverTestSecret))
	require.NoError(t, err)
	return tok
}

func TestServer_HealthWithoutAuth(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestServer_ReadyWithoutAuth(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestServer_PingRequiresAuth(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_PingWithValidToken(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecToken(t))

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "org-9")
	require.Contains(t, string(body), "job-9")
}
