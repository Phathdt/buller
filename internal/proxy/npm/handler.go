// Package npmproxy implements a transparent npm registry proxy that injects
// Authorization credentials for private scopes before forwarding requests to
// an upstream npm registry.  Job containers set npm_config_registry to the
// Edge Gateway npm prefix; real credentials never enter the container env.
package npmproxy

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// Config holds the runtime parameters for the npm proxy handler.
type Config struct {
	// UpstreamRegistry is the base URL of the upstream npm registry,
	// e.g. "https://registry.npmjs.org".
	UpstreamRegistry string
	// Token is the NPM_TOKEN value.  When empty, no Authorization header is
	// injected (public-only mode).
	Token string
	// PrivateScopes is the parsed NPM_PRIVATE_SCOPES list.  When empty, auth
	// is injected for all requests (fully-private registry mode).
	PrivateScopes []string
	// HTTPClient is used for upstream requests.  A nil value causes the
	// handler to use a default client with a 30 s timeout.
	HTTPClient *http.Client
}

// NewHandler returns a Fiber handler that proxies npm requests to the upstream
// registry, optionally injecting credentials for private scopes.
func NewHandler(cfg Config) fiber.Handler {
	if cfg.UpstreamRegistry == "" {
		cfg.UpstreamRegistry = "https://registry.npmjs.org"
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}

	return func(c fiber.Ctx) error {
		// Strip the /npm/ prefix from the request path.
		remaining := strings.TrimPrefix(c.Path(), "/npm")
		remaining = strings.TrimLeft(remaining, "/")

		// Determine whether the request targets a private scope.
		scope := scopeFromPath(remaining)
		inject := cfg.Token != "" && isPrivate(scope, cfg.PrivateScopes)

		// Build the upstream URL.
		rawQuery := string(c.Request().URI().QueryString())
		upstreamURL := cfg.UpstreamRegistry + "/" + remaining
		if rawQuery != "" {
			upstreamURL += "?" + rawQuery
		}

		// Copy body when present (e.g. npm login, publish).
		body := c.Request().BodyStream()

		upstreamReq, err := http.NewRequestWithContext(
			c.Context(), c.Method(), upstreamURL, body,
		)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(
				fiber.Map{"error": "failed to build upstream request"},
			)
		}

		// Forward headers, excluding hop-by-hop ones.
		for k, v := range c.Request().Header.All() {
			name := string(k)
			switch strings.ToLower(name) {
			case "host", "connection", "transfer-encoding", "authorization":
				// Drop: host is set by http.Client; transfer-encoding and
				// connection are hop-by-hop; authorization is managed below.
			default:
				upstreamReq.Header.Set(name, string(v))
			}
		}

		if inject {
			upstreamReq.Header.Set("Authorization", fmt.Sprintf("Bearer %s", cfg.Token))
		}

		resp, err := cfg.HTTPClient.Do(upstreamReq)
		if err != nil {
			return c.Status(fiber.StatusBadGateway).JSON(
				fiber.Map{"error": "upstream unavailable"},
			)
		}
		defer resp.Body.Close()

		// Copy upstream response status and headers.
		c.Status(resp.StatusCode)
		for name, values := range resp.Header {
			if strings.EqualFold(name, "transfer-encoding") {
				continue
			}
			for _, v := range values {
				c.Set(name, v)
			}
		}

		// Stream the body back.
		if _, err := io.Copy(c.Response().BodyWriter(), resp.Body); err != nil {
			// Body already partially written; we cannot change the status code.
			return nil
		}
		return nil
	}
}

// scopeFromPath extracts the npm scope from the request path.  The scope is
// the first path segment when it starts with "@", e.g. "@org" from
// "@org/pkg/...".  Returns an empty string for unscoped packages.
func scopeFromPath(path string) string {
	seg, _, _ := strings.Cut(path, "/")
	if strings.HasPrefix(seg, "@") {
		return seg
	}
	return ""
}

// isPrivate reports whether the given scope should have credentials injected.
// When privateScopes is empty every request is treated as private.  Scope
// comparison is case-insensitive.
func isPrivate(scope string, privateScopes []string) bool {
	if scope == "" {
		// Unscoped packages are never treated as private.
		return false
	}
	if len(privateScopes) == 0 {
		return true
	}
	for _, s := range privateScopes {
		if strings.EqualFold(scope, s) {
			return true
		}
	}
	return false
}
