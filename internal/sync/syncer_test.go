package sync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/mcp/protocol"
	mcpproviders "github.com/phathdt/buller/internal/mcp/providers"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// stubMCPProvider satisfies mcpproviders.MCPProvider for syncer tests.
type stubMCPProvider struct {
	name  string
	tools []protocol.Tool
}

func (p *stubMCPProvider) Name() string { return p.name }
func (p *stubMCPProvider) ListTools(_ context.Context) ([]protocol.Tool, error) {
	return p.tools, nil
}
func (p *stubMCPProvider) CallTool(_ context.Context, _ string, _ map[string]any) (any, error) {
	return nil, nil
}

// newTestSyncer wires a ConfigSyncer pointing at the provided httptest.Server.
func newTestSyncer(
	t *testing.T,
	srv *httptest.Server,
	modelRouter *router.ModelRouter,
	reg *registry.ToolRegistry,
	mcpAdapters map[string]mcpproviders.MCPProvider,
) *ConfigSyncer {
	t.Helper()
	logger := zerolog.Nop()
	return NewConfigSyncer(Config{
		SyncURL:      srv.URL + "/api/edge/config",
		ServiceToken: "test-token",
		Interval:     time.Minute,
		Cache:        NewProviderCache(),
		ModelRouter:  modelRouter,
		ToolRegistry: reg,
		MCPProviders: mcpAdapters,
		HTTPClient:   srv.Client(),
	}, logger)
}

func serveEdgeConfig(payload EdgeConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/edge/config" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})
}

// TestSyncer_AppliesConfig verifies that a successful pull updates the cache,
// model router, and tool registry.
func TestSyncer_AppliesConfig(t *testing.T) {
	payload := EdgeConfig{
		LLMProviders: []LLMProviderEntry{
			{ID: "l1", Alias: "anthropic", Enabled: true},
		},
		MCPProviders: []MCPProviderEntry{
			{ID: "m1", Alias: "github", MCPURL: "http://github-mcp", Enabled: true},
		},
		ProjectLLMBindings: []ProjectLLMBindingEntry{
			{ID: "b1", ProjectID: "proj1", ProviderID: "l1", Permission: "read"},
		},
	}

	srv := httptest.NewServer(serveEdgeConfig(payload))
	t.Cleanup(srv.Close)

	modelRouter := router.New()
	reg := registry.New()
	stubTools := []protocol.Tool{{Name: "get_file_contents", Description: "read a file", InputSchema: json.RawMessage(`{}`)}}
	mcpAdapters := map[string]mcpproviders.MCPProvider{
		"github": &stubMCPProvider{name: "github", tools: stubTools},
	}

	s := newTestSyncer(t, srv, modelRouter, reg, mcpAdapters)
	require.True(t, s.Enabled())

	err := s.SyncOnce(context.Background())
	require.NoError(t, err)

	// Cache must hold the payload.
	got := s.Cache().Load()
	require.NotNil(t, got)
	require.Equal(t, 1, len(got.LLMProviders))
	require.Equal(t, "anthropic", got.LLMProviders[0].Alias)

	// Tool registry must reflect tools from the stub adapter.
	tools := reg.ListForProviders([]string{"github"})
	require.Len(t, tools, 1, "registry should contain one github tool after sync")
	require.Equal(t, "github__get_file_contents", tools[0].Name)

	// Model router still resolves anthropic aliases (kept by apply).
	route, err := modelRouter.Resolve("claude-sonnet-5-5")
	require.NoError(t, err)
	require.Equal(t, "anthropic", route.Provider)
}

// TestSyncer_ErrorKeepsState verifies that a failed pull leaves the existing
// cache and router state untouched.
func TestSyncer_ErrorKeepsState(t *testing.T) {
	errorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errorSrv.Close)

	modelRouter := router.New()
	cache := NewProviderCache()
	// Pre-populate cache with known-good state.
	initial := &EdgeConfig{LLMProviders: []LLMProviderEntry{{ID: "l1", Alias: "anthropic", Enabled: true}}}
	cache.Store(initial)

	logger := zerolog.Nop()
	s := NewConfigSyncer(Config{
		SyncURL:     errorSrv.URL + "/api/edge/config",
		Interval:    time.Minute,
		Cache:       cache,
		ModelRouter: modelRouter,
		HTTPClient:  errorSrv.Client(),
	}, logger)

	err := s.SyncOnce(context.Background())
	require.Error(t, err, "sync should return error on HTTP 500")

	// Cache must still hold the last-good state.
	require.Equal(t, initial, s.Cache().Load(), "cache should be unchanged after a failed sync")

	// Router defaults must still resolve.
	_, err = modelRouter.Resolve("claude-sonnet-5-5")
	require.NoError(t, err)
}

// TestSyncer_DisabledWhenNoURL verifies that Start/SyncOnce are no-ops when
// no SyncURL is provided.
func TestSyncer_DisabledWhenNoURL(t *testing.T) {
	// Confirm no HTTP call is made.
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	logger := zerolog.Nop()
	s := NewConfigSyncer(Config{
		Interval:   time.Minute,
		Cache:      NewProviderCache(),
		HTTPClient: srv.Client(),
		// SyncURL intentionally empty
	}, logger)

	require.False(t, s.Enabled())
	require.NoError(t, s.SyncOnce(context.Background()))
	require.False(t, called, "disabled syncer must not make HTTP calls")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s.Start(ctx) // should return immediately
	require.False(t, called)
}

// TestSyncer_ServiceTokenHeader verifies that the X-Service-Token header is
// set on outbound requests.
func TestSyncer_ServiceTokenHeader(t *testing.T) {
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Service-Token")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(EdgeConfig{})
	}))
	t.Cleanup(srv.Close)

	logger := zerolog.Nop()
	s := NewConfigSyncer(Config{
		SyncURL:      srv.URL + "/api/edge/config",
		ServiceToken: "super-secret",
		Cache:        NewProviderCache(),
		HTTPClient:   srv.Client(),
	}, logger)

	require.NoError(t, s.SyncOnce(context.Background()))
	require.Equal(t, "super-secret", gotToken)
}
