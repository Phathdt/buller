package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/phathdt/buller/internal/action"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/backend/docker"
	"github.com/phathdt/buller/internal/runner/checkout"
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

// ResolverConfig holds configuration for the action resolver.
type ResolverConfig struct {
	CacheDir    string // default: ~/.cache/buller/actions
	RegistryURL string // default: https://github.com
	Token       string // optional bearer token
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

// DockerConfig builds the Docker backend configuration from individual fields.
// Pass a non-nil resolver to enable uses: steps (remote/local/docker actions).
// Pass a non-empty extDir to make built-in extensions (./ext/*) resolvable.
func DockerConfig(runnerID, image string, cpus float64, memoryGB, pidsLimit int64, networkMode string, resolver *action.Resolver, extDir string) docker.DockerConfig {
	return docker.DockerConfig{
		Image:       image,
		CPUs:        cpus,
		MemoryGB:    memoryGB,
		PidsLimit:   pidsLimit,
		NetworkMode: networkMode,
		RunnerID:    runnerID,
		Resolver:    resolver,
		ExtDir:      extDir,
		// ArtifactConfig is set separately via WithArtifactConfig helper
		ArtifactConfig: nil,
	}
}

// WithArtifactConfig adds artifact storage configuration to a DockerConfig
func WithArtifactConfig(cfg docker.DockerConfig, bucket, region, endpoint, accessKey, secretKey string, retentionDays int) docker.DockerConfig {
	cfg.ArtifactConfig = &docker.ArtifactConfig{
		Bucket:          bucket,
		S3Region:        region,
		S3Endpoint:      endpoint,
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		RetentionDays:   retentionDays,
	}
	return cfg
}

// WithCheckoutToken adds the runner-side checkout PAT to a DockerConfig.
// The token is used by the Docker backend to pre-clone the job repository
// before the container starts. It is never injected into the container env.
func WithCheckoutToken(cfg docker.DockerConfig, token string) docker.DockerConfig {
	cfg.CheckoutToken = token
	return cfg
}

// WithEdgeCheckoutClient attaches a GitHubTokenClient to a DockerConfig so the
// Docker backend fetches the checkout PAT from the Edge Gateway at job runtime
// rather than reading a static token from the runner environment.
func WithEdgeCheckoutClient(cfg docker.DockerConfig, client *checkout.GitHubTokenClient) docker.DockerConfig {
	cfg.CheckoutClient = client
	return cfg
}

// NewResolver constructs an action.Resolver from the given config and logger.
// If cfg.CacheDir is empty it defaults to ~/.cache/buller/actions.
func NewResolver(cfg ResolverConfig, logger zerolog.Logger) *action.Resolver {
	cacheDir := cfg.CacheDir
	if cacheDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "/tmp"
		}
		cacheDir = filepath.Join(home, ".cache", "buller", "actions")
	}
	return action.NewResolver(action.RegistryConfig{
		BaseURL: cfg.RegistryURL,
		Token:   cfg.Token,
	}, cacheDir, logger)
}
