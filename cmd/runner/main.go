package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/runner"
	"github.com/rs/zerolog"
)

func main() {
	// Setup logger
	logger := zerolog.New(os.Stdout).
		With().
		Timestamp().
		Logger().
		Output(zerolog.ConsoleWriter{
			Out:        os.Stdout,
			TimeFormat: time.RFC3339,
		})

	// Load configuration
	cfg := config.Load()

	// Generate runner ID from hostname + UUID
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	runnerID := fmt.Sprintf("%s-%s", hostname, uuid.New().String()[:8])

	logger.Info().
		Str("runner_id", runnerID).
		Str("database_url", maskDatabaseURL(cfg.DatabaseURL)).
		Msg("starting runner")

	// Create context
	ctx := context.Background()

	// Connect to database
	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to connect to database")
	}
	defer db.Close()

	logger.Info().Msg("database connected")

	// Create and start worker
	w := runner.NewWorker(db, runnerID, logger)

	if err := w.Start(ctx); err != nil {
		logger.Error().Err(err).Msg("worker stopped with error")
		os.Exit(1)
	}

	logger.Info().Msg("runner shutdown complete")
}

// maskDatabaseURL masks sensitive parts of the database URL for logging
func maskDatabaseURL(url string) string {
	// Simple masking: show only the host part
	// postgres://user:password@host:port/db -> postgres://***@host:port/db
	if len(url) > 20 {
		return url[:11] + "***" + url[len(url)-20:]
	}
	return "***"
}
