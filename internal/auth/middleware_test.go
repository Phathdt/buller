package auth_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/phathdt/buller/internal/auth"
	"github.com/stretchr/testify/require"
)

func newTestApp(v auth.Validator) *fiber.App {
	app := fiber.New()
	app.Use(auth.New(v))
	app.Get("/health", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "healthy"})
	})
	app.Get("/ready", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ready"})
	})
	app.Get("/ping", func(c fiber.Ctx) error {
		claims, ok := c.Locals("claims").(*auth.ExecutionClaims)
		if !ok || claims == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.JSON(fiber.Map{"org_id": claims.OrgID, "job_id": claims.JobID})
	})
	return app
}

func makeSignedToken(t *testing.T, c *auth.ExecutionClaims) string {
	t.Helper()
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(testSecret))
	require.NoError(t, err)
	return tok
}

func TestMiddleware_NoAuthHeader(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestMiddleware_ValidToken_Ping(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	token := makeSignedToken(t, validClaims())
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "org-1")
}

func TestMiddleware_ExpiredToken(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	c := validClaims()
	c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	token := makeSignedToken(t, c)

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestMiddleware_HealthSkipsAuth(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestMiddleware_ReadySkipsAuth(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestMiddleware_MalformedHeader(t *testing.T) {
	v := auth.NewHMACValidator([]byte(testSecret))
	app := newTestApp(v)

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Authorization", "Token notbearer")

	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
