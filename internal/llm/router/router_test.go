package router_test

import (
	"testing"

	"github.com/phathdt/buller/internal/llm/router"
	"github.com/stretchr/testify/require"
)

func TestRouter_DefaultRoutes(t *testing.T) {
	r := router.New()

	for _, alias := range []string{
		"claude-sonnet-5-5",
		"claude-opus-5-5",
		"claude-haiku-5-5",
		"claude-fable-5-2",
	} {
		route, err := r.Resolve(alias)
		require.NoError(t, err, alias)
		require.Equal(t, "anthropic", route.Provider, alias)
		require.Equal(t, alias, route.Model, alias)
	}
}

func TestRouter_UnknownAlias(t *testing.T) {
	r := router.New()
	_, err := r.Resolve("gpt-4")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown model alias")
}

func TestRouter_ExtraRoutes(t *testing.T) {
	r := router.NewWithRoutes(map[string]router.Route{
		"gpt-4": {Provider: "openai", Model: "gpt-4o"},
		// override a default alias
		"claude-sonnet-5-5": {Provider: "anthropic", Model: "claude-sonnet-5-20250929"},
	})

	route, err := r.Resolve("gpt-4")
	require.NoError(t, err)
	require.Equal(t, router.Route{Provider: "openai", Model: "gpt-4o"}, route)

	route, err = r.Resolve("claude-sonnet-5-5")
	require.NoError(t, err)
	require.Equal(t, "claude-sonnet-5-20250929", route.Model)
}

func TestParseModelRoutes_Empty(t *testing.T) {
	routes, err := router.ParseModelRoutes("")
	require.NoError(t, err)
	require.NotNil(t, routes)
	require.Empty(t, routes)
}

func TestParseModelRoutes_Valid(t *testing.T) {
	raw := `{"claude-sonnet-5-5":{"provider":"anthropic","model":"my-sonnet"}}`
	routes, err := router.ParseModelRoutes(raw)
	require.NoError(t, err)
	require.Equal(t, router.Route{Provider: "anthropic", Model: "my-sonnet"}, routes["claude-sonnet-5-5"])
}

func TestParseModelRoutes_MissingField(t *testing.T) {
	_, err := router.ParseModelRoutes(`{"claude-sonnet-5-5":{"provider":"anthropic"}}`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "provider and model")
}

func TestParseModelRoutes_BadJSON(t *testing.T) {
	_, err := router.ParseModelRoutes(`not-json`)
	require.Error(t, err)
}

func TestParseModelRoutes_AppliedToRouter(t *testing.T) {
	raw := `{"claude-sonnet-5-5":{"provider":"anthropic","model":"my-sonnet"}}`
	routes, err := router.ParseModelRoutes(raw)
	require.NoError(t, err)

	r := router.New()
	r.SetRoutes(routes)

	// alias "claude-sonnet-5-5" now maps to upstream "my-sonnet"
	route, err := r.Resolve("claude-sonnet-5-5")
	require.NoError(t, err)
	require.Equal(t, "my-sonnet", route.Model)
	require.Equal(t, "anthropic", route.Provider)

	// other defaults still resolve
	_, err = r.Resolve("claude-opus-5-5")
	require.NoError(t, err)
}
