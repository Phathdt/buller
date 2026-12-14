package docker

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/client"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/masking"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/agent"
	"github.com/phathdt/buller/internal/runner/checkout"
	"github.com/phathdt/buller/internal/runner/publish"
	"github.com/phathdt/buller/internal/runner/steps"
	"github.com/phathdt/buller/internal/storage"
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

	// Check if this is an agent job (uses ./ext/claude-interact)
	if isAgentJob(workflow, job) {
		return b.executeAgentJob(ctx, job, workflow)
	}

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

	// Step 1c: Runner-side checkout — clone the repository into the workspace
	// before the container starts so the in-container checkout action can
	// fast-path out. The checkout PAT is never injected into the container env.
	//
	// Prefer the Edge Gateway token client when configured; fall back to the
	// static CheckoutToken for deployments without an Edge Gateway.
	checkoutToken := b.config.CheckoutToken
	if b.config.CheckoutClient != nil {
		fetched, err := b.config.CheckoutClient.FetchToken(ctx)
		if err != nil {
			b.logger.Warn().Err(err).Msg("checkout: failed to fetch token from edge gateway, falling back to static token")
		} else {
			checkoutToken = fetched
		}
	}
	if checkoutToken != "" {
		if inputs, found := checkout.StepFromWorkflow(workflow, job); found {
			destPath, err := checkout.SafeJoin(workspaceDir, inputs.Path)
			if err != nil {
				b.logger.Warn().Err(err).Msg("checkout: unsafe path in workflow step, skipping runner-side clone")
			} else {
				cloneErr := checkout.Clone(ctx, checkout.CloneOptions{
					Repository: inputs.Repository,
					Ref:        inputs.Ref,
					DestPath:   destPath,
					Token:      checkoutToken,
				}, b.logger)
				if cloneErr != nil {
					b.logger.Warn().Err(cloneErr).Msg("runner-side checkout failed; in-container checkout action will retry")
				}
			}
		}
	}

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
	keepWorkspace := publish.WorkspaceKept(workflow, job)
	var containerID string
	defer func() {
		if containerID != "" {
			cleanup(b.client, containerID, networkID, workspaceDir, keepWorkspace, b.logger)
		} else {
			// If container wasn't created, still clean up network and workspace
			cleanupCtx := context.Background()
			if networkID != "" {
				removeJobNetwork(cleanupCtx, b.client, networkID, b.logger)
			}
			if !keepWorkspace {
				os.RemoveAll(workspaceDir)
			}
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
		maps.Copy(jobEnvVars, job.EnvVars)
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
		if slices.Contains(img.RepoTags, image) {
			imageExists = true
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

// isAgentJob checks if the workflow uses claude-interact extension
func isAgentJob(workflow *models.Workflow, job *models.Job) bool {
	// Find the correct job
	var selectedJob *models.WorkflowJob
	if job.JobName != nil && *job.JobName != "" {
		if wfJob, ok := workflow.Jobs[*job.JobName]; ok {
			selectedJob = &wfJob
		}
	}
	if selectedJob == nil {
		for _, wfJob := range workflow.Jobs {
			wfJobCopy := wfJob
			selectedJob = &wfJobCopy
			break
		}
	}

	if selectedJob == nil {
		return false
	}

	// Check if any step uses ./ext/claude-interact
	for _, step := range selectedJob.Steps {
		if step.Uses == "./ext/claude-interact" {
			return true
		}
	}

	return false
}

// executeAgentJob runs a job with agent service integration
func (b *DockerBackend) executeAgentJob(ctx context.Context, job *models.Job, workflow *models.Workflow) error {
	b.logger.Info().Int64("job_id", job.ID).Msg("executing agent job with claude-interact")

	// Create workspace directory
	workspaceDir := fmt.Sprintf("/tmp/buller/jobs/%d", job.ID)
	if err := os.MkdirAll(workspaceDir, 0755); err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}
	if !publish.WorkspaceKept(workflow, job) {
		defer os.RemoveAll(workspaceDir)
	}

	// Find an available port for agent service
	port := 8080 // TODO: Make this dynamic to avoid conflicts

	// Initialize S3 backend for artifacts (if configured)
	var s3Backend storage.ArtifactBackend
	if b.config.ArtifactConfig != nil {
		var err error
		s3Backend, err = storage.NewS3Backend(storage.S3Config{
			Bucket:    b.config.ArtifactConfig.Bucket,
			Region:    b.config.ArtifactConfig.S3Region,
			Endpoint:  b.config.ArtifactConfig.S3Endpoint,
			AccessKey: b.config.ArtifactConfig.AccessKeyID,
			SecretKey: b.config.ArtifactConfig.SecretAccessKey,
		}, b.logger)
		if err != nil {
			return fmt.Errorf("create S3 backend: %w", err)
		}
	}

	// Step 1: Create container lifecycle manager
	lifecycle := agent.NewContainerLifecycle(job.ID, workspaceDir, port, b.client, b.logger)

	// Step 2: Start container with agent service
	image := b.config.Image
	if err := lifecycle.Start(ctx, image, b.config.ExtDir); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	defer lifecycle.Stop(ctx)

	// Step 3: Create agent HTTP client
	agentClient := agent.NewAgentClient(
		fmt.Sprintf("http://localhost:%d", port),
		5*time.Minute, // Request timeout
		b.logger,
	)

	// Step 4: Wait for agent service to be ready
	if err := agentClient.WaitForReady(ctx, 60*time.Second); err != nil {
		return fmt.Errorf("agent service not ready: %w", err)
	}

	b.logger.Info().Msg("agent service is ready")

	// Step 4a: Update job with container info for message forwarding
	host := "localhost"
	portInt32 := int32(port)
	if err := b.db.Queries.UpdateJobContainerInfo(ctx, sqlc.UpdateJobContainerInfoParams{
		ID:            job.ID,
		ContainerHost: &host,
		ContainerPort: &portInt32,
	}); err != nil {
		b.logger.Warn().Err(err).Msg("failed to update job container info")
	} else {
		b.logger.Info().
			Int64("job_id", job.ID).
			Str("host", host).
			Int("port", port).
			Msg("job container info updated for message forwarding")
	}

	// Step 5: Create event handler for artifacts
	var eventHandler *agent.EventHandler
	if s3Backend != nil {
		retentionDays := 30
		if b.config.ArtifactConfig != nil {
			retentionDays = b.config.ArtifactConfig.RetentionDays
		}

		// Get workflow_run_id (handle nullable pointer)
		workflowRunID := int64(0)
		if job.WorkflowRunID != nil {
			workflowRunID = *job.WorkflowRunID
		}

		eventHandler = agent.NewEventHandler(
			b.db,
			s3Backend,
			job.ID,
			workflowRunID,
			workspaceDir,
			retentionDays,
			b.logger,
		)
	}

	// Step 6: Monitor container events in background
	events, errCh, err := lifecycle.Monitor(ctx)
	if err != nil {
		return fmt.Errorf("monitor container: %w", err)
	}

	// Process events in background
	go func() {
		for {
			select {
			case event, ok := <-events:
				if !ok {
					return
				}
				// Parse and handle event
				if eventHandler != nil {
					eventJSON := fmt.Sprintf(`{"type":"%s","path":"%s"}`, event.Type, event.Data["path"])
					if err := eventHandler.HandleEvent(ctx, eventJSON); err != nil {
						b.logger.Error().Err(err).Msg("failed to handle event")
					}
				}
			case err, ok := <-errCh:
				if ok && err != nil {
					b.logger.Error().Err(err).Msg("container monitoring error")
				}
				return
			}
		}
	}()

	// Step 7: Start idle monitor
	idleMonitor := agent.NewIdleMonitor(
		b.db,
		job.ID,
		15*time.Minute, // 15 minutes idle timeout
		lifecycle,
		b.logger,
	)
	go idleMonitor.Start(ctx)
	defer idleMonitor.Stop()

	// Step 8: Send initial message to agent (if provided in job)
	// For now, we'll just wait. In production, this would handle message queue
	b.logger.Info().Msg("agent job running, waiting for messages...")

	// TODO: Implement message queue handling
	// For now, just keep the container running until context is cancelled
	<-ctx.Done()

	b.logger.Info().Msg("agent job execution complete")
	return nil
}
