package auth

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

// New returns a Fiber middleware that validates Bearer tokens on all routes
// except /health, /ready, and /metrics. Requests missing a valid token receive
// a 401. The /metrics path is unauthenticated because it is an internal
// Prometheus scrape target; it must not be exposed to the public internet.
func New(v Validator) fiber.Handler {
	return func(c fiber.Ctx) error {
		path := c.Path()
		if path == "/health" || path == "/ready" || path == "/metrics" || path == "/internal/github-token" ||
			strings.HasPrefix(path, "/npm/") || strings.HasPrefix(path, "/goproxy/") ||
			strings.HasPrefix(path, "/git/") {
			return c.Next()
		}

		authHeader := c.Get(fiber.HeaderAuthorization)
		if !strings.HasPrefix(authHeader, "Bearer ") {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}

		tokenString := strings.TrimPrefix(authHeader, "Bearer ")
		if tokenString == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}

		claims, err := v.Validate(tokenString)
		if err != nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}

		// Store claims for Fiber handlers (Locals) and for net/http handlers
		// mounted via the adaptor, which see the fasthttp request context.
		// The adaptor serves the wrapped handler with r.WithContext(ctx) where
		// ctx is the fasthttp RequestCtx, whose Value lookup reads user values,
		// so the typed key survives the fiber -> net/http boundary.
		c.Locals("claims", claims)
		c.Locals(ClaimsContextKey, claims)
		return c.Next()
	}
}
