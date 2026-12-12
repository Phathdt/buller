package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/phathdt/buller/internal/llm/router"
	mcpproviders "github.com/phathdt/buller/internal/mcp/providers"
	"github.com/phathdt/buller/internal/mcp/registry"
	"github.com/rs/zerolog"
)

// DefaultSyncInterval is the fallback pull period when
// EDGE_CONFIG_SYNC_INTERVAL is unset or unparsable.
const DefaultSyncInterval = 30 * time.Second

// Config carries everything the ConfigSyncer needs to pull configuration from
// the Control Plane and apply it locally.
type Config struct {
	// SyncURL is the full URL of the edge config endpoint, e.g.
	// http://control-plane:8080/api/edge/config. Empty disables sync.
	SyncURL string
	// ServiceToken is sent as the X-Service-Token header. Never logged.
	ServiceToken string
	// Interval is the pull period; values below 1s are clamped to DefaultSyncInterval.
	Interval time.Duration
	// Cache receives each successful snapshot via atomic swap.
	Cache *ProviderCache
	// ModelRouter receives route updates after a successful pull. May be nil.
	ModelRouter *router.ModelRouter
	// ToolRegistry receives per-provider tool list refreshes after a successful
	// pull. May be nil.
	ToolRegistry *registry.ToolRegistry
	// MCPProviders maps provider alias → adapter for providers the Edge Gateway
	// knows how to talk to. Adapters present here but absent from the sync
	// payload keep their existing tools; adapters absent here are skipped.
	MCPProviders map[string]mcpproviders.MCPProvider
	// HTTPClient overrides the default client in tests. May be nil.
	HTTPClient *http.Client
}

// ConfigSyncer periodically pulls provider configuration from the Control
// Plane and applies it to the Edge Gateway's in-memory state. A failed pull
// logs a warning and keeps the last-good cache; sync never panics and never
// restarts the process.
type ConfigSyncer struct {
	cfg      Config
	client   *http.Client
	cache    *ProviderCache
	logger   zerolog.Logger
	syncing  chan struct{}
	registry *registry.ToolRegistry
}

// NewConfigSyncer builds a ConfigSyncer. When cfg.SyncURL is empty the syncer
// is disabled: Start returns immediately and sync is a no-op.
func NewConfigSyncer(cfg Config, logger zerolog.Logger) *ConfigSyncer {
	interval := cfg.Interval
	if interval < time.Second {
		interval = DefaultSyncInterval
	}
	cfg.Interval = interval

	cache := cfg.Cache
	if cache == nil {
		cache = NewProviderCache()
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	return &ConfigSyncer{
		cfg:      cfg,
		client:   client,
		cache:    cache,
		logger:   logger.With().Str("component", "config-syncer").Logger(),
		syncing:  make(chan struct{}, 1),
		registry: cfg.ToolRegistry,
	}
}

// Enabled reports whether sync is active (SyncURL configured).
func (s *ConfigSyncer) Enabled() bool {
	return s.cfg.SyncURL != ""
}

// Cache exposes the underlying ProviderCache for callers that want to read
// the last-good snapshot directly.
func (s *ConfigSyncer) Cache() *ProviderCache {
	return s.cache
}

// Start runs the sync loop until ctx is cancelled. It performs an immediate
// first sync so the gateway does not wait a full interval at boot, then ticks
// at the configured interval. Each failed cycle logs a warning and keeps the
// previous state; it never returns an error or stops the loop.
func (s *ConfigSyncer) Start(ctx context.Context) {
	if !s.Enabled() {
		s.logger.Info().Msg("config sync disabled (no CONTROL_PLANE_URL)")
		return
	}

	interval := s.cfg.Interval
	if interval < time.Second {
		interval = DefaultSyncInterval
	}

	s.logger.Info().
		Str("url", s.cfg.SyncURL).
		Dur("interval", interval).
		Msg("config syncer started")

	// Immediate first sync so the cache reflects CP state at boot.
	if err := s.SyncOnce(ctx); err != nil {
		s.logger.Warn().Err(err).Msg("initial config sync failed; continuing with static configuration")
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			s.logger.Info().Msg("config syncer stopped")
			return
		case <-ticker.C:
			if err := s.SyncOnce(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("config sync failed; keeping last-good cache")
			}
		}
	}
}

// SyncOnce performs a single pull-apply cycle. On any error it returns without
// touching local state, so the previous cache stays authoritative.
func (s *ConfigSyncer) SyncOnce(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}

	cfg, err := s.fetch(ctx)
	if err != nil {
		return err
	}

	// Publish to the cache first so readers observe the new snapshot even if a
	// later apply step fails (each apply step is independently best-effort).
	s.cache.Store(cfg)
	s.applyModelRoutes(cfg)
	s.applyToolRegistry(ctx, cfg)

	s.logger.Info().
		Int("llm_providers", len(cfg.LLMProviders)).
		Int("mcp_providers", len(cfg.MCPProviders)).
		Int("llm_bindings", len(cfg.ProjectLLMBindings)).
		Int("mcp_bindings", len(cfg.ProjectMCPBindings)).
		Msg("config sync applied")

	return nil
}

// fetch pulls and decodes the EdgeConfig payload. It never logs the service
// token or any provider credential material.
func (s *ConfigSyncer) fetch(ctx context.Context) (*EdgeConfig, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.SyncURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if s.cfg.ServiceToken != "" {
		req.Header.Set("X-Service-Token", s.cfg.ServiceToken)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("control plane returned HTTP %d for config sync", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	var cfg EdgeConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}
	return &cfg, nil
}

// applyModelRoutes updates the ModelRouter with routes derived from the synced
// LLM provider list. Providers marked disabled have their default routes
// removed so requests routed through them are rejected until re-enabled.
// Model aliases not covered by a provider keep their built-in defaults.
func (s *ConfigSyncer) applyModelRoutes(cfg *EdgeConfig) {
	if s.cfg.ModelRouter == nil {
		return
	}

	disabled := make(map[string]bool)
	for _, p := range cfg.LLMProviders {
		if !p.Enabled {
			disabled[p.Alias] = true
		}
	}
	if len(disabled) == 0 && len(cfg.LLMProviders) == 0 {
		// No provider data at all (e.g. empty CP tables): keep defaults.
		return
	}

	snap := s.cfg.ModelRouter.Snapshot()
	next := make(map[string]router.Route, len(snap))
	for alias, route := range snap {
		provider := route.Provider
		// Drop routes whose provider is explicitly disabled in CP.
		if disabled[provider] {
			continue
		}
		// Drop routes for providers absent from the CP list entirely, but only
		// when the CP actually manages at least one provider row; an empty
		// table means "unmanaged", not "deny everything".
		if len(cfg.LLMProviders) > 0 && !s.providerListed(cfg.LLMProviders, provider) {
			continue
		}
		next[alias] = route
	}
	s.cfg.ModelRouter.SetRoutes(next)
}

func (s *ConfigSyncer) providerListed(providers []LLMProviderEntry, alias string) bool {
	for _, p := range providers {
		if strings.EqualFold(p.Alias, alias) {
			return true
		}
	}
	return false
}

// applyToolRegistry refreshes the ToolRegistry from adapters the gateway
// already knows about. Only providers present in both the sync payload and
// the local adapter map are refreshed; absent providers keep their existing
// entries, and adapters without upstream connectivity simply return their
// current list or an error, which is logged and skipped.
func (s *ConfigSyncer) applyToolRegistry(ctx context.Context, cfg *EdgeConfig) {
	if s.cfg.ToolRegistry == nil || len(s.cfg.MCPProviders) == 0 {
		return
	}

	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	for alias, adapter := range s.cfg.MCPProviders {
		if !s.mcpProviderEnabled(cfg, alias) {
			continue
		}
		tools, err := adapter.ListTools(listCtx)
		if err != nil {
			s.logger.Warn().Err(err).Str("provider", alias).Msg("tool list refresh failed; keeping previous entries")
			continue
		}
		s.cfg.ToolRegistry.ReplaceProvider(alias, tools)
	}
}

func (s *ConfigSyncer) mcpProviderEnabled(cfg *EdgeConfig, alias string) bool {
	// Adapters not tracked by the Control Plane keep their current tools.
	found := false
	enabled := true
	for _, p := range cfg.MCPProviders {
		if strings.EqualFold(p.Alias, alias) {
			found = true
			enabled = p.Enabled
			break
		}
	}
	return !found || enabled
}
