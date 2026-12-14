package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"time"
)

// edgeJWTEnvVar and edgeURLEnvVar are the only Edge-related variables injected
// into job containers. Provider API keys (e.g. ANTHROPIC_API_KEY) must never
// appear in container env; the Edge Gateway holds them outside the container.
const (
	edgeJWTEnvVar = "EDGE_JWT"
	edgeURLEnvVar = "EDGE_URL"

	// agentModelEnvVar tells the agent SDK which model to use when calling the
	// Edge Gateway LLM endpoint.
	agentModelEnvVar = "ANTHROPIC_MODEL"

	// anthropicBaseURLEnvVar redirects the agent SDK to the Edge Gateway
	// (or another compatible proxy) instead of calling Anthropic directly.
	anthropicBaseURLEnvVar = "ANTHROPIC_BASE_URL"

	// anthropicAPIKeyEnvVar / anthropicAuthTokenEnvVar carry the EDGE_JWT as the
	// SDK credential, chosen by AgentAuthScheme. The value is the execution JWT,
	// never a raw provider key.
	anthropicAPIKeyEnvVar    = "ANTHROPIC_API_KEY"
	anthropicAuthTokenEnvVar = "ANTHROPIC_AUTH_TOKEN"

	authSchemeBearer = "bearer"

	// npm proxy env var injected into the container so the npm CLI routes
	// through the Edge Gateway without holding an npm token itself.
	npmRegistryEnvVar = "npm_config_registry"

	// Go module proxy env vars injected into the container so go commands
	// route through the Edge Gateway for all module fetches.
	goProxyEnvVar   = "GOPROXY"
	goNoSumDBEnvVar = "GONOSUMDB"
	goPrivateEnvVar = "GOPRIVATE"

	// Git Smart HTTP proxy env vars injected into the container so git clones
	// of https://github.com/... URLs transparently route through the Edge
	// Gateway's /git/ prefix. GIT_CONFIG_COUNT/KEY/VALUE is the git multi-config
	// env mechanism; url.<base>.insteadOf rewrites remote URLs before git
	// resolves them, so agent scripts and Dockerfiles need no changes.
	gitConfigCountEnvVar  = "GIT_CONFIG_COUNT"
	gitConfigKey0EnvVar   = "GIT_CONFIG_KEY_0"
	gitConfigValue0EnvVar = "GIT_CONFIG_VALUE_0"

	// gitInsteadOfValue is the GitHub HTTPS base URL that git rewrites to the
	// Edge Gateway git proxy. The key suffix ".insteadOf" is built dynamically
	// from the configured proxy URL so it matches the actual gateway address.
	gitInsteadOfValue = "https://github.com/"
)

// TokenClient fetches execution JWTs from the Control Plane at job dispatch
// time. When the Control Plane base URL is empty the client is disabled and
// every call is a no-op, so jobs still run without an Edge integration.
type TokenClient struct {
	baseURL      string
	serviceToken string
	httpClient   *http.Client
}

// NewTokenClient builds a Control Plane token client. An empty baseURL
// disables the client.
func NewTokenClient(baseURL, serviceToken string) *TokenClient {
	return &TokenClient{
		baseURL:      baseURL,
		serviceToken: serviceToken,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
	}
}

// Enabled reports whether the client can talk to a Control Plane.
func (c *TokenClient) Enabled() bool {
	return c != nil && c.baseURL != ""
}

// IssueJobToken calls POST /api/jobs/:id/token and returns the signed JWT.
// The token value is never logged by this client.
func (c *TokenClient) IssueJobToken(ctx context.Context, jobID int64) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("token client disabled: control plane URL not configured")
	}

	url := fmt.Sprintf("%s/api/jobs/%s/token", c.baseURL, strconv.FormatInt(jobID, 10))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return "", fmt.Errorf("build token request: %w", err)
	}
	if c.serviceToken != "" {
		req.Header.Set("X-Service-Token", c.serviceToken)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("call token endpoint: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint returned status %d", resp.StatusCode)
	}

	var payload struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if payload.Token == "" {
		return "", fmt.Errorf("token endpoint returned empty token")
	}

	return payload.Token, nil
}

// AgentEnvOptions carries the agent-related config fields that BuildEdgeEnv
// needs to inject into the container env.
type AgentEnvOptions struct {
	// Model is the default model for the agent SDK; injected into the
	// container as ANTHROPIC_MODEL.
	Model string
	// BaseURL is the endpoint the agent SDK targets; injected into the
	// container as ANTHROPIC_BASE_URL. Normally the Edge Gateway URL so all
	// agent traffic flows runner → edge → llm.
	BaseURL string
	// AuthScheme is "bearer" (default) or "x-api-key". It controls which
	// credential header the SDK sends to the Edge Gateway. In buller the
	// credential is always the EDGE_JWT (a scoped execution token), never a
	// raw provider key.
	AuthScheme string
	// NPMRegistry is the Edge Gateway npm proxy URL. When non-empty,
	// npm_config_registry is injected into the container env so the npm CLI
	// routes through the Edge Gateway without holding an npm token itself.
	// Example: "http://edge-gateway:9090/npm/"
	NPMRegistry string
	// GoProxyURL is the Edge Gateway GOPROXY endpoint. When non-empty,
	// GOPROXY is injected as "<GoProxyURL>,direct" so all go module fetches
	// flow through the Edge Gateway first.
	GoProxyURL string
	// GONoSumPaths is the comma-separated list of module path prefixes for
	// which GONOSUMDB and GOPRIVATE are set, suppressing checksum database
	// lookups for private modules.
	GONoSumPaths string
	// GitProxyURL is the Edge Gateway git proxy base URL. When non-empty,
	// GIT_CONFIG_COUNT/KEY/VALUE are injected so git rewrites all
	// https://github.com/ clone URLs to route through the Edge Gateway.
	// Example: "http://edge-gateway:9090/git/"
	GitProxyURL string
}

// BuildEdgeEnv returns the container env additions for Edge Gateway access.
// It sets EDGE_JWT (when a token was issued), EDGE_URL, ANTHROPIC_MODEL,
// ANTHROPIC_BASE_URL, and the SDK credential header env var
// (ANTHROPIC_AUTH_TOKEN or ANTHROPIC_API_KEY) carrying the JWT token.
// Provider API keys are deliberately absent from the returned map.
func BuildEdgeEnv(existing map[string]string, token, gatewayURL string, agentOpts AgentEnvOptions) map[string]string {
	env := existing
	if env == nil {
		env = make(map[string]string)
	} else {
		env = copyEnvMap(env)
	}

	if token != "" {
		env[edgeJWTEnvVar] = token
	}
	if gatewayURL != "" {
		env[edgeURLEnvVar] = gatewayURL
	}
	if agentOpts.Model != "" {
		env[agentModelEnvVar] = agentOpts.Model
	}
	// Point the agent SDK at the configured base URL (e.g. Edge Gateway or
	// 9router). When empty the SDK calls api.anthropic.com directly.
	if agentOpts.BaseURL != "" {
		env[anthropicBaseURLEnvVar] = agentOpts.BaseURL
	}
	// Inject the execution JWT as the SDK credential using the configured auth
	// scheme. The JWT is a scoped execution token, never a raw provider key.
	if token != "" {
		switch agentOpts.AuthScheme {
		case authSchemeBearer:
			env[anthropicAuthTokenEnvVar] = token
		default: // "x-api-key" or empty → default header
			env[anthropicAPIKeyEnvVar] = token
		}
	}

	// npm registry proxy: point the npm CLI at the Edge Gateway's /npm/ prefix.
	// The container never holds an npm token; the Edge injects credentials
	// upstream for private scopes only.
	if agentOpts.NPMRegistry != "" {
		env[npmRegistryEnvVar] = agentOpts.NPMRegistry
	}

	// Go module proxy: point the go tool at the Edge Gateway's /goproxy prefix
	// with a "direct" fallback. GOPRIVATE/GONOSUMDB suppress proxy.golang.org
	// and checksum-database lookups for private module prefixes, which the
	// upstream proxy cannot serve. Raw credentials are never injected.
	if agentOpts.GoProxyURL != "" {
		env[goProxyEnvVar] = agentOpts.GoProxyURL + ",direct"
		if agentOpts.GONoSumPaths != "" {
			env[goNoSumDBEnvVar] = agentOpts.GONoSumPaths
			env[goPrivateEnvVar] = agentOpts.GONoSumPaths
		}
	}

	// Git Smart HTTP proxy: rewrite all https://github.com/ clone URLs inside
	// the container to route through the Edge Gateway's /git/ prefix. The
	// GIT_CONFIG_COUNT/KEY/VALUE mechanism is the standard multi-config env
	// approach; url.<base>.insteadOf is applied by git before any network call.
	// Raw credentials are never injected; the Edge injects them upstream.
	if agentOpts.GitProxyURL != "" {
		insteadOfKey := "url." + agentOpts.GitProxyURL + ".insteadOf"
		env[gitConfigCountEnvVar] = "1"
		env[gitConfigKey0EnvVar] = insteadOfKey
		env[gitConfigValue0EnvVar] = gitInsteadOfValue
	}

	return env
}

func copyEnvMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src)+2)
	maps.Copy(dst, src)
	return dst
}

// agentBaseURL returns the URL the agent SDK should target.
// When an explicit override is configured it is used as-is.
// Otherwise the Edge Gateway base URL is used so that all agent traffic flows
// through the gateway (runner → edge → llm).
func agentBaseURL(configured, gatewayURL string) string {
	if configured != "" {
		return configured
	}
	return gatewayURL
}
