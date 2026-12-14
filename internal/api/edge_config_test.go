package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/scheduler"
	edgesync "github.com/phathdt/buller/internal/sync"
	"github.com/stretchr/testify/require"
)

func TestResolveAllowedProviders_NoBindings_AllEnabledAllowed(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
		{ID: "id-b", Alias: "openai", Enabled: true},
	}

	allowed, perms := resolveAllowedProviders(providers, nil)

	require.ElementsMatch(t, []string{"anthropic", "openai"}, allowed)
	require.Equal(t, "read", perms["anthropic"])
	require.Equal(t, "read", perms["openai"])
}

func TestResolveAllowedProviders_DisabledProviderExcluded(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
		{ID: "id-b", Alias: "openai", Enabled: false},
	}

	allowed, perms := resolveAllowedProviders(providers, nil)

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "openai")
}

func TestResolveAllowedProviders_BindingsRestrictToSubset(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
		{ID: "id-b", Alias: "openai", Enabled: true},
	}
	bindings := []edgesync.ProjectLLMBindingEntry{
		{ID: "b1", ProjectID: "proj-1", ProviderID: "id-a", Permission: "read"},
	}

	allowed, perms := resolveAllowedProviders(providers, bindings)

	require.Equal(t, []string{"anthropic"}, allowed)
	require.Equal(t, "read", perms["anthropic"])
	require.NotContains(t, perms, "openai")
}

func TestResolveAllowedProviders_BindingWritePermission(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
	}
	bindings := []edgesync.ProjectLLMBindingEntry{
		{ID: "b1", ProjectID: "proj-1", ProviderID: "id-a", Permission: "write"},
	}

	_, perms := resolveAllowedProviders(providers, bindings)

	require.Equal(t, "write", perms["anthropic"])
}

func TestResolveAllowedProviders_BindingToDisabledProviderIgnored(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
		{ID: "id-b", Alias: "openai", Enabled: false},
	}
	bindings := []edgesync.ProjectLLMBindingEntry{
		{ID: "b1", ProjectID: "proj-1", ProviderID: "id-b", Permission: "write"},
	}

	// All bindings point to a disabled provider; fall through to permissive
	// default (all enabled).
	allowed, perms := resolveAllowedProviders(providers, bindings)

	require.Equal(t, []string{"anthropic"}, allowed)
	require.Equal(t, "read", perms["anthropic"])
	require.NotContains(t, perms, "openai")
}

func TestResolveAllowedProviders_InvalidPermissionDefaultsToRead(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-a", Alias: "anthropic", Enabled: true},
	}
	bindings := []edgesync.ProjectLLMBindingEntry{
		{ID: "b1", ProjectID: "proj-1", ProviderID: "id-a", Permission: "admin"},
	}

	_, perms := resolveAllowedProviders(providers, bindings)

	require.Equal(t, "read", perms["anthropic"])
}

func TestResolveAllowedProviders_EmptyProviders(t *testing.T) {
	allowed, perms := resolveAllowedProviders(nil, nil)

	require.Empty(t, allowed)
	require.Empty(t, perms)
}

func TestResolveAllowedProviders_SortedOutput(t *testing.T) {
	providers := []edgesync.LLMProviderEntry{
		{ID: "id-z", Alias: "zzz", Enabled: true},
		{ID: "id-a", Alias: "aaa", Enabled: true},
		{ID: "id-m", Alias: "mmm", Enabled: true},
	}

	allowed, _ := resolveAllowedProviders(providers, nil)

	require.Equal(t, []string{"aaa", "mmm", "zzz"}, allowed)
}

func TestResolveJobClaims_NoPushOptIn_NoGithub(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-1", Alias: "github", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "github")
}

func TestResolveJobClaims_PushOptIn_AddsGithubWrite(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-1", Alias: "github", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_PUSH_CHANGES": "true",
	})

	require.Equal(t, []string{"anthropic", "github"}, allowed)
	require.Equal(t, "write", perms["github"])
	require.Equal(t, "read", perms["anthropic"])
}

func TestResolveJobClaims_PushOptIn_WithoutGithubProvider_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-1", Alias: "github", Enabled: false}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_PUSH_CHANGES": "true",
	})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "github")
}

func TestResolveJobClaims_PushOptIn_AliasNotGithub_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-1", Alias: "slack", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_PUSH_CHANGES": "1",
	})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "github")
}

func TestResolveJobClaims_PushOptIn_AlreadyAllowed_StillWrite(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-1", Alias: "github", Enabled: true}}
	mcpBindings := []edgesync.ProjectMCPBindingEntry{
		{ID: "b1", ProjectID: "proj-1", ProviderID: "m-1", Permission: "write"},
	}

	// MCP bindings are not consulted for alias grants; the github alias may
	// already appear via an LLM alias collision. The write grant must hold
	// regardless.
	allowed, perms := resolveJobClaims(llm, nil, mcp, mcpBindings, map[string]string{
		"BULLER_PUSH_CHANGES": "yes",
	})

	require.Equal(t, []string{"anthropic", "github"}, allowed)
	require.Equal(t, "write", perms["github"])
}

func TestResolveJobClaims_NotionOptIn_AddsNotionRead(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-2", Alias: "notion", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_USE_NOTION": "1",
	})

	require.Equal(t, []string{"anthropic", "notion"}, allowed)
	require.Equal(t, "read", perms["notion"])
}

func TestResolveJobClaims_NotionOptIn_WithoutProvider_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-2", Alias: "notion", Enabled: false}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_USE_NOTION": "true",
	})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "notion")
}

func TestResolveJobClaims_NoNotionOptIn_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-2", Alias: "notion", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "notion")
}

func TestResolveJobClaims_JiraOptIn_AddsJiraRead(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-3", Alias: "jira", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_USE_JIRA": "1",
	})

	require.Equal(t, []string{"anthropic", "jira"}, allowed)
	require.Equal(t, "read", perms["jira"])
}

func TestResolveJobClaims_JiraOptIn_WithoutProvider_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-3", Alias: "jira", Enabled: false}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_USE_JIRA": "yes",
	})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "jira")
}

func TestResolveJobClaims_NoJiraOptIn_NoGrant(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{{ID: "m-3", Alias: "jira", Enabled: true}}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{})

	require.Equal(t, []string{"anthropic"}, allowed)
	require.NotContains(t, perms, "jira")
}

func TestResolveJobClaims_AllThreeOptIns_AllGranted(t *testing.T) {
	llm := []edgesync.LLMProviderEntry{{ID: "id-a", Alias: "anthropic", Enabled: true}}
	mcp := []edgesync.MCPProviderEntry{
		{ID: "m-1", Alias: "github", Enabled: true},
		{ID: "m-2", Alias: "notion", Enabled: true},
		{ID: "m-3", Alias: "jira", Enabled: true},
	}

	allowed, perms := resolveJobClaims(llm, nil, mcp, nil, map[string]string{
		"BULLER_PUSH_CHANGES": "true",
		"BULLER_USE_NOTION":   "true",
		"BULLER_USE_JIRA":     "true",
	})

	require.Equal(t, []string{"anthropic", "github", "jira", "notion"}, allowed)
	require.Equal(t, "write", perms["github"])
	require.Equal(t, "read", perms["notion"])
	require.Equal(t, "read", perms["jira"])
}

func TestServiceAuthRejectsWrongToken(t *testing.T) {
	app := fiber.New()
	t.Cleanup(func() { _ = app.Shutdown() })

	s := &Server{cfg: &config.Config{EdgeCPToken: "expected-token"}}

	app.Get("/edge/config", s.serviceAuth(func(c fiber.Ctx) error {
		return c.SendString("ok")
	}))

	req := httptest.NewRequest(http.MethodGet, "/edge/config", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)

	req = httptest.NewRequest(http.MethodGet, "/edge/config", nil)
	req.Header.Set("X-Service-Token", "wrong-token")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusUnauthorized, resp.StatusCode)

	req = httptest.NewRequest(http.MethodGet, "/edge/config", nil)
	req.Header.Set("X-Service-Token", "expected-token")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
}

func TestServiceAuthSkippedWhenTokenUnset(t *testing.T) {
	app := fiber.New()
	t.Cleanup(func() { _ = app.Shutdown() })

	s := &Server{cfg: &config.Config{}}

	app.Get("/edge/config", s.serviceAuth(func(c fiber.Ctx) error {
		return c.SendString("ok")
	}))

	req := httptest.NewRequest(http.MethodGet, "/edge/config", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusOK, resp.StatusCode)
}

func TestIssueTokenHandlerWithoutIssuerReturns500(t *testing.T) {
	app := fiber.New()
	t.Cleanup(func() { _ = app.Shutdown() })

	s := &Server{cfg: &config.Config{}}
	app.Post("/jobs/:id/token", s.IssueTokenHandler)

	req := httptest.NewRequest(http.MethodPost, "/jobs/1/token", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusInternalServerError, resp.StatusCode)
}

func TestIssueTokenHandlerRejectsInvalidJobID(t *testing.T) {
	app := fiber.New()
	t.Cleanup(func() { _ = app.Shutdown() })

	s := &Server{
		cfg:         &config.Config{},
		tokenIssuer: scheduler.NewTokenIssuer([]byte("test-secret"), time.Minute),
	}
	app.Post("/jobs/:id/token", s.IssueTokenHandler)

	req := httptest.NewRequest(http.MethodPost, "/jobs/not-a-number/token", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusBadRequest, resp.StatusCode)
}
