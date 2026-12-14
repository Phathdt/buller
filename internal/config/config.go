package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds application configuration
type Config struct {
	DatabaseURL string
	Port        string
	RunnerName  string
	Backend     string // "docker" or "kubernetes"

	// Docker-specific configuration
	DockerImage       string  // Default: "ubuntu:22.04"
	DockerCPUs        float64 // Default: 2.0
	DockerMemoryGB    int64   // Default: 2
	DockerPidsLimit   int64   // Default: 1024
	DockerNetworkMode string  // Default: "bridge", can be "none"

	// Action resolver configuration
	ActionCacheDir      string // Default: ~/.cache/buller/actions
	ActionRegistryURL   string // Default: https://github.com
	ActionRegistryToken string // Optional: bearer token for private registries

	// Built-in extensions directory (ext/). Symlinked into each job's workspace
	// so that local action refs like `uses: ./ext/checkout` resolve correctly.
	// Default: ./ext relative to working directory; override with BULLER_EXT_DIR.
	ExtDir string

	// S3-compatible artifact storage
	ArtifactBucket              string // default: buller-artifacts
	ArtifactS3Endpoint          string // default: empty (AWS S3), set http://localhost:4566 for Floci
	ArtifactS3Region            string // default: us-east-1
	ArtifactAccessKeyID         string // AWS_ACCESS_KEY_ID or Floci creds
	ArtifactSecretAccessKey     string // AWS_SECRET_ACCESS_KEY
	ArtifactRetentionDays       int    // default: 90

	// Edge Gateway
	EdgePort      string // EDGE_PORT, default "9090"
	EdgeJWTSecret string // EDGE_JWT_SECRET, required (validated in cmd/edge/app.go)

	// Edge Gateway security hardening
	// EdgeAllowLocalhost permits loopback upstream targets (dev/test only).
	EdgeAllowLocalhost bool    // EDGE_ALLOW_LOCALHOST, default false
	EdgeRateLimit       float64 // EDGE_RATE_LIMIT, requests/second per jti, default 10
	EdgeRateBurst       int64   // EDGE_RATE_BURST, burst ceiling per jti, default 20

	// LLM Gateway
	AnthropicAPIKey  string // ANTHROPIC_API_KEY — only present in Edge Gateway env, never injected into job containers
	AnthropicBaseURL string // ANTHROPIC_BASE_URL, optional override for the upstream base URL

	// EdgeModelRoutes is a JSON map of model alias → {provider, model} overrides
	// loaded at startup. Use this to remap a public alias (e.g. "claude-sonnet-5-5")
	// to a different upstream model name (e.g. "my-sonnet") without touching the
	// Control Plane. Merged over built-in defaults; CP sync routes take precedence.
	// Format: {"claude-sonnet-5-5":{"provider":"anthropic","model":"my-sonnet"}}
	EdgeModelRoutes string // EDGE_MODEL_ROUTES (JSON), optional

	// MCP Gateway — GitHub MCP provider
	// GitHubMCPURL is the URL of the upstream GitHub MCP server (e.g. http://github-mcp:8080).
	// When empty the GitHub adapter runs in stub mode.
	// Not injected into job containers.
	GitHubMCPURL string // GITHUB_MCP_URL, optional (empty → stub mode)
	// GitHubToken is the Bearer token used to authenticate with the GitHub MCP server.
	// Not injected into job containers.
	GitHubToken string // GITHUB_TOKEN

	// NotionMCPURL is the URL of the upstream Notion MCP server (e.g. http://notion-mcp:3000).
	// When empty the adapter runs in stub mode.
	// Not injected into job containers.
	NotionMCPURL string // NOTION_MCP_URL, optional

	// JiraMCPURL is the URL of the upstream Jira MCP server (e.g. http://jira-mcp:3001).
	// When empty the adapter runs in stub mode.
	// Not injected into job containers.
	JiraMCPURL string // JIRA_MCP_URL, optional

	// GitHub App credentials — alternative to GITHUB_TOKEN PAT.
	// When GitHubAppID is set, Edge uses installation tokens instead of a PAT.
	// GitHubAppPrivateKey accepts raw PEM or base64-encoded PEM (single-line env var).
	GitHubAppID             string // GITHUB_APP_ID
	GitHubAppInstallationID string // GITHUB_APP_INSTALLATION_ID
	GitHubAppPrivateKey     string // GITHUB_APP_PRIVATE_KEY

	// npm registry proxy — credentials are Edge-only, never injected into job
	// containers. Containers point npm_config_registry at the Edge Gateway
	// /npm/ prefix instead.
	NPMToken string // NPM_TOKEN, optional (empty → public-only mode)
	// NPMPrivateScopes is a comma-separated list of npm scopes (e.g.
	// "@your-org") for which the Edge injects the NPM bearer token upstream.
	// When empty, auth is injected for every scoped request.
	NPMPrivateScopes string // NPM_PRIVATE_SCOPES
	// NPMUpstreamRegistry is the upstream npm registry base URL.
	NPMUpstreamRegistry string // NPM_UPSTREAM_REGISTRY

	// Go module proxy — private module prefixes are fetched from GitHub by the
	// Edge with credential injection; public modules forward to the upstream
	// proxy. Container env receives GOPROXY/GOPRIVATE/GONOSUMDB only.
	GOPrivateModules string // GO_PRIVATE_MODULES, comma-separated prefixes
	// GOUpstreamProxy is the upstream Go module proxy for public modules.
	GOUpstreamProxy string // GO_UPSTREAM_PROXY

	// Git Smart HTTP proxy — job containers clone private repos by targeting
	// /git/ on the Edge Gateway; the proxy injects a GitHub credential upstream
	// so containers never hold a git credential themselves.
	// GitAllowedHosts is a comma-separated list of upstream git hosts the proxy
	// is permitted to reach. Requests targeting any other host are rejected with
	// 403 to prevent SSRF. Default: "github.com".
	GitAllowedHosts string // GIT_ALLOWED_HOSTS, comma-separated

	// Control Plane integration — config sync
	// ControlPlaneURL is the base URL of the Control Plane API used by the Edge
	// Gateway config syncer and by the Runner token client.
	// When empty, config sync is disabled and the Edge Gateway keeps its static
	// configuration. Example: http://control-plane:8080.
	ControlPlaneURL string // CONTROL_PLANE_URL
	// EdgeCPToken is the service token sent as "X-Service-Token" to Control Plane
	// endpoints that require service authentication (edge config sync, job token
	// issuance). Never logged.
	EdgeCPToken string // EDGE_CP_TOKEN
	// EdgeConfigSyncInterval is how often the Edge Gateway pulls config from the
	// Control Plane. Default 30s.
	EdgeConfigSyncInterval time.Duration // EDGE_CONFIG_SYNC_INTERVAL

	// Metrics / observability
	// MetricsEnabled controls whether the Prometheus /metrics endpoint is
	// registered on the Edge Gateway app. Default true.
	MetricsEnabled bool // METRICS_ENABLED
	// MetricsPath is the HTTP path at which Prometheus metrics are served.
	// Default /metrics.
	MetricsPath string // METRICS_PATH

	// Runner — agent config (injected into job containers as env vars)
	// AgentModel is the default LLM model passed to the agent SDK inside the
	// container. Individual actions may override it. Maps to ANTHROPIC_MODEL env
	// in the container. Default "claude-sonnet-5-5".
	AgentModel string // ANTHROPIC_MODEL
	// AgentBaseURL is the LLM-compatible base URL the agent SDK should target.
	// When set it is injected as ANTHROPIC_BASE_URL into the container env,
	// pointing the SDK at the Edge Gateway instead of api.anthropic.com.
	// Default "" — resolved at runtime to EdgeGatewayURL (all agent traffic
	// flows through the gateway). Set an explicit value only to override.
	AgentBaseURL string // BULLER_AGENT_BASE_URL
	// AgentAuthScheme controls which credential header the SDK sends.
	// "bearer" (default) → ANTHROPIC_AUTH_TOKEN; Edge auth middleware requires Bearer.
	// "x-api-key" → ANTHROPIC_API_KEY; only valid if Edge accepts x-api-key header.
	// In buller the credential injected is always EDGE_JWT, not a raw provider key.
	AgentAuthScheme string // BULLER_AGENT_AUTH_SCHEME

	// Runner — edge token issuance
	// EdgeTokenTTL is the lifetime of execution tokens issued by the Control
	// Plane. Default 15m.
	EdgeTokenTTL time.Duration // EDGE_TOKEN_TTL
	// EdgeGatewayURL is the Edge Gateway address injected into job containers as
	// EDGE_URL alongside EDGE_JWT. Default http://edge-gateway:9090.
	EdgeGatewayURL string // EDGE_URL

	// Runner-side checkout. CheckoutToken is the GitHub PAT used by the runner
	// itself when it clones a repository into the job workspace before the job
	// container starts. It is passed to git via a GIT_ASKPASS helper — never as
	// process argv and never logged — and is never injected into job container
	// env (BuildEdgeEnv does not propagate it). When empty the runner skips the
	// runner-side clone and the in-container checkout action runs as fallback.
	//
	// Deprecated: superseded when EDGE_CP_TOKEN and EDGE_URL are both set, in
	// which case the runner fetches the credential from the Edge Gateway at job
	// runtime via GET /internal/github-token. This field is kept as a fallback
	// for deployments without an Edge Gateway.
	CheckoutToken string // BULLER_CHECKOUT_TOKEN
}

// Load reads configuration from environment variables
func Load() *Config {
	return &Config{
		DatabaseURL:     getEnv("DATABASE_URL", "postgres://buller:buller_password@localhost:5432/buller?sslmode=disable"),
		Port:            getEnv("PORT", "8080"),
		RunnerName:      getEnv("RUNNER_NAME", ""),
		Backend:           getEnv("BULLER_BACKEND", "docker"),
		DockerImage:       getEnv("BULLER_DOCKER_IMAGE", "ubuntu:22.04"),
		DockerCPUs:        getEnvFloat("BULLER_DOCKER_CPUS", 2.0),
		DockerMemoryGB:    getEnvInt("BULLER_DOCKER_MEMORY_GB", 2),
		DockerPidsLimit:   getEnvInt("BULLER_DOCKER_PIDS_LIMIT", 1024),
		DockerNetworkMode: getEnv("BULLER_DOCKER_NETWORK_MODE", "bridge"),

		ActionCacheDir:      getEnv("BULLER_ACTION_CACHE_DIR", ""),
		ActionRegistryURL:   getEnv("BULLER_ACTION_REGISTRY_URL", "https://github.com"),
		ActionRegistryToken: getEnv("BULLER_ACTION_REGISTRY_TOKEN", ""),
		ExtDir:              getEnv("BULLER_EXT_DIR", "./ext"),

		ArtifactBucket:              getEnv("BULLER_ARTIFACT_BUCKET", "buller-artifacts"),
		ArtifactS3Endpoint:          getEnv("BULLER_ARTIFACT_S3_ENDPOINT", ""),
		ArtifactS3Region:            getEnv("BULLER_ARTIFACT_S3_REGION", "us-east-1"),
		ArtifactAccessKeyID:         getEnv("BULLER_ARTIFACT_ACCESS_KEY_ID", getEnv("AWS_ACCESS_KEY_ID", "")),
		ArtifactSecretAccessKey:     getEnv("BULLER_ARTIFACT_SECRET_ACCESS_KEY", getEnv("AWS_SECRET_ACCESS_KEY", "")),
		ArtifactRetentionDays:       int(getEnvInt("BULLER_ARTIFACT_RETENTION_DAYS", 90)),

		EdgePort:      getEnv("EDGE_PORT", "9090"),
		EdgeJWTSecret: getEnv("EDGE_JWT_SECRET", ""),

		EdgeAllowLocalhost: getEnv("EDGE_ALLOW_LOCALHOST", "") == "true",
		EdgeRateLimit:       getEnvFloat("EDGE_RATE_LIMIT", 10),
		EdgeRateBurst:       getEnvInt("EDGE_RATE_BURST", 20),

		AnthropicAPIKey:  getEnv("ANTHROPIC_API_KEY", ""),
		AnthropicBaseURL: getEnv("ANTHROPIC_BASE_URL", ""),
		EdgeModelRoutes:  getEnv("EDGE_MODEL_ROUTES", ""),

		GitHubMCPURL: getEnv("GITHUB_MCP_URL", ""),
		GitHubToken:  getEnv("GITHUB_TOKEN", ""),

		GitHubAppID:             getEnv("GITHUB_APP_ID", ""),
		GitHubAppInstallationID: getEnv("GITHUB_APP_INSTALLATION_ID", ""),
		GitHubAppPrivateKey:     getEnv("GITHUB_APP_PRIVATE_KEY", ""),

		NotionMCPURL: getEnv("NOTION_MCP_URL", ""),
		JiraMCPURL:   getEnv("JIRA_MCP_URL", ""),

		NPMToken:            getEnv("NPM_TOKEN", ""),
		NPMPrivateScopes:    getEnv("NPM_PRIVATE_SCOPES", ""),
		NPMUpstreamRegistry: getEnv("NPM_UPSTREAM_REGISTRY", "https://registry.npmjs.org"),

		GOPrivateModules: getEnv("GO_PRIVATE_MODULES", ""),
		GOUpstreamProxy:  getEnv("GO_UPSTREAM_PROXY", "https://proxy.golang.org"),

		GitAllowedHosts: getEnv("GIT_ALLOWED_HOSTS", "github.com"),

		ControlPlaneURL:        getEnv("CONTROL_PLANE_URL", ""),
		EdgeCPToken:            getEnv("EDGE_CP_TOKEN", ""),
		EdgeConfigSyncInterval: getEnvDuration("EDGE_CONFIG_SYNC_INTERVAL", 30*time.Second),

		EdgeTokenTTL:   getEnvDuration("EDGE_TOKEN_TTL", 15*time.Minute),
		EdgeGatewayURL: getEnv("EDGE_URL", "http://edge-gateway:9090"),
		CheckoutToken:  getEnv("BULLER_CHECKOUT_TOKEN", ""),

		AgentModel:      getEnv("ANTHROPIC_MODEL", "claude-sonnet-5-5"),
		AgentBaseURL:    getEnv("BULLER_AGENT_BASE_URL", ""),
		AgentAuthScheme: getEnv("BULLER_AGENT_AUTH_SCHEME", "bearer"),

		MetricsEnabled: getEnvBool("METRICS_ENABLED", true),
		MetricsPath:    getEnv("METRICS_PATH", "/metrics"),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvFloat(key string, defaultValue float64) float64 {
	if value := os.Getenv(key); value != "" {
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f
		}
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int64) int64 {
	if value := os.Getenv(key); value != "" {
		if i, err := strconv.ParseInt(value, 10, 64); err == nil {
			return i
		}
	}
	return defaultValue
}

func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			return d
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		switch value {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return defaultValue
}
