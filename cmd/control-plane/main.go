package main

import (
	"context"
	"fmt"
	"os"

	"github.com/phathdt/buller/internal/api"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/scheduler"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func main() {
	// Initialize structured logging
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout})

	// Check for openapi-export command
	if len(os.Args) > 1 && os.Args[1] == "openapi-export" {
		if err := exportOpenAPI(); err != nil {
			logger.Fatal().Err(err).Msg("Failed to export OpenAPI spec")
		}
		return
	}

	// Normal server startup
	logger.Info().Msg("Starting Buller Control Plane")

	// Load configuration
	cfg := config.Load()
	logger.Info().
		Str("port", cfg.Port).
		Msg("Configuration loaded")

	// Connect to database
	ctx := context.Background()
	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to connect to database")
	}
	defer db.Close()

	logger.Info().Msg("Database connected")

	// Create API server
	server, err := api.New(db, logger, cfg)
	if err != nil {
		logger.Fatal().Err(err).Msg("Failed to create API server")
	}

	// Start DAG scheduler
	sched := scheduler.NewScheduler(db, logger)
	sched.Start(ctx)
	defer sched.Stop()

	// Start server
	if err := server.Start(cfg.Port); err != nil {
		logger.Fatal().Err(err).Msg("Server failed")
	}
}

func exportOpenAPI() error {
	output := "openapi.yaml"
	if len(os.Args) > 2 {
		output = os.Args[2]
	}

	// Create temporary logger
	logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout})

	// Create minimal DB connection (not used for export)
	db := &database.DB{}

	// Load config for artifact storage initialization
	cfg := config.Load()

	// Create API server to register routes
	server, err := api.New(db, logger, cfg)
	if err != nil {
		return fmt.Errorf("create API server: %w", err)
	}

	// Export OpenAPI spec
	if err := server.ExportOpenAPI(output); err != nil {
		return fmt.Errorf("export OpenAPI spec: %w", err)
	}

	fmt.Printf("OpenAPI spec written to %s\n", output)
	return nil
}
