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
	"github.com/phathdt/buller/internal/llm/gateway"
	"github.com/phathdt/buller/internal/llm/keys"
	"github.com/phathdt/buller/internal/llm/providers/anthropic"
	"github.com/phathdt/buller/internal/llm/providers"
	"github.com/phathdt/buller/internal/llm/router"
	"github.com/phathdt/buller/internal/llm/usage"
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

	// LLM Gateway wiring: router resolves model aliases, the key store resolves
	// provider API keys from the Edge Gateway's own environment, and the
	// Anthropic adapter translates OpenAI-compatible requests for /v1/messages.
	// cfg.AnthropicAPIKey is deliberately NOT forwarded into job containers.
	modelRouter := router.New()
	keyStore := keys.NewEnvKeyStore()
	anthropicAdapter := anthropic.New()
	if cfg.AnthropicBaseURL != "" {
		anthropicAdapter = anthropic.NewWithBaseURL(cfg.AnthropicBaseURL)
	}
	providerSet := map[string]providers.Provider{
		anthropicAdapter.Name(): anthropicAdapter,
	}
	usageRecorder := usage.NewInMemoryRecorder()
	llmGateway := gateway.New(modelRouter, keyStore, providerSet, usageRecorder, logger)

	srv := server.New(cfg, logger, validator, recorder, llmGateway)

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
