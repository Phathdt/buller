package docker

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/steps"
	"github.com/rs/zerolog"
)

// DockerBackend executes jobs in Docker containers
type DockerBackend struct {
	client *client.Client
	db     *database.DB
	logger zerolog.Logger
	config DockerConfig
}

// NewDockerBackend creates a new Docker backend
func NewDockerBackend(db *database.DB, cfg DockerConfig, logger zerolog.Logger) (*DockerBackend, error) {
	logger.Info().Msg("initializing Docker backend")

	// Connect to Docker daemon via socket
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}

	// Verify Docker is accessible
	if _, err := cli.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to connect to Docker daemon: %w", err)
	}

	logger.Info().
		Str("image", cfg.Image).
		Float64("cpus", cfg.CPUs).
		Int64("memory_gb", cfg.MemoryGB).
		Int64("pids_limit", cfg.PidsLimit).
		Msg("Docker backend initialized")

	return &DockerBackend{
		client: cli,
		db:     db,
		logger: logger.With().Str("backend", "docker").Logger(),
		config: cfg,
	}, nil
}

// Execute runs a complete workflow job in a Docker container
func (b *DockerBackend) Execute(ctx context.Context, job *models.Job, workflow *models.Workflow) error {
	b.logger.Info().Int64("job_id", job.ID).Msg("executing job in Docker container")

	// Step 1: Create workspace directory on host
	workspaceDir := fmt.Sprintf("/tmp/buller/jobs/%d", job.ID)
	if err := os.MkdirAll(workspaceDir, 0755); err != nil {
		return fmt.Errorf("failed to create workspace directory: %w", err)
	}
	b.logger.Info().Int64("job_id", job.ID).Str("workspace", workspaceDir).Msg("workspace created")

	// Step 2: Create per-job bridge network
	networkID, err := createJobNetwork(ctx, b.client, job.ID, b.logger)
	if err != nil {
		os.RemoveAll(workspaceDir)
		return fmt.Errorf("failed to create job network: %w", err)
	}

	// Ensure cleanup happens even on error or timeout
	var containerID string
	defer func() {
		if containerID != "" {
			cleanup(b.client, containerID, networkID, workspaceDir, b.logger)
		} else {
			// If container wasn't created, still clean up network and workspace
			cleanupCtx := context.Background()
			removeJobNetwork(cleanupCtx, b.client, networkID, b.logger)
			os.RemoveAll(workspaceDir)
		}
	}()

	// Step 3: Pull image if not present
	if err := b.ensureImage(ctx); err != nil {
		return fmt.Errorf("failed to ensure image: %w", err)
	}

	// Step 4: Create container with resources, security, and labels
	containerName := fmt.Sprintf("buller-job-%d", job.ID)
	networkName := fmt.Sprintf("buller-job-%d", job.ID)
	labels := map[string]string{
		"buller.job.id":    fmt.Sprintf("%d", job.ID),
		"buller.managed":   "true",
		"buller.runner.id": b.config.RunnerID,
	}

	containerConfig := buildContainerConfig(b.config.Image, labels)
	hostConfig := buildHostConfig(workspaceDir, networkName, b.config)

	resp, err := b.client.ContainerCreate(
		ctx,
		containerConfig,
		hostConfig,
		nil,
		nil,
		containerName,
	)

	if err != nil {
		return fmt.Errorf("failed to create container: %w", err)
	}

	containerID = resp.ID
	b.logger.Info().Int64("job_id", job.ID).Str("container_id", shortID(containerID)).Msg("container created")

	// Step 5: Start container
	if err := b.client.ContainerStart(ctx, containerID, types.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("failed to start container: %w", err)
	}
	b.logger.Info().Int64("job_id", job.ID).Str("container_id", shortID(containerID)).Msg("container started")

	// Step 6: Execute workflow steps using shared executor
	logStreamer := steps.NewLogStreamer(b.db, b.logger, steps.DefaultStepConfig())
	stepRunner := NewDockerStepRunner(b.client, containerID, logStreamer, b.logger)
	executor := steps.NewExecutor(stepRunner, logStreamer, b.logger)

	// Parse job environment variables
	jobEnvVars := make(map[string]string)
	if job.EnvVars != nil {
		for k, v := range job.EnvVars {
			jobEnvVars[k] = v
		}
	}

	// Execute all steps
	if err := executor.ExecuteSteps(ctx, job.ID, "/workspace", jobEnvVars, workflow); err != nil {
		return fmt.Errorf("step execution failed: %w", err)
	}

	b.logger.Info().Int64("job_id", job.ID).Msg("job execution complete")
	return nil
}

// ensureImage pulls the container image if it doesn't exist locally
func (b *DockerBackend) ensureImage(ctx context.Context) error {
	images, err := b.client.ImageList(ctx, types.ImageListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list images: %w", err)
	}

	// Check if image exists
	imageExists := false
	for _, img := range images {
		for _, tag := range img.RepoTags {
			if tag == b.config.Image {
				imageExists = true
				break
			}
		}
		if imageExists {
			break
		}
	}

	if !imageExists {
		b.logger.Info().Str("image", b.config.Image).Msg("pulling container image")
		reader, err := b.client.ImagePull(ctx, b.config.Image, types.ImagePullOptions{})
		if err != nil {
			return fmt.Errorf("failed to pull image: %w", err)
		}
		defer reader.Close()

		// Consume the pull output (required for pull to complete)
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return fmt.Errorf("failed to read image pull output: %w", err)
		}

		b.logger.Info().Str("image", b.config.Image).Msg("image pulled successfully")
	}

	return nil
}

// Name returns the backend identifier
func (b *DockerBackend) Name() string {
	return "docker"
}

// shortID trims a container or network ID for log output
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// Close releases Docker client resources
func (b *DockerBackend) Close() error {
	b.logger.Info().Msg("closing Docker backend")
	if b.client != nil {
		return b.client.Close()
	}
	return nil
}
