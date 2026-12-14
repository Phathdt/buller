package edge

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/phathdt/buller/cmd/edge/server"
	"github.com/phathdt/buller/cmd/edge/telemetry"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/github/credential"
	"github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/keys"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/providers/anthropic"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
	mcpgateway "github.com/phathdt/buller/internal/mcp/gateway"
	mcpproviders "github.com/phathdt/buller/internal/mcp/providers"
	githubmcp "github.com/phathdt/buller/internal/mcp/providers/github"
	jiramcp "github.com/phathdt/buller/internal/mcp/providers/jira"
	notionmcp "github.com/phathdt/buller/internal/mcp/providers/notion"
	"github.com/phathdt/buller/internal/mcp/registry"
	gitproxy "github.com/phathdt/buller/internal/proxy/gitproxy"
	goproxy "github.com/phathdt/buller/internal/proxy/goproxy"
	npmproxy "github.com/phathdt/buller/internal/proxy/npm"
	"github.com/phathdt/buller/internal/security"
	edgesync "github.com/phathdt/buller/internal/sync"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
)

// Run loads configuration, wires up the edge gateway server, and blocks until
// the server stops or ctx is cancelled.
func Run(ctx context.Context) error {
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()

	cfg := config.Load()
	if cfg.EdgeJWTSecret == "" {
		return fmt.Errorf("EDGE_JWT_SECRET is required")
	}

	logger.Info().Str("port", cfg.EdgePort).Msg("Starting Buller Edge Gateway")

	validator := auth.NewHMACValidator([]byte(cfg.EdgeJWTSecret))

	// Prometheus metrics: a dedicated registry keeps edge metrics independent
	// of the process-global default registry. The recorder doubles as the
	// /metrics endpoint handler.
	metricsRegistry := prometheus.NewRegistry()
	recorder := telemetry.NewPrometheusRecorder(metricsRegistry, metricsRegistry)

	// LLM Gateway wiring: router resolves model aliases, the key store resolves
	// provider API keys from the Edge Gateway's own environment, and the
	// Anthropic adapter translates OpenAI-compatible requests for /v1/messages.
	// cfg.AnthropicAPIKey is deliberately NOT forwarded into job containers.
	modelRouter := router.New()
	if cfg.EdgeModelRoutes != "" {
		staticRoutes, err := router.ParseModelRoutes(cfg.EdgeModelRoutes)
		if err != nil {
			return fmt.Errorf("EDGE_MODEL_ROUTES: %w", err)
		}
		modelRouter.SetRoutes(staticRoutes)
	}
	keyStore := keys.NewEnvKeyStore()
	anthropicAdapter := anthropic.New()
	if cfg.AnthropicBaseURL != "" {
		anthropicAdapter = anthropic.NewWithBaseURL(cfg.AnthropicBaseURL)
	}
	providerSet := map[string]providers.Provider{
		anthropicAdapter.Name(): anthropicAdapter,
	}
	// Connect to Postgres for usage metering. A missing or unreachable database
	// is non-fatal: the edge falls back to in-memory accumulation and logs a
	// warning so operators notice the degraded state.
	var usageRecorder usage.Recorder
	var usageSummarizer usage.Summarizer
	db, dbErr := database.Connect(ctx, cfg.DatabaseURL)
	if dbErr != nil {
		logger.Warn().Err(dbErr).Msg("edge database unavailable; usage records will be accumulated in memory only")
		inMem := usage.NewInMemoryRecorder()
		usageRecorder = inMem
		usageSummarizer = usage.NewMemorySummarizer(inMem)
	} else {
		defer db.Close()
		usageRecorder = usage.NewDBRecorder(db, logger)
		usageSummarizer = usage.NewDBSummarizer(db)
	}
	// Security stack: SSRF guard, audit logger, and per-jti rate limiter.
	ssrfGuard := &security.SSRFGuard{AllowLocalhost: cfg.EdgeAllowLocalhost}
	auditor := security.NewZerologAuditLogger(logger)
	rateLimiter := security.NewTokenBucketLimiter(cfg.EdgeRateLimit, int(cfg.EdgeRateBurst))
	// Periodically evict buckets whose execution token has expired so the map
	// does not grow without bound over the gateway's lifetime.
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rateLimiter.Cleanup()
			}
		}
	}()
	llmGateway := gateway.New(modelRouter, keyStore, providerSet, usageRecorder, ssrfGuard, auditor, logger)

	// MCP Gateway stack.
	// githubAdapter runs in stub mode when GITHUB_MCP_URL is empty.
	githubAdapter := githubmcp.NewAdapter(cfg.GitHubMCPURL, cfg.GitHubToken, logger)
	// notionAdapter and jiraAdapter run in stub mode when their MCP URL is empty.
	notionAdapter := notionmcp.NewAdapter(cfg.NotionMCPURL, logger)
	jiraAdapter := jiramcp.NewAdapter(cfg.JiraMCPURL, logger)
	mcpRegistry := registry.New()
	// Populate registry from each provider at startup. A failure to list tools
	// is non-fatal: the gateway starts with an empty list for that provider and
	// logs a warning. This avoids blocking the entire gateway when one upstream
	// is temporarily unreachable.
	startupCtx, cancelStartup := context.WithTimeout(ctx, 10*time.Second)
	defer cancelStartup()
	githubTools, err := githubAdapter.ListTools(startupCtx)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to populate GitHub MCP tools at startup; tool list will be empty until restart")
	} else {
		mcpRegistry.Register("github", githubTools)
	}
	notionTools, err := notionAdapter.ListTools(startupCtx)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to populate Notion MCP tools at startup; tool list will be empty until restart")
	} else {
		mcpRegistry.Register("notion", notionTools)
	}
	jiraTools, err := jiraAdapter.ListTools(startupCtx)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to populate Jira MCP tools at startup; tool list will be empty until restart")
	} else {
		mcpRegistry.Register("jira", jiraTools)
	}
	mcpProviderMap := map[string]mcpproviders.MCPProvider{
		"github": githubAdapter,
		"notion": notionAdapter,
		"jira":   jiraAdapter,
	}
	mcpGW := mcpgateway.New(mcpRegistry, mcpProviderMap, security.NewArgValidator(), auditor, logger)

	// githubCred is the single credential provider used both by the GitHub token
	// endpoint and by the Go module proxy handler for private module fetches.
	// When GITHUB_APP_ID is set, installation tokens are minted via the GitHub
	// App; otherwise a static PAT is used as fallback.
	var githubCred credential.Provider
	if cfg.GitHubAppID != "" {
		var appErr error
		githubCred, appErr = credential.NewGitHubAppProvider(cfg.GitHubAppID, cfg.GitHubAppInstallationID, cfg.GitHubAppPrivateKey)
		if appErr != nil {
			return fmt.Errorf("github app credential: %w", appErr)
		}
	} else {
		githubCred = credential.NewPATProvider(cfg.GitHubToken)
	}

	// Config syncer: pulls LLM/MCP provider config from the Control Plane and
	// updates the router and registry atomically. Disabled when CONTROL_PLANE_URL
	// is empty; existing static config remains authoritative in that mode.
	providerCache := edgesync.NewProviderCache()
	syncURL := ""
	if cfg.ControlPlaneURL != "" {
		syncURL = cfg.ControlPlaneURL + "/api/edge/config"
	}
	syncer := edgesync.NewConfigSyncer(edgesync.Config{
		SyncURL:      syncURL,
		ServiceToken: cfg.EdgeCPToken,
		Interval:     cfg.EdgeConfigSyncInterval,
		Cache:        providerCache,
		ModelRouter:  modelRouter,
		ToolRegistry: mcpRegistry,
		MCPProviders: mcpProviderMap,
	}, logger)
	go syncer.Start(ctx)

	// npm registry proxy handler: injects NPM_TOKEN upstream for private
	// scopes; containers only ever see the /npm/ prefix URL.
	npmHandler := npmproxy.NewHandler(npmproxy.Config{
		UpstreamRegistry: cfg.NPMUpstreamRegistry,
		Token:            cfg.NPMToken,
		PrivateScopes:    splitCSV(cfg.NPMPrivateScopes),
	})

	// Go module proxy handler: forwards public module requests to the upstream
	// proxy and fetches private-prefix modules from GitHub with credential
	// injection. Shares the GitHub credential provider with the token endpoint.
	goHandler := goproxy.NewHandler(goproxy.Config{
		UpstreamProxy:   cfg.GOUpstreamProxy,
		PrivatePrefixes: splitCSV(cfg.GOPrivateModules),
		GitHubCred:      githubCred,
		Logger:          logger,
	})

	// Git Smart HTTP proxy handler: forwards clone/fetch requests to upstream
	// git hosts with credential injection. Shares the GitHub credential provider.
	// Push (git-receive-pack) is always rejected by the handler.
	gitHandler := gitproxy.NewHandler(gitproxy.Config{
		GitHubCred:   githubCred,
		AllowedHosts: splitCSV(cfg.GitAllowedHosts),
		Logger:       logger,
	})

	srv := server.New(cfg, logger, validator, recorder, llmGateway, mcpGW, rateLimiter, githubCred, npmHandler, goHandler, gitHandler, usageSummarizer)

	// Mount /metrics before starting. The auth middleware skips this path so
	// the Prometheus scraper can reach it without a bearer token.
	if cfg.MetricsEnabled {
		srv.RegisterMetrics(cfg.MetricsPath, recorder.Handler())
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			logger.Error().Err(err).Msg("shutdown failed")
		}
	}()

	return srv.Start(cfg.EdgePort)
}

// splitCSV splits a comma-separated string into a slice of trimmed, non-empty
// tokens.  It is used to parse NPM_PRIVATE_SCOPES and GO_PRIVATE_MODULES.
func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
