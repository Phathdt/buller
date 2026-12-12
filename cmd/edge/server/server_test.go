package server_test

import (
	"bytes"
	"context"
	"fmt"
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
	llmgateway "github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

const serverTestSecret = "server-test-secret"

// serverStubKeyStore is a fixed key map for LLM route tests.
type serverStubKeyStore struct{ m map[string]string }

func (s *serverStubKeyStore) Get(alias string) (string, error) {
	v, ok := s.m[alias]
	if !ok {
		return "", fmt.Errorf("unknown provider %q", alias)
	}
	return v, nil
}

// serverStubProvider satisfies providers.Provider, forwarding translated bodies
// unchanged to the upstream URL supplied at construction time.
type serverStubProvider struct{ baseURL string }

func (p *serverStubProvider) Name() string        { return "anthropic" }
func (p *serverStubProvider) UpstreamURL() string { return p.baseURL }
func (p *serverStubProvider) TranslateRequest(body []byte, _ string) ([]byte, string, error) {
	return body, "/v1/messages", nil
}
func (p *serverStubProvider) BuildRequest(ctx context.Context, body []byte, path string, apiKey string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("content-type", "application/json")
	return req, nil
}

// buildServerWithGateway wires a full LLM gateway pointing at the given upstream
// stub server and mounts it on a Server alongside the standard auth middleware.
func buildServerWithGateway(t *testing.T, upstream *httptest.Server, rec *usage.InMemoryRecorder) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	r := router.NewWithRoutes(map[string]router.Route{
		"claude-sonnet-5-5": {Provider: "anthropic", Model: "claude-sonnet-5-5"},
	})
	ks := &serverStubKeyStore{m: map[string]string{"anthropic": "sk-srv-test"}}
	prov := &serverStubProvider{baseURL: upstream.URL}
	gw := llmgateway.New(r, ks, map[string]providers.Provider{prov.Name(): prov}, rec, logger)
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), gw)
}

// signedExecTokenWithProviders creates a JWT whose AllowedProviders field
// contains the supplied list.
func signedExecTokenWithProviders(t *testing.T, allowedProviders []string) string {
	t.Helper()
	claims := &auth.ExecutionClaims{
		OrgID:            "org-9",
		JobID:            "job-9",
		AllowedProviders: allowedProviders,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-srv-llm",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(serverTestSecret))
	require.NoError(t, err)
	return tok
}

func newTestServer(t *testing.T) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	// llmGateway is nil — tests only exercise health/auth routes.
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil)
}

func signedExecToken(t *testing.T) string {
	return signedExecTokenWithProviders(t, nil)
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

func TestServer_ChatCompletionsRequiresAuth(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_ChatCompletionsProxiesWithClaims(t *testing.T) {
	var gotPath, gotAPIKey, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		gotBody = string(b)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","content":[{"type":"text","text":"hello"}]}`))
	}))
	t.Cleanup(upstream.Close)

	rec := usage.NewInMemoryRecorder()
	s := buildServerWithGateway(t, upstream, rec)

	reqBody := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(reqBody))
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecTokenWithProviders(t, []string{"anthropic"}))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(respBody), "msg_1")

	// The gateway saw the claims across the fiber -> adaptor boundary, enforced
	// allowed_providers, rewrote the upstream path, and injected the provider key.
	require.Equal(t, "/v1/messages", gotPath)
	require.Equal(t, "sk-srv-test", gotAPIKey)
	require.Contains(t, gotBody, `"messages"`)
	require.NotContains(t, gotBody, "Bearer ")

	require.Len(t, rec.Records(), 1)
	record := rec.Records()[0]
	require.Equal(t, "anthropic", record.Provider)
	require.Equal(t, "claude-sonnet-5-5", record.Model)
	require.Equal(t, http.StatusOK, record.StatusCode)
	require.Equal(t, "org-9", record.OrgID)
	require.Equal(t, "job-9", record.JobID)
}

func TestServer_ChatCompletionsProviderNotAllowed(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream must not be called when the provider is disallowed")
	}))
	t.Cleanup(upstream.Close)

	rec := usage.NewInMemoryRecorder()
	s := buildServerWithGateway(t, upstream, rec)

	reqBody := `{"model":"claude-sonnet-5-5","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(reqBody))
	// Token authorizes only "openai", so the anthropic route must be rejected.
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecTokenWithProviders(t, []string{"openai"}))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "provider not allowed")
	require.Empty(t, rec.Records())
}
