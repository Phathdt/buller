package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/phathdt/buller/internal/api"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func main() {
	// Initialize structured logging
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout, TimeFormat: time.RFC3339})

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
	server := api.New(db, logger)

	// Start server in a goroutine
	go func() {
		if err := server.Start(cfg.Port); err != nil {
			logger.Fatal().Err(err).Msg("Server failed")
		}
	}()

	// Wait for interrupt signal to gracefully shutdown the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info().Msg("Received shutdown signal")

	// Graceful shutdown with 10 second timeout
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("Server shutdown error")
	}

	logger.Info().Msg("Control Plane stopped")
}
