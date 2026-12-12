package sync

import (
	"sync/atomic"
)

// ProviderCache holds the most recent EdgeConfig snapshot received from the
// Control Plane. Reads and writes are lock-free: Store performs an atomic
// pointer swap and Load reads the current pointer. Load may return nil before
// the first successful sync cycle.
type ProviderCache struct {
	state atomic.Pointer[EdgeConfig]
}

// NewProviderCache returns an empty ProviderCache. Load will return nil until
// the first Store call.
func NewProviderCache() *ProviderCache {
	return &ProviderCache{}
}

// Store atomically replaces the cached config. cfg must not be nil.
func (c *ProviderCache) Store(cfg *EdgeConfig) {
	c.state.Store(cfg)
}

// Load returns the current snapshot, or nil when no sync has completed yet.
func (c *ProviderCache) Load() *EdgeConfig {
	return c.state.Load()
}

// AllowedLLMAliases returns the LLM provider aliases that the given projectID
// is bound to. When the cache is empty or the project has no bindings, it
// returns nil (no access). It cross-references project_llm_bindings with the
// llm_providers list to return only enabled providers.
func (c *ProviderCache) AllowedLLMAliases(projectID string) []string {
	cfg := c.state.Load()
	if cfg == nil {
		return nil
	}

	// Build enabled provider id → alias map.
	idToAlias := make(map[string]string, len(cfg.LLMProviders))
	for _, p := range cfg.LLMProviders {
		if p.Enabled {
			idToAlias[p.ID] = p.Alias
		}
	}

	var out []string
	for _, b := range cfg.ProjectLLMBindings {
		if b.ProjectID != projectID {
			continue
		}
		if alias, ok := idToAlias[b.ProviderID]; ok {
			out = append(out, alias)
		}
	}
	return out
}

// AllowedMCPAliases returns the MCP provider aliases that the given projectID
// is bound to. Only enabled providers are included.
func (c *ProviderCache) AllowedMCPAliases(projectID string) []string {
	cfg := c.state.Load()
	if cfg == nil {
		return nil
	}

	idToAlias := make(map[string]string, len(cfg.MCPProviders))
	for _, p := range cfg.MCPProviders {
		if p.Enabled {
			idToAlias[p.ID] = p.Alias
		}
	}

	var out []string
	for _, b := range cfg.ProjectMCPBindings {
		if b.ProjectID != projectID {
			continue
		}
		if alias, ok := idToAlias[b.ProviderID]; ok {
			out = append(out, alias)
		}
	}
	return out
}
