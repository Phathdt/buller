package server_test

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/phathdt/buller/internal/github/credential"
	llmgateway "github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
	mcpgateway "github.com/phathdt/buller/internal/mcp/gateway"
	"github.com/phathdt/buller/internal/mcp/protocol"
	mcpproviders "github.com/phathdt/buller/internal/mcp/providers"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/phathdt/buller/internal/security"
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
	gw := llmgateway.New(r, ks, map[string]providers.Provider{prov.Name(): prov}, rec, nil, nil, logger)
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), gw, nil, nil, nil, nil, nil, nil, nil)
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
	// llmGateway and mcpGateway are nil — tests only exercise health/auth routes.
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil, nil, nil, nil, nil, nil, nil, nil)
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

// serverStubMCPProvider satisfies mcpproviders.MCPProvider for server-level
// MCP gateway tests.
type serverStubMCPProvider struct{}

func (p *serverStubMCPProvider) Name() string { return "github" }
func (p *serverStubMCPProvider) ListTools(_ context.Context) ([]protocol.Tool, error) {
	return []protocol.Tool{{Name: "get_file_contents", Description: "read a file"}}, nil
}
func (p *serverStubMCPProvider) CallTool(_ context.Context, toolName string, _ map[string]any) (any, error) {
	return protocol.CallToolResult{
		Content: []protocol.ContentBlock{{Type: "text", Text: "ok " + toolName}},
	}, nil
}

// buildServerWithMCPGateway wires a minimal MCP gateway (stub provider, no LLM
// gateway) and returns a Server for route-level integration tests.
func buildServerWithMCPGateway(t *testing.T) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))

	prov := &serverStubMCPProvider{}
	reg := registry.New()
	tools, _ := prov.ListTools(context.Background())
	reg.Register("github", tools)
	mcpGW := mcpgateway.New(reg, map[string]mcpproviders.MCPProvider{"github": prov}, nil, nil, logger)

	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil, mcpGW, nil, nil, nil, nil, nil, nil)
}

// buildServerWithRateLimiter wires a Server with a strict per-jti limiter so
// tests can assert the 429 path end to end.
func buildServerWithRateLimiter(t *testing.T) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	limiter := security.NewTokenBucketLimiter(0, 1) // one request per jti, no refill
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil, nil, limiter, nil, nil, nil, nil, nil)
}

func TestServer_RateLimit_Returns429AfterBurst(t *testing.T) {
	s := buildServerWithRateLimiter(t)
	token := signedExecToken(t)

	first := httptest.NewRequest(http.MethodGet, "/ping", nil)
	first.Header.Set(fiber.HeaderAuthorization, "Bearer "+token)
	resp, err := s.Test(first)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	second := httptest.NewRequest(http.MethodGet, "/ping", nil)
	second.Header.Set(fiber.HeaderAuthorization, "Bearer "+token)
	resp2, err := s.Test(second)
	require.NoError(t, err)
	defer resp2.Body.Close()
	require.Equal(t, http.StatusTooManyRequests, resp2.StatusCode)

	body, err := io.ReadAll(resp2.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), "rate limit exceeded")
}

func TestServer_RateLimit_IndependentTokensNotThrottled(t *testing.T) {
	s := buildServerWithRateLimiter(t)

	// Same jti exhausts its bucket.
	for range 2 {
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecToken(t))
		resp, err := s.Test(req)
		require.NoError(t, err)
		resp.Body.Close()
	}

	// A token with a different jti still passes — it has its own bucket.
	claims := &auth.ExecutionClaims{
		OrgID: "org-9",
		JobID: "job-9",
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-other",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(serverTestSecret))
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+tok)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

// signedExecTokenFull creates a JWT with AllowedProviders and ToolPermissions.
func signedExecTokenFull(t *testing.T, allowed []string, perms map[string]string) string {
	t.Helper()
	claims := &auth.ExecutionClaims{
		OrgID:            "org-9",
		JobID:            "job-9",
		AllowedProviders: allowed,
		ToolPermissions:  perms,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-mcp-test",
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(serverTestSecret))
	require.NoError(t, err)
	return tok
}

func TestServer_MCPRequiresAuth(t *testing.T) {
	s := buildServerWithMCPGateway(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_MCPInitialize(t *testing.T) {
	s := buildServerWithMCPGateway(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecTokenFull(t, []string{"github"}, nil))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var mcpResp protocol.Response
	require.NoError(t, json.Unmarshal(respBody, &mcpResp))
	require.Nil(t, mcpResp.Error)

	var init protocol.InitializeResult
	require.NoError(t, json.Unmarshal(mcpResp.Result, &init))
	require.Equal(t, "2024-11-05", init.ProtocolVersion)
	require.Equal(t, "buller-edge-mcp-gateway", init.ServerInfo.Name)
}

func TestServer_MCPToolsList(t *testing.T) {
	s := buildServerWithMCPGateway(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecTokenFull(t, []string{"github"}, nil))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var mcpResp protocol.Response
	require.NoError(t, json.Unmarshal(respBody, &mcpResp))
	require.Nil(t, mcpResp.Error)

	var list protocol.ListToolsResult
	require.NoError(t, json.Unmarshal(mcpResp.Result, &list))
	require.Len(t, list.Tools, 1)
	require.Equal(t, "github__get_file_contents", list.Tools[0].Name)
}


func TestServer_MessagesRequiresAuth(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_MessagesPassthroughWithClaims(t *testing.T) {
	var gotPath, gotAPIKey string
	var gotBody []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		gotBody = b
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_pass","type":"message"}`))
	}))
	t.Cleanup(upstream.Close)

	rec := usage.NewInMemoryRecorder()
	s := buildServerWithGateway(t, upstream, rec)

	reqBody := `{"model":"claude-sonnet-5-5","system":"sys prompt","messages":[{"role":"user","content":"hi"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewBufferString(reqBody))
	req.Header.Set(fiber.HeaderAuthorization, "Bearer "+signedExecTokenWithProviders(t, []string{"anthropic"}))
	req.Header.Set(fiber.HeaderContentType, "application/json")

	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(respBody), "msg_pass")

	// Passthrough semantics: the upstream saw /v1/messages, the real provider
	// key (not the caller's JWT), and the original body fields untouched.
	require.Equal(t, "/v1/messages", gotPath)
	require.Equal(t, "sk-srv-test", gotAPIKey)
	require.Contains(t, string(gotBody), `"system":"sys prompt"`)
	require.Contains(t, string(gotBody), `"claude-sonnet-5-5"`)
	require.NotContains(t, string(gotBody), "Bearer ")

	require.Len(t, rec.Records(), 1)
	record := rec.Records()[0]
	require.Equal(t, "anthropic", record.Provider)
	require.Equal(t, http.StatusOK, record.StatusCode)
}

// buildServerWithGitHubToken wires a Server with the given EdgeCPToken and
// GitHub credential provider so tests can exercise /internal/github-token.
func buildServerWithGitHubToken(t *testing.T, edgeCPToken string, cred credential.Provider) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{EdgeCPToken: edgeCPToken}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil, nil, nil, cred, nil, nil, nil, nil)
}

func TestServer_GitHubTokenEndpoint_DisabledWithoutEdgeCPToken(t *testing.T) {
	s := buildServerWithGitHubToken(t, "", credential.NewPATProvider("ghp_test"))
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	req.Header.Set("X-Service-Token", "anything")
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestServer_GitHubTokenEndpoint_404WithoutProvider(t *testing.T) {
	s := buildServerWithGitHubToken(t, "svc-token", nil)
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	req.Header.Set("X-Service-Token", "svc-token")
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestServer_GitHubTokenEndpoint_UnauthorizedOnMissingHeader(t *testing.T) {
	s := buildServerWithGitHubToken(t, "svc-token", credential.NewPATProvider("ghp_test"))
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_GitHubTokenEndpoint_UnauthorizedOnWrongToken(t *testing.T) {
	s := buildServerWithGitHubToken(t, "svc-token", credential.NewPATProvider("ghp_test"))
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	req.Header.Set("X-Service-Token", "wrong-token")
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestServer_GitHubTokenEndpoint_ReturnsTokenOnValidRequest(t *testing.T) {
	s := buildServerWithGitHubToken(t, "svc-token", credential.NewPATProvider("ghp_test"))
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	req.Header.Set("X-Service-Token", "svc-token")
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), `"token":"ghp_test"`)
	require.Contains(t, string(body), `"expires_at":"0001-01-01T00:00:00Z"`)
}

func TestServer_GitHubTokenEndpoint_ProviderErrorReturns500(t *testing.T) {
	// An empty PAT makes PATProvider.Token fail.
	s := buildServerWithGitHubToken(t, "svc-token", credential.NewPATProvider(""))
	req := httptest.NewRequest(http.MethodGet, "/internal/github-token", nil)
	req.Header.Set("X-Service-Token", "svc-token")
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusInternalServerError, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NotContains(t, string(body), "svc-token")
}

// stubSummarizer satisfies usage.Summarizer for handler tests without a DB.
type stubSummarizer struct {
	jobSummary usage.UsageSummary
	orgSummary usage.UsageSummary
}

func (s *stubSummarizer) SummarizeJob(_ context.Context, jobID string) (usage.UsageSummary, error) {
	s.jobSummary.ScopeID = jobID
	return s.jobSummary, nil
}
func (s *stubSummarizer) SummarizeOrg(_ context.Context, orgID string) (usage.UsageSummary, error) {
	s.orgSummary.ScopeID = orgID
	return s.orgSummary, nil
}

func buildServerWithSummarizer(t *testing.T, sum usage.Summarizer) *server.Server {
	t.Helper()
	logger := zerolog.New(io.Discard)
	cfg := &config.Config{}
	v := auth.NewHMACValidator([]byte(serverTestSecret))
	return server.New(cfg, logger, v, telemetry.NewInMemoryRecorder(), nil, nil, nil, nil, nil, nil, nil, sum)
}

func signedTokenForJob(t *testing.T, jobID, orgID string) string {
	t.Helper()
	claims := &auth.ExecutionClaims{
		JobID: jobID,
		OrgID: orgID,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "jti-usage-" + jobID,
			Audience:  jwt.ClaimStrings{auth.EdgeAudience},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(serverTestSecret))
	require.NoError(t, err)
	return tok
}

func TestServer_JobUsage_ReturnsAggregatedSummary(t *testing.T) {
	stub := &stubSummarizer{
		jobSummary: usage.UsageSummary{
			Totals: usage.ModelUsage{RequestCount: 3, CostUSD: 0.0012},
			Models: []usage.ModelUsage{
				{Provider: "anthropic", Model: "claude-haiku-5-5", RequestCount: 3, CostUSD: 0.0012},
			},
		},
	}
	s := buildServerWithSummarizer(t, stub)
	tok := signedTokenForJob(t, "job-42", "org-1")
	req := httptest.NewRequest(http.MethodGet, "/v1/usage/jobs/job-42", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Equal(t, "job-42", body["scope_id"])
	totals := body["totals"].(map[string]interface{})
	require.Equal(t, float64(3), totals["request_count"])
}

func TestServer_JobUsage_ForbiddenForWrongJob(t *testing.T) {
	s := buildServerWithSummarizer(t, &stubSummarizer{})
	tok := signedTokenForJob(t, "job-99", "org-1")
	req := httptest.NewRequest(http.MethodGet, "/v1/usage/jobs/job-other", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestServer_OrgUsage_ReturnsAggregatedSummary(t *testing.T) {
	stub := &stubSummarizer{
		orgSummary: usage.UsageSummary{
			Totals: usage.ModelUsage{RequestCount: 10, CostUSD: 0.05},
		},
	}
	s := buildServerWithSummarizer(t, stub)
	tok := signedTokenForJob(t, "job-1", "org-acme")
	req := httptest.NewRequest(http.MethodGet, "/v1/usage/orgs/org-acme", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body map[string]interface{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Equal(t, "org-acme", body["scope_id"])
}

func TestServer_OrgUsage_ForbiddenForWrongOrg(t *testing.T) {
	s := buildServerWithSummarizer(t, &stubSummarizer{})
	tok := signedTokenForJob(t, "job-1", "org-acme")
	req := httptest.NewRequest(http.MethodGet, "/v1/usage/orgs/org-other", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestServer_UsageEndpoints_404WithoutSummarizer(t *testing.T) {
	s := buildServerWithSummarizer(t, nil)
	tok := signedTokenForJob(t, "job-1", "org-1")
	for _, path := range []string{"/v1/usage/jobs/job-1", "/v1/usage/orgs/org-1"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := s.Test(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusNotFound, resp.StatusCode, path)
	}
}
