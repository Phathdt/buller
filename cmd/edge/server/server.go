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
	"github.com/phathdt/buller/internal/github/credential"
	llmgateway "github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/usage"
	mcpgateway "github.com/phathdt/buller/internal/mcp/gateway"
	"github.com/phathdt/buller/internal/security"
	"github.com/rs/zerolog"
)

// Server wraps a Fiber app for the edge gateway.
type Server struct {
	app        *fiber.App
	cfg        *config.Config
	logger     zerolog.Logger
	llmGateway *llmgateway.LLMGateway
	mcpGateway *mcpgateway.MCPGateway
	githubCred credential.Provider
	npmProxy   fiber.Handler
	goProxy    fiber.Handler
	gitProxy   fiber.Handler
	summarizer usage.Summarizer
}

// New constructs a Server with middleware and routes registered.
// llmGateway and mcpGateway may each be nil, in which case the corresponding
// route is not mounted (used by unit tests that only exercise the health/auth
// surface). limiter may be nil to skip rate limiting. githubCred may be nil,
// in which case GET /internal/github-token returns 404. npmProxy, goProxy,
// and gitProxy may each be nil, in which case their respective route groups
// are not mounted.
func New(cfg *config.Config, logger zerolog.Logger, validator auth.Validator, recorder telemetry.Recorder, llmGateway *llmgateway.LLMGateway, mcpGateway *mcpgateway.MCPGateway, limiter *security.TokenBucketLimiter, githubCred credential.Provider, npmProxy fiber.Handler, goProxy fiber.Handler, gitProxy fiber.Handler, summarizer usage.Summarizer) *Server {
	app := fiber.New(fiber.Config{
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0, // no timeout so SSE streams are never cut off mid-response
		IdleTimeout:  60 * time.Second,
	})

	s := &Server{app: app, cfg: cfg, logger: logger, llmGateway: llmGateway, mcpGateway: mcpGateway, githubCred: githubCred, npmProxy: npmProxy, goProxy: goProxy, gitProxy: gitProxy, summarizer: summarizer}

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

	// Service-to-service GitHub credential endpoint. Auth is an X-Service-Token
	// header (not Bearer JWT) so the JWT auth middleware is configured to skip
	// this path. The endpoint is disabled (404) when EdgeCPToken is empty or
	// when no credential provider was wired.
	s.app.Get("/internal/github-token", s.handleGitHubToken)

	// npm registry proxy. Unauthenticated at the Edge (network-isolated, same
	// posture as /internal/github-token and /metrics) because the npm client
	// cannot generically send a Bearer JWT to a proxy URL. The handler injects
	// upstream credentials itself; they never reach the caller.
	if s.npmProxy != nil {
		s.app.All("/npm/*", s.npmProxy)
	}

	// Go module proxy (GOPROXY protocol). Same unauthenticated, network-isolated
	// posture as /npm/ — the go tool cannot send a Bearer JWT to a GOPROXY URL
	// without Go 1.24+ GOAUTH plumbing in every image. GET only: the protocol
	// is read-only.
	if s.goProxy != nil {
		s.app.Get("/goproxy/*", s.goProxy)
	}

	// Git Smart HTTP proxy. Same unauthenticated, network-isolated posture as
	// /npm/ and /goproxy/ — the git client cannot send a Bearer JWT to a
	// credential.helper-rewritten URL without additional configuration in every
	// image. The handler injects upstream credentials itself; they never reach
	// the container. git-receive-pack (push) is always rejected by the handler.
	if s.gitProxy != nil {
		s.app.All("/git/*", s.gitProxy)
	}

	// Usage metering endpoints. JWT-authenticated like every other route; the
	// claims embedded in the token must match the path scope, so one job's
	// token cannot read another job's or org's usage. Mounted only when a
	// summarizer is wired (Postgres connected, or the in-memory fallback).
	if s.summarizer != nil {
		s.app.Get("/v1/usage/jobs/:jobId", s.handleJobUsage)
		s.app.Get("/v1/usage/orgs/:orgId", s.handleOrgUsage)
	}
}

func (s *Server) handleJobUsage(c fiber.Ctx) error {
	claims, ok := c.Locals("claims").(*auth.ExecutionClaims)
	if !ok || claims == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	jobID := c.Params("jobId")
	if jobID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "job id is required"})
	}
	if claims.JobID != jobID {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "token does not grant access to this job"})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	summary, err := s.summarizer.SummarizeJob(ctx, jobID)
	if err != nil {
		s.logger.Error().Err(err).Str("job_id", jobID).Msg("failed to summarize job usage")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to summarize usage"})
	}
	return c.JSON(summary)
}

func (s *Server) handleOrgUsage(c fiber.Ctx) error {
	claims, ok := c.Locals("claims").(*auth.ExecutionClaims)
	if !ok || claims == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	orgID := c.Params("orgId")
	if orgID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "org id is required"})
	}
	if claims.OrgID != orgID {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "token does not grant access to this org"})
	}
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()
	summary, err := s.summarizer.SummarizeOrg(ctx, orgID)
	if err != nil {
		s.logger.Error().Err(err).Str("org_id", orgID).Msg("failed to summarize org usage")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "failed to summarize usage"})
	}
	return c.JSON(summary)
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

// handleGitHubToken serves GET /internal/github-token. Auth is a shared
// service token passed via X-Service-Token; Bearer JWT is not required (the
// JWT middleware skips this path). The token value is never logged.
func (s *Server) handleGitHubToken(c fiber.Ctx) error {
	// Disabled when no service token or no credential provider is configured.
	if s.cfg.EdgeCPToken == "" || s.githubCred == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "not found"})
	}

	if c.Get("X-Service-Token") != s.cfg.EdgeCPToken {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}

	tok, err := s.githubCred.Token(c.Context())
	if err != nil {
		s.logger.Error().Err(err).Msg("github credential provider error")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "credential unavailable"})
	}

	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{
		"token":      tok,
		"expires_at": "0001-01-01T00:00:00Z",
	})
}
