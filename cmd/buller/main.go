package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/docker/docker/client"
	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/api"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/runner"
	"github.com/phathdt/buller/internal/runner/backend/docker"
	"github.com/phathdt/buller/internal/scheduler"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
)

func main() {
	app := &cli.Command{
		Name:    "buller",
		Usage:   "Buller CI/CD platform",
		Version: "0.1.0",
		Commands: []*cli.Command{
			controlCommand(),
			runnerCommand(),
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// controlCommand returns the control-plane subcommand.
func controlCommand() *cli.Command {
	return &cli.Command{
		Name:  "control",
		Usage: "Start the control plane (API server + scheduler)",
		Commands: []*cli.Command{
			{
				Name:  "openapi-export",
				Usage: "Export OpenAPI spec to a file",
				Arguments: []cli.Argument{
					&cli.StringArg{
						Name:        "output",
						Value:       "openapi.yaml",
						Destination: new(string),
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					output := "openapi.yaml"
					if cmd.Args().Len() > 0 {
						output = cmd.Args().First()
					}
					return exportOpenAPI(output)
				},
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
			logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout})

			logger.Info().Msg("Starting Buller Control Plane")

			cfg := config.Load()
			logger.Info().Str("port", cfg.Port).Msg("Configuration loaded")

			db, err := database.Connect(ctx, cfg.DatabaseURL)
			if err != nil {
				return fmt.Errorf("connect to database: %w", err)
			}
			defer db.Close()

			logger.Info().Msg("Database connected")

			server, err := api.New(db, logger, cfg)
			if err != nil {
				return fmt.Errorf("create API server: %w", err)
			}

			sched := scheduler.NewScheduler(db, logger)
			sched.Start(ctx)
			defer sched.Stop()

			return server.Start(cfg.Port)
		},
	}
}

// runnerCommand returns the runner subcommand.
func runnerCommand() *cli.Command {
	return &cli.Command{
		Name:  "runner",
		Usage: "Start a job runner",
		Action: func(ctx context.Context, cmd *cli.Command) error {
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

			w, err := runner.NewWorker(db, runnerID, cfg, logger)
			if err != nil {
				return fmt.Errorf("create worker: %w", err)
			}
			defer w.Close()

			return w.Start(ctx)
		},
	}
}

func exportOpenAPI(output string) error {
	logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout})
	db := &database.DB{}
	cfg := config.Load()

	server, err := api.New(db, logger, cfg)
	if err != nil {
		return fmt.Errorf("create API server: %w", err)
	}

	if err := server.ExportOpenAPI(output); err != nil {
		return fmt.Errorf("export OpenAPI spec: %w", err)
	}

	fmt.Printf("OpenAPI spec written to %s\n", output)
	return nil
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
