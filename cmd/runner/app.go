package runner

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/docker/docker/client"
	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	internalrunner "github.com/phathdt/buller/internal/runner"
	"github.com/phathdt/buller/internal/runner/backend/docker"
	"github.com/rs/zerolog"
)

func Run(ctx context.Context) error {
	logger := zerolog.New(os.Stdout).
		With().
		Timestamp().
		Logger().
		Output(zerolog.ConsoleWriter{
			Out:        os.Stdout,
			TimeFormat: time.RFC3339,
		})

	cfg := config.Load()

	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	runnerID := fmt.Sprintf("%s-%s", hostname, uuid.New().String()[:8])

	logger.Info().
		Str("runner_id", runnerID).
		Str("database_url", maskDatabaseURL(cfg.DatabaseURL)).
		Msg("starting runner")

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer db.Close()

	logger.Info().Msg("database connected")

	if cfg.Backend == "docker" {
		cleanupStaleDockerContainers(ctx, db, logger)
	}

	w, err := internalrunner.NewWorker(db, runnerID, cfg, logger)
	if err != nil {
		return fmt.Errorf("create worker: %w", err)
	}
	defer w.Close()

	return w.Start(ctx)
}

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

func maskDatabaseURL(url string) string {
	if len(url) > 20 {
		return url[:11] + "***" + url[len(url)-20:]
	}
	return "***"
}
