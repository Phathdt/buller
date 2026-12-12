package control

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

func Run(ctx context.Context) error {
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
}
