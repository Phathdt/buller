package docker

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/masking"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/steps"
	// "github.com/phathdt/buller/internal/storage" // TODO: uncomment when ArtifactCollector implemented
	"github.com/rs/zerolog"
)

// DockerBackend executes jobs in Docker containers
type DockerBackend struct {
	client *client.Client
	db     *database.DB
	logger zerolog.Logger
	config DockerConfig
	// artifactCollector *ArtifactCollector // TODO: implement ArtifactCollector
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

	// Initialize artifact collector with S3 backend
	// TODO: implement ArtifactCollector
	/*
	var artifactCollector *ArtifactCollector
	if cfg.ArtifactConfig != nil {
		s3Backend, err := storage.NewS3Backend(storage.S3Config{
			Bucket:    cfg.ArtifactConfig.Bucket,
			Region:    cfg.ArtifactConfig.S3Region,
			Endpoint:  cfg.ArtifactConfig.S3Endpoint,
			AccessKey: cfg.ArtifactConfig.AccessKeyID,
			SecretKey: cfg.ArtifactConfig.SecretAccessKey,
		}, logger)
		if err != nil {
			return nil, fmt.Errorf("failed to create S3 backend: %w", err)
		}

		artifactCollector = NewArtifactCollector(s3Backend, db, logger, cfg.ArtifactConfig.RetentionDays)
		logger.Info().
			Str("bucket", cfg.ArtifactConfig.Bucket).
			Int("retention_days", cfg.ArtifactConfig.RetentionDays).
			Msg("artifact collector initialized")
	} else {
		logger.Warn().Msg("artifact collection disabled (no config provided)")
	}
	*/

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
		// artifactCollector: artifactCollector, // TODO: implement ArtifactCollector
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

	// Change ownership to UID 1000 for non-root container (Phase 4)
	if err := os.Chown(workspaceDir, 1000, 1000); err != nil {
		b.logger.Warn().Err(err).Msg("failed to chown workspace (may not have permission)")
	}

	b.logger.Info().Int64("job_id", job.ID).Str("workspace", workspaceDir).Msg("workspace created")

	// Step 1b: Symlink the built-in extensions dir into the workspace so that
	// local action refs like `uses: ./ext/checkout` are resolvable on the host
	// and their scripts execute at /workspace/ext inside the container.
	if b.config.ExtDir != "" {
		if err := mountExtDir(b.config.ExtDir, workspaceDir, b.logger); err != nil {
			b.logger.Warn().Err(err).Str("ext_dir", b.config.ExtDir).Msg("failed to mount ext dir into workspace (local actions may not resolve)")
		}
	}

	// Step 2: Create per-job bridge network (conditional based on NetworkMode)
	var networkID string
	if b.config.NetworkMode == "bridge" {
		netID, err := createJobNetwork(ctx, b.client, job.ID, b.logger)
		if err != nil {
			os.RemoveAll(workspaceDir)
			return fmt.Errorf("failed to create job network: %w", err)
		}
		networkID = netID
	} else {
		b.logger.Info().Msg("network isolation enabled (mode=none)")
	}

	// Ensure cleanup happens even on error or timeout
	var containerID string
	defer func() {
		if containerID != "" {
			cleanup(b.client, containerID, networkID, workspaceDir, b.logger)
		} else {
			// If container wasn't created, still clean up network and workspace
			cleanupCtx := context.Background()
			if networkID != "" {
				removeJobNetwork(cleanupCtx, b.client, networkID, b.logger)
			}
			os.RemoveAll(workspaceDir)
		}
	}()

	// Step 3: Determine image to use.
	// For multi-job workflows, look up the specific job by name. For single-job
	// workflows (backward compat: job_name is nil/empty), fall back to the first
	// job in the map.
	image := b.config.Image
	var selectedJob *models.WorkflowJob
	if job.JobName != nil && *job.JobName != "" {
		if wfJob, ok := workflow.Jobs[*job.JobName]; ok {
			selectedJob = &wfJob
		}
	}
	if selectedJob == nil {
		// Backward compat: single-job path or job name not found — use first entry.
		for _, wfJob := range workflow.Jobs {
			wfJobCopy := wfJob
			selectedJob = &wfJobCopy
			break
		}
	}
	if selectedJob != nil && selectedJob.Container != "" {
		image = selectedJob.Container
	}

	// Step 4: Pull image if not present
	if err := b.ensureImage(ctx, image); err != nil {
		return fmt.Errorf("failed to ensure image: %w", err)
	}

	// Step 5: Create container with resources, security, and labels
	containerName := fmt.Sprintf("buller-job-%d", job.ID)
	networkName := fmt.Sprintf("buller-job-%d", job.ID)
	labels := map[string]string{
		"buller.job.id":    fmt.Sprintf("%d", job.ID),
		"buller.managed":   "true",
		"buller.runner.id": b.config.RunnerID,
	}

	containerConfig := buildContainerConfig(image, labels)
	hostConfig := buildHostConfig(workspaceDir, b.config)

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

	// Connect to bridge network if NetworkMode is bridge
	if networkID != "" {
		if err := b.client.NetworkConnect(ctx, networkID, containerID, nil); err != nil {
			return fmt.Errorf("failed to connect container to network: %w", err)
		}
		b.logger.Info().Str("network", networkName).Msg("container connected to network")
	}

	// Step 6: Start container
	if err := b.client.ContainerStart(ctx, containerID, types.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("failed to start container: %w", err)
	}
	b.logger.Info().Int64("job_id", job.ID).Str("container_id", shortID(containerID)).Msg("container started")

	// Step 6a: Stage artifacts from previous jobs (download artifacts BEFORE steps execute)
	// TODO: implement ArtifactCollector
	/*
	if b.artifactCollector != nil {
		if err := b.artifactCollector.StageArtifacts(ctx, job.WorkflowRunID, workspaceDir); err != nil {
			// Log error but don't fail the job
			b.logger.Error().Err(err).Int64("job_id", job.ID).Msg("artifact staging failed")
		}
	}
	*/

	// Step 6b: Execute workflow steps using shared executor
	// Create redactor for secret masking
	redactor := masking.NewRedactor()

	logStreamer := steps.NewLogStreamer(b.db, b.logger, steps.DefaultStepConfig(), redactor)
	stepRunner := NewDockerStepRunner(b.client, containerID, logStreamer, b.logger)
	executor := steps.NewExecutorWithResolver(stepRunner, logStreamer, b.logger, b.config.Resolver)
	executor.SetDockerActionStep(steps.NewDockerActionStep(b.client, logStreamer, b.logger))

	// Parse job environment variables
	jobEnvVars := make(map[string]string)
	if job.EnvVars != nil {
		for k, v := range job.EnvVars {
			jobEnvVars[k] = v
		}
	}

	// Merge workflow-level job env (job.env: in YAML) — lower priority than job.EnvVars from DB.
	// Use the same selectedJob logic to pick the correct job's env.
	if selectedJob != nil {
		for k, v := range selectedJob.Env {
			if _, exists := jobEnvVars[k]; !exists {
				jobEnvVars[k] = v
			}
		}
	}

	// Execute all steps for the selected job
	jobName := ""
	if job.JobName != nil {
		jobName = *job.JobName
	}
	if err := executor.ExecuteSteps(ctx, job.ID, "/workspace", jobEnvVars, job.Secrets, workflow, jobName); err != nil {
		return fmt.Errorf("step execution failed: %w", err)
	}

	// Step 6c: Collect artifacts AFTER steps complete, BEFORE cleanup
	// TODO: implement ArtifactCollector
	/*
	if b.artifactCollector != nil {
		if err := b.artifactCollector.CollectArtifacts(ctx, job.ID, job.WorkflowRunID, workspaceDir); err != nil {
			// Log error but don't fail the job
			b.logger.Error().Err(err).Int64("job_id", job.ID).Msg("artifact collection failed")
		}
	}
	*/

	b.logger.Info().Int64("job_id", job.ID).Msg("job execution complete")
	return nil
}

// ensureImage pulls the container image if it doesn't exist locally
func (b *DockerBackend) ensureImage(ctx context.Context, image string) error {
	images, err := b.client.ImageList(ctx, types.ImageListOptions{})
	if err != nil {
		return fmt.Errorf("failed to list images: %w", err)
	}

	// Check if image exists
	imageExists := false
	for _, img := range images {
		for _, tag := range img.RepoTags {
			if tag == image {
				imageExists = true
				break
			}
		}
		if imageExists {
			break
		}
	}

	if !imageExists {
		b.logger.Info().Str("image", image).Msg("pulling container image")
		reader, err := b.client.ImagePull(ctx, image, types.ImagePullOptions{})
		if err != nil {
			return fmt.Errorf("failed to pull image: %w", err)
		}
		defer reader.Close()

		// Consume the pull output (required for pull to complete)
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return fmt.Errorf("failed to read image pull output: %w", err)
		}

		b.logger.Info().Str("image", image).Msg("image pulled successfully")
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

// mountExtDir symlinks the source ext directory into workspaceDir/ext so that
// local action refs like `uses: ./ext/checkout` are resolvable on the host
// and accessible inside the container at /workspace/ext (since workspaceDir
// is bind-mounted to /workspace).
func mountExtDir(extDirSrc, workspaceDir string, logger zerolog.Logger) error {
	if _, err := os.Stat(extDirSrc); os.IsNotExist(err) {
		return fmt.Errorf("ext dir does not exist: %s", extDirSrc)
	}

	extDirDest := fmt.Sprintf("%s/ext", workspaceDir)

	// Remove any existing ext dir/symlink
	if err := os.RemoveAll(extDirDest); err != nil {
		return fmt.Errorf("failed to remove existing ext dir: %w", err)
	}

	// Symlink workspaceDir/ext -> extDirSrc so the resolver and container both see it
	if err := os.Symlink(extDirSrc, extDirDest); err != nil {
		return fmt.Errorf("failed to symlink ext dir: %w", err)
	}

	logger.Debug().
		Str("src", extDirSrc).
		Str("dest", extDirDest).
		Msg("symlinked ext dir into workspace")

	return nil
}

// Close releases Docker client resources
func (b *DockerBackend) Close() error {
	b.logger.Info().Msg("closing Docker backend")
	if b.client != nil {
		return b.client.Close()
	}
	return nil
}
