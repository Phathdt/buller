package edge

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/phathdt/buller/cmd/edge/server"
	"github.com/phathdt/buller/cmd/edge/telemetry"
	"github.com/phathdt/buller/internal/auth"
	"github.com/phathdt/buller/internal/config"
	"github.com/rs/zerolog"
)

// Run loads configuration, wires up the edge gateway server, and blocks until
// the server stops or ctx is cancelled.
func Run(ctx context.Context) error {
	zerolog.TimeFieldFormat = zerolog.TimeFormatUnix
	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()

	cfg := config.Load()
	if cfg.EdgeJWTSecret == "" {
		return fmt.Errorf("EDGE_JWT_SECRET is required")
	}

	logger.Info().Str("port", cfg.EdgePort).Msg("Starting Buller Edge Gateway")

	validator := auth.NewHMACValidator([]byte(cfg.EdgeJWTSecret))
	recorder := telemetry.NewInMemoryRecorder()
	srv := server.New(cfg, logger, validator, recorder)

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			logger.Error().Err(err).Msg("shutdown failed")
		}
	}()

	return srv.Start(cfg.EdgePort)
}
