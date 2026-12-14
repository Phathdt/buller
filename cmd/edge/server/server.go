package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/phathdt/buller/cmd/edge/telemetry"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/config"
	llmgateway "github.com/phathdt/buller/internal/llm/gateway"
	mcpgateway "github.com/phathdt/buller/internal/mcp/gateway"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
)

// Server wraps a Fiber app for the edge gateway.
type Server struct {
	app        *fiber.App
	logger     zerolog.Logger
	llmGateway *llmgateway.LLMGateway
	mcpGateway *mcpgateway.MCPGateway
}

// New constructs a Server with middleware and routes registered.
// llmGateway and mcpGateway may each be nil, in which case the corresponding
// route is not mounted (used by unit tests that only exercise the health/auth
// surface). limiter may be nil to skip rate limiting.
func New(cfg *config.Config, logger zerolog.Logger, validator auth.Validator, recorder telemetry.Recorder, llmGateway *llmgateway.LLMGateway, mcpGateway *mcpgateway.MCPGateway, limiter *security.TokenBucketLimiter) *Server {
	app := fiber.New(fiber.Config{
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0, // no timeout so SSE streams are never cut off mid-response
		IdleTimeout:  60 * time.Second,
	})

	s := &Server{app: app, logger: logger, llmGateway: llmGateway, mcpGateway: mcpGateway}

	// Recovery middleware
	app.Use(func(c fiber.Ctx) error {
		defer func() {
			if r := recover(); r != nil {
				logger.Error().Interface("panic", r).Msg("panic recovered")
				_ = c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "internal server error"})
			}
		}()
		return c.Next()
	})

	// Request logger + telemetry recorder
	app.Use(func(c fiber.Ctx) error {
		start := time.Now()
		method := c.Method()
		path := c.Path()

		err := c.Next()

		duration := time.Since(start)
		statusCode := c.Response().StatusCode()

		logger.Info().
			Str("method", method).
			Str("path", path).
			Int("status", statusCode).
			Dur("duration", duration).
			Msg("request")

		recorder.RecordRequest(method, path, statusCode, duration)
		return err
	})

	// Auth middleware (skips /health and /ready internally)
	app.Use(auth.New(validator))

	// Rate limiter middleware: enforce per-jti token bucket.
	// Claims are available via c.Locals after the auth middleware runs.
	// Requests without claims (health/ready) pass through — auth middleware
	// has already rejected everything else.
	if limiter != nil {
		app.Use(func(c fiber.Ctx) error {
			claims, ok := c.Locals("claims").(*auth.ExecutionClaims)
			if !ok || claims == nil {
				return c.Next()
			}
			if !limiter.Allow(claims.ID, claims.ExpiresAt.Time) {
				return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"error": "rate limit exceeded"})
			}
			return c.Next()
		})
	}

	s.registerRoutes()
	return s
}

func (s *Server) registerRoutes() {
	s.app.Get("/health", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "healthy"})
	})

	s.app.Get("/ready", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ready"})
	})

	s.app.Get("/ping", func(c fiber.Ctx) error {
		claims, ok := c.Locals("claims").(*auth.ExecutionClaims)
		if !ok || claims == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		return c.JSON(fiber.Map{
			"org_id": claims.OrgID,
			"job_id": claims.JobID,
		})
	})

	// LLM completions route. Mounted via the adaptor as a raw net/http handler:
	// httputil.ReverseProxy streams SSE chunks through the fasthttpadaptor
	// writer, which switches to SetBodyStreamWriter on Flush() and therefore
	// bypasses Fiber's response buffering. Claims are read from r.Context()
	// (fasthttp user values set by the auth middleware under ClaimsContextKey).
	if s.llmGateway != nil {
		s.app.Post("/v1/chat/completions", adaptor.HTTPHandler(s.llmGateway))
		// Native Anthropic endpoint: agent SDKs that set ANTHROPIC_BASE_URL to
		// this gateway POST Anthropic-format requests to /v1/messages. The
		// handler is a passthrough proxy (verify JWT → swap provider key →
		// forward), so bodies and SSE streams cross unchanged.
		s.app.Post("/v1/messages", adaptor.HTTPHandler(http.HandlerFunc(s.llmGateway.ServeMessages)))
	}

	// MCP endpoint. Mounted via the adaptor as a raw net/http handler so the
	// gateway can read claims from r.Context() the same way the LLM gateway
	// does (fasthttp user values set by the auth middleware under
	// ClaimsContextKey).
	if s.mcpGateway != nil {
		s.app.Post("/mcp", adaptor.HTTPHandler(s.mcpGateway))
	}
}

// Start begins listening on the given port. It blocks until the server stops.
func (s *Server) Start(port string) error {
	addr := fmt.Sprintf(":%s", port)
	s.logger.Info().Str("address", addr).Msg("starting edge gateway")
	if err := s.app.Listen(addr); err != nil {
		return fmt.Errorf("edge server listen: %w", err)
	}
	return nil
}

// Shutdown gracefully stops the server within the deadline of ctx.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info().Msg("shutting down edge gateway")
	if err := s.app.ShutdownWithContext(ctx); err != nil {
		return fmt.Errorf("edge server shutdown: %w", err)
	}
	return nil
}

// Test forwards a request directly to the Fiber app without binding a port.
// It is intended for use in unit tests only.
func (s *Server) Test(req *http.Request, config ...fiber.TestConfig) (*http.Response, error) {
	return s.app.Test(req, config...)
}
