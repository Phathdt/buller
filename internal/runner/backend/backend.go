package backend

import (
	"context"
	"fmt"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/backend/docker"
	"github.com/rs/zerolog"
)

// Backend executes workflow jobs in different environments
type Backend interface {
	// Execute runs a complete workflow job
	Execute(ctx context.Context, job *models.Job, workflow *models.Workflow) error

	// Name returns the backend identifier
	Name() string

	// Close cleans up backend resources
	Close() error
}

// NewBackend creates a backend by name. The Docker configuration carries the
// owning runner ID, which containers are labeled with for stale cleanup.
func NewBackend(backendType string, db *database.DB, dockerCfg docker.DockerConfig, logger zerolog.Logger) (Backend, error) {
	switch backendType {
	case "docker":
		return docker.NewDockerBackend(db, dockerCfg, logger)
	case "kubernetes":
		return nil, fmt.Errorf("kubernetes backend not yet implemented")
	default:
		return nil, fmt.Errorf("unknown backend type: %s", backendType)
	}
}

// DockerConfig builds the Docker backend configuration from the runner ID and
// the values loaded from the environment.
func DockerConfig(runnerID, image string, cpus float64, memoryGB, pidsLimit int64, networkMode string) docker.DockerConfig {
	return docker.DockerConfig{
		Image:       image,
		CPUs:        cpus,
		MemoryGB:    memoryGB,
		PidsLimit:   pidsLimit,
		NetworkMode: networkMode,
		RunnerID:    runnerID,
	}
}
