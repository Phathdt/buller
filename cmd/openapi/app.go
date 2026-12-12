package openapi

import (
	"context"
	"fmt"
	"os"

	"github.com/phathdt/buller/internal/api"
	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func Export(ctx context.Context, output string) error {
	logger := log.Output(zerolog.ConsoleWriter{Out: os.Stdout})
	cfg := config.Load()

	server, err := api.New(&database.DB{}, logger, cfg)
	if err != nil {
		return fmt.Errorf("create API server: %w", err)
	}

	if err := server.ExportOpenAPI(output); err != nil {
		return fmt.Errorf("export OpenAPI spec: %w", err)
	}

	fmt.Printf("OpenAPI spec written to %s\n", output)
	return nil
}
