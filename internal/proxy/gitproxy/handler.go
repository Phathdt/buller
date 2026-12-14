// Package gitproxy implements a Git Smart HTTP proxy on the Edge Gateway.
// Job containers clone private GitHub repositories by targeting the /git/
// prefix; the proxy injects a GitHub credential upstream so the container
// never holds a git credential itself.
//
// Git Smart HTTP uses two protocol endpoints:
//
//	GET  /<path>/info/refs?service=git-upload-pack   → discovery
//	POST /<path>/git-upload-pack                      → pack negotiation (clone/fetch)
//	POST /<path>/git-receive-pack                     → push (disabled; always 403)
package gitproxy

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/phathdt/buller/internal/github/credential"
	"github.com/rs/zerolog"
)

// Config holds the runtime parameters for the Git Smart HTTP proxy handler.
type Config struct {
	// GitHubCred supplies the bearer token for upstream auth. A nil provider
	// makes every request fail with 502.
	GitHubCred credential.Provider
	// AllowedHosts limits which upstream git hosts are reachable. Requests
	// targeting a host not in this list are rejected with 403 to prevent SSRF.
	// Default: ["github.com"]
	AllowedHosts []string
	// HTTPClient is used for upstream requests. A nil value causes the handler
	// to use a default client with a 60 s timeout.
	HTTPClient *http.Client
	// Logger receives error diagnostics. The zero logger discards output.
	Logger zerolog.Logger
}

// receivePack is the git push endpoint. The proxy always rejects it; push
// goes through the MCP workflow, not direct container access.
const receivePack = "git-receive-pack"

// NewHandler returns a Fiber handler that proxies Git Smart HTTP requests
// to the upstream host with credential injection.
func NewHandler(cfg Config) fiber.Handler {
	if len(cfg.AllowedHosts) == 0 {
		cfg.AllowedHosts = []string{"github.com"}
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}

	return func(c fiber.Ctx) error {
		// Strip the /git/ prefix to obtain the upstream path, e.g.
		// "github.com/org/repo.git/info/refs".
		upstreamPath := strings.TrimPrefix(c.Path(), "/git")
		upstreamPath = strings.TrimLeft(upstreamPath, "/")

		// Block git-receive-pack (push) unconditionally. Containers must not
		// push directly — push goes through the MCP workflow.
		if strings.HasSuffix(upstreamPath, "/"+receivePack) || c.Path() == "/git/"+receivePack {
			return c.Status(fiber.StatusForbidden).SendString("git push not allowed")
		}

		// Extract the upstream host from the path (first segment).
		host, _, _ := strings.Cut(upstreamPath, "/")
		if !isAllowedHost(host, cfg.AllowedHosts) {
			cfg.Logger.Warn().Str("host", host).Msg("gitproxy: upstream host not in allow list")
			return c.Status(fiber.StatusForbidden).SendString("upstream host not allowed")
		}

		// Reconstruct the upstream URL.
		rawQuery := string(c.Request().URI().QueryString())
		upstreamURL := "https://" + upstreamPath
		if rawQuery != "" {
			upstreamURL += "?" + rawQuery
		}

		// Fetch the credential. The token value is never logged.
		tok, err := cfg.GitHubCred.Token(c.Context())
		if err != nil {
			cfg.Logger.Error().Err(err).Msg("gitproxy: credential provider error")
			return c.Status(fiber.StatusBadGateway).SendString("credential unavailable")
		}

		// Build the upstream request, forwarding the original method and body.
		body := c.Request().BodyStream()
		upstreamReq, err := http.NewRequestWithContext(c.Context(), c.Method(), upstreamURL, body)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("failed to build upstream request")
		}

		// Forward headers, excluding hop-by-hop and authorization (replaced below).
		for k, v := range c.Request().Header.All() {
			name := string(k)
			switch strings.ToLower(name) {
			case "host", "connection", "transfer-encoding", "authorization":
				// Drop: host is set by http.Client; others are hop-by-hop or
				// replaced by credential injection below.
			default:
				upstreamReq.Header.Set(name, string(v))
			}
		}

		// GitHub PAT basic-auth format expected by git: username "x-oauth-basic",
		// password is the PAT. This is the standard git-over-HTTPS credential form.
		creds := base64.StdEncoding.EncodeToString([]byte("x-oauth-basic:" + tok))
		upstreamReq.Header.Set("Authorization", "Basic "+creds)
		upstreamReq.Header.Set("User-Agent", "buller-edge-gitproxy")

		resp, err := cfg.HTTPClient.Do(upstreamReq)
		if err != nil {
			cfg.Logger.Error().Err(err).Str("url", fmt.Sprintf("https://%s/...", host)).
				Msg("gitproxy: upstream request failed")
			return c.Status(fiber.StatusBadGateway).SendString("upstream unavailable")
		}
		defer resp.Body.Close()

		// Copy upstream response status and headers. Content-Type is critical for
		// the git protocol; git clients inspect it to detect smart vs. dumb HTTP.
		c.Status(resp.StatusCode)
		for name, values := range resp.Header {
			switch strings.ToLower(name) {
			case "transfer-encoding", "content-length":
				// Drop: Fiber manages framing; Content-Length may not match after
				// streaming and Transfer-Encoding is hop-by-hop.
				continue
			}
			for _, v := range values {
				c.Set(name, v)
			}
		}

		// Stream the response body back to the git client.
		if _, err := io.Copy(c.Response().BodyWriter(), resp.Body); err != nil {
			// Body already partially written; status code cannot be changed.
			return nil
		}
		return nil
	}
}

// isAllowedHost reports whether host is in the allow list. Comparison is
// case-insensitive.
func isAllowedHost(host string, allowed []string) bool {
	for _, h := range allowed {
		if strings.EqualFold(host, h) {
			return true
		}
	}
	return false
}
