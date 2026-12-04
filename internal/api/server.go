package api

import (
	"context"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/oaswrap/spec/adapter/fiberv3openapi"
	"github.com/oaswrap/spec/option"
	"github.com/phathdt/buller/internal/database"
	"github.com/rs/zerolog"
)

// Server represents the HTTP API server
type Server struct {
	app    *fiber.App
	router fiberv3openapi.Generator
	db     *database.DB
	logger zerolog.Logger
}

// New creates a new API server
func New(db *database.DB, logger zerolog.Logger) *Server {
	app := fiber.New(fiber.Config{
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0, // No timeout for SSE streams
		IdleTimeout:  60 * time.Second,
	})

	s := &Server{
		app:    app,
		db:     db,
		logger: logger,
	}

	// Add middleware
	s.setupMiddleware()

	// Register routes with OpenAPI
	s.registerRoutes()

	return s
}

// setupMiddleware configures middleware
func (s *Server) setupMiddleware() {
	// Recovery middleware
	s.app.Use(func(c fiber.Ctx) error {
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error().Interface("panic", r).Msg("Panic recovered")
				c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "Internal server error",
				})
			}
		}()
		return c.Next()
	})

	// CORS middleware
	s.app.Use(CORSMiddleware())

	// Request logging middleware
	s.app.Use(func(c fiber.Ctx) error {
		start := time.Now()
		path := c.Path()
		method := c.Method()

		err := c.Next()

		duration := time.Since(start)
		statusCode := c.Response().StatusCode()

		s.logger.Info().
			Str("method", method).
			Str("path", path).
			Int("status", statusCode).
			Dur("duration", duration).
			Msg("HTTP request")

		return err
	})
}

// registerRoutes sets up all API routes with OpenAPI documentation
func (s *Server) registerRoutes() {
	s.router = fiberv3openapi.NewRouter(s.app,
		option.WithOpenAPIVersion("3.1.0"),
		option.WithTitle("Buller Job Queue API"),
		option.WithVersion("1.0"),
		option.WithDescription("Type-safe distributed job queue with real-time log streaming and lease-based execution"),
		option.WithServer("/api"),
	)

	api := s.router.Group("/api")

	// Job management
	s.registerJobRoutes(api)

	// Workflow runs
	s.registerRunRoutes(api)

	// Logs
	s.registerLogRoutes(api)

	// Runners
	s.registerRunnerRoutes(api)

	// Health check
	s.app.Get("/health", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"status": "healthy",
		})
	})
}

// Start starts the HTTP server
func (s *Server) Start(port string) error {
	addr := fmt.Sprintf(":%s", port)
	s.logger.Info().Str("address", addr).Msg("Starting HTTP server")

	if err := s.app.Listen(addr); err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}

	return nil
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info().Msg("Shutting down HTTP server")

	if err := s.app.ShutdownWithContext(ctx); err != nil {
		return fmt.Errorf("failed to shutdown server: %w", err)
	}

	return nil
}

// ExportOpenAPI exports the OpenAPI specification to a file
func (s *Server) ExportOpenAPI(filename string) error {
	if s.router == nil {
		return fmt.Errorf("router not initialized")
	}

	if err := s.router.WriteSchemaTo(filename); err != nil {
		return fmt.Errorf("write OpenAPI schema: %w", err)
	}

	return nil
}
