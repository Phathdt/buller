package sync

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProviderCache_LoadBeforeStore(t *testing.T) {
	c := NewProviderCache()
	require.Nil(t, c.Load(), "cache should be nil before first Store")
}

func TestProviderCache_StoreAndLoad(t *testing.T) {
	c := NewProviderCache()
	cfg := &EdgeConfig{
		LLMProviders: []LLMProviderEntry{
			{ID: "p1", Alias: "anthropic", Enabled: true},
		},
	}
	c.Store(cfg)
	got := c.Load()
	require.NotNil(t, got)
	require.Equal(t, 1, len(got.LLMProviders))
}

func TestProviderCache_AtomicSwap(t *testing.T) {
	c := NewProviderCache()
	cfg1 := &EdgeConfig{LLMProviders: []LLMProviderEntry{{ID: "a", Alias: "anthropic", Enabled: true}}}
	cfg2 := &EdgeConfig{LLMProviders: []LLMProviderEntry{{ID: "b", Alias: "openai", Enabled: true}}}

	c.Store(cfg1)
	require.Equal(t, "anthropic", c.Load().LLMProviders[0].Alias)

	c.Store(cfg2)
	require.Equal(t, "openai", c.Load().LLMProviders[0].Alias)
}

func TestProviderCache_AllowedLLMAliases_HappyPath(t *testing.T) {
	c := NewProviderCache()
	c.Store(&EdgeConfig{
		LLMProviders: []LLMProviderEntry{
			{ID: "pid1", Alias: "anthropic", Enabled: true},
			{ID: "pid2", Alias: "openai", Enabled: true},
		},
		ProjectLLMBindings: []ProjectLLMBindingEntry{
			{ID: "b1", ProjectID: "proj-a", ProviderID: "pid1", Permission: "read"},
		},
	})

	aliases := c.AllowedLLMAliases("proj-a")
	require.Equal(t, []string{"anthropic"}, aliases)

	require.Nil(t, c.AllowedLLMAliases("proj-unknown"))
}

func TestProviderCache_AllowedLLMAliases_DisabledProvider(t *testing.T) {
	c := NewProviderCache()
	c.Store(&EdgeConfig{
		LLMProviders: []LLMProviderEntry{
			{ID: "pid1", Alias: "anthropic", Enabled: false}, // disabled
		},
		ProjectLLMBindings: []ProjectLLMBindingEntry{
			{ID: "b1", ProjectID: "proj-a", ProviderID: "pid1", Permission: "read"},
		},
	})

	// Disabled provider must not appear in allowed list.
	require.Nil(t, c.AllowedLLMAliases("proj-a"))
}

func TestProviderCache_AllowedMCPAliases(t *testing.T) {
	c := NewProviderCache()
	c.Store(&EdgeConfig{
		MCPProviders: []MCPProviderEntry{
			{ID: "m1", Alias: "github", Enabled: true},
			{ID: "m2", Alias: "jira", Enabled: false},
		},
		ProjectMCPBindings: []ProjectMCPBindingEntry{
			{ID: "b1", ProjectID: "proj-a", ProviderID: "m1", Permission: "read"},
			{ID: "b2", ProjectID: "proj-a", ProviderID: "m2", Permission: "read"},
		},
	})

	aliases := c.AllowedMCPAliases("proj-a")
	require.Equal(t, []string{"github"}, aliases)
}

func TestProviderCache_NilBeforeFirstSync(t *testing.T) {
	c := NewProviderCache()
	// AllowedLLMAliases must not panic when cache is nil.
	require.Nil(t, c.AllowedLLMAliases("any"))
	require.Nil(t, c.AllowedMCPAliases("any"))
}
