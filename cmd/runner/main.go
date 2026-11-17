package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/docker/docker/client"
	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/runner"
	"github.com/phathdt/buller/internal/runner/backend/docker"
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

	// Remove containers left behind by runners that are no longer active
	if cfg.Backend == "docker" {
		cleanupStaleDockerContainers(ctx, db, logger)
	}

	// Create and start worker
	w, err := runner.NewWorker(db, runnerID, cfg, logger)
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to create worker")
	}
	defer w.Close()

	if err := w.Start(ctx); err != nil {
		logger.Error().Err(err).Msg("worker stopped with error")
		os.Exit(1)
	}

	logger.Info().Msg("runner shutdown complete")
}

// cleanupStaleDockerContainers removes buller containers whose owning runner is
// no longer active. Failures are logged and do not stop the runner.
func cleanupStaleDockerContainers(ctx context.Context, db *database.DB, logger zerolog.Logger) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		logger.Warn().Err(err).Msg("skipping stale container cleanup: failed to create Docker client")
		return
	}
	defer cli.Close()

	runners, err := db.Queries.GetActiveRunners(ctx)
	if err != nil {
		logger.Warn().Err(err).Msg("skipping stale container cleanup: failed to list active runners")
		return
	}

	activeRunnerIDs := make(map[string]bool, len(runners))
	for _, r := range runners {
		activeRunnerIDs[r.ID] = true
	}

	if err := docker.CleanupStaleContainers(ctx, cli, activeRunnerIDs, logger); err != nil {
		logger.Warn().Err(err).Msg("stale container cleanup failed")
	}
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
