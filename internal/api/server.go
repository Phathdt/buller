package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/phathdt/buller/internal/database"
	"github.com/rs/zerolog"
)

// Server represents the HTTP API server
type Server struct {
	router *gin.Engine
	server *http.Server
	db     *database.DB
	logger zerolog.Logger
}

// New creates a new API server
func New(db *database.DB, logger zerolog.Logger) *Server {
	// Set Gin to release mode if not in debug
	if logger.GetLevel() != zerolog.DebugLevel {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()

	// Add middleware
	router.Use(gin.Recovery())
	router.Use(CORSMiddleware())

	// Request logging middleware
	router.Use(func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		method := c.Request.Method

		c.Next()

		duration := time.Since(start)
		statusCode := c.Writer.Status()

		logger.Info().
			Str("method", method).
			Str("path", path).
			Int("status", statusCode).
			Dur("duration", duration).
			Msg("HTTP request")
	})

	s := &Server{
		router: router,
		db:     db,
		logger: logger,
	}

	// Register routes
	s.registerRoutes()

	return s
}

// registerRoutes sets up all API routes
func (s *Server) registerRoutes() {
	api := s.router.Group("/api")
	{
		// Job management
		api.POST("/jobs", s.CreateJobHandler)
		api.GET("/jobs", s.ListJobsHandler)
		api.GET("/jobs/:id", s.GetJobHandler)

		// Logs
		api.GET("/jobs/:id/logs", s.GetLogsHandler)
		api.GET("/jobs/:id/logs/stream", s.StreamLogsHandler)
	}

	// Health check
	s.router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "healthy",
		})
	})
}

// Start starts the HTTP server
func (s *Server) Start(port string) error {
	addr := fmt.Sprintf(":%s", port)

	s.server = &http.Server{
		Addr:         addr,
		Handler:      s.router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0, // No timeout for SSE streams
		IdleTimeout:  60 * time.Second,
	}

	s.logger.Info().Str("address", addr).Msg("Starting HTTP server")

	if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("failed to start server: %w", err)
	}

	return nil
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info().Msg("Shutting down HTTP server")

	if err := s.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("failed to shutdown server: %w", err)
	}

	return nil
}
