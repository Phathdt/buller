package runner

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/phathdt/buller/internal/config"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/runner/backend"
	"github.com/phathdt/buller/internal/runner/checkout"
	"github.com/phathdt/buller/internal/runner/publish"
	"github.com/phathdt/buller/internal/storage"
	"github.com/rs/zerolog"
)

const (
	notifyChannel     = "job_queue_channel"
	notifyTimeout     = 60 * time.Second
	pollInterval      = 5 * time.Second
	jobTimeout        = 6 * time.Hour
	leaseDuration     = 60 * time.Second
	maxBackoffDelay   = 1 * time.Hour
	heartbeatInterval = 10 * time.Second
)

// Worker represents a job runner worker
type Worker struct {
	db              *database.DB
	runnerID        string
	cfg             *config.Config
	backend         backend.Backend
	artifactStorage storage.ArtifactBackend
	tokenClient     *TokenClient
	logger          zerolog.Logger
	stopCh          chan struct{}
}

// NewWorker creates a new worker instance with the configured execution backend
func NewWorker(db *database.DB, runnerID string, cfg *config.Config, logger zerolog.Logger) (*Worker, error) {
	resolver := backend.NewResolver(backend.ResolverConfig{
		CacheDir:    cfg.ActionCacheDir,
		RegistryURL: cfg.ActionRegistryURL,
		Token:       cfg.ActionRegistryToken,
	}, logger)

	dockerCfg := backend.DockerConfig(
		runnerID,
		cfg.DockerImage,
		cfg.DockerCPUs,
		cfg.DockerMemoryGB,
		cfg.DockerPidsLimit,
		cfg.DockerNetworkMode,
		resolver,
		cfg.ExtDir,
	)

	// Add artifact configuration to DockerConfig
	dockerCfg = backend.WithArtifactConfig(
		dockerCfg,
		cfg.ArtifactBucket,
		cfg.ArtifactS3Region,
		cfg.ArtifactS3Endpoint,
		cfg.ArtifactAccessKeyID,
		cfg.ArtifactSecretAccessKey,
		cfg.ArtifactRetentionDays,
	)

	if cfg.CheckoutToken != "" {
		dockerCfg = backend.WithCheckoutToken(dockerCfg, cfg.CheckoutToken)
	}

	// When Edge Gateway URL and service token are both configured, fetch the
	// checkout PAT from the Edge at job runtime instead of reading it from the
	// runner's own environment. This takes precedence over CheckoutToken.
	if cfg.EdgeGatewayURL != "" && cfg.EdgeCPToken != "" {
		client := checkout.NewGitHubTokenClient(cfg.EdgeGatewayURL, cfg.EdgeCPToken)
		dockerCfg = backend.WithEdgeCheckoutClient(dockerCfg, client)
	}

	jobBackend, err := backend.NewBackend(cfg.Backend, db, dockerCfg, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create backend: %w", err)
	}

	// Initialize S3 backend for artifact cleanup
	s3Backend, err := storage.NewS3Backend(storage.S3Config{
		Bucket:    cfg.ArtifactBucket,
		Region:    cfg.ArtifactS3Region,
		Endpoint:  cfg.ArtifactS3Endpoint,
		AccessKey: cfg.ArtifactAccessKeyID,
		SecretKey: cfg.ArtifactSecretAccessKey,
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create S3 backend: %w", err)
	}

	return &Worker{
		db:              db,
		runnerID:        runnerID,
		cfg:             cfg,
		backend:         jobBackend,
		artifactStorage: s3Backend,
		tokenClient:     NewTokenClient(cfg.ControlPlaneURL, cfg.EdgeCPToken),
		logger:          logger.With().Str("runner_id", runnerID).Str("component", "worker").Logger(),
		stopCh:          make(chan struct{}),
	}, nil
}

// Close releases backend resources
func (w *Worker) Close() error {
	if w.backend != nil {
		return w.backend.Close()
	}
	return nil
}

// Start begins the worker main loop
func (w *Worker) Start(ctx context.Context) error {
	w.logger.Info().Msg("worker starting")

	// Register runner in database
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown"
	}

	if err := w.db.Queries.UpsertRunner(ctx, sqlc.UpsertRunnerParams{
		ID:       w.runnerID,
		Hostname: hostname,
	}); err != nil {
		w.logger.Warn().Err(err).Msg("failed to register runner")
	}

	// Start heartbeat goroutine
	heartbeatCtx, heartbeatCancel := context.WithCancel(ctx)
	defer heartbeatCancel()

	go w.heartbeatLoop(heartbeatCtx)

	// Start lease reaper goroutine
	go w.startLeaseReaper(heartbeatCtx)

	// Start artifact cleanup goroutine
	go w.startArtifactCleanup(heartbeatCtx)

	// Setup signal handling for graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	// Setup LISTEN connection
	listenConn, err := w.db.Pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire connection for LISTEN: %w", err)
	}
	defer listenConn.Release()

	_, err = listenConn.Exec(ctx, fmt.Sprintf("LISTEN %s", notifyChannel))
	if err != nil {
		return fmt.Errorf("failed to LISTEN on channel: %w", err)
	}
	w.logger.Info().Str("channel", notifyChannel).Msg("listening for job notifications")

	// Main loop
	for {
		select {
		case <-ctx.Done():
			w.logger.Info().Msg("worker stopped: context cancelled")
			return ctx.Err()
		case <-w.stopCh:
			w.logger.Info().Msg("worker stopped: requested")
			return nil
		case sig := <-sigCh:
			w.logger.Info().Str("signal", sig.String()).Msg("received shutdown signal")
			return nil
		default:
			// Try to claim and execute a job
			if err := w.claimAndExecute(ctx); err != nil {
				w.logger.Error().Err(err).Msg("job execution failed")
			}

			// Wait for notification or timeout
			waitCtx, cancel := context.WithTimeout(ctx, notifyTimeout)
			notification, err := listenConn.Conn().WaitForNotification(waitCtx)
			cancel()

			if err == nil && notification != nil {
				w.logger.Debug().Str("payload", notification.Payload).Msg("received notification")
				continue
			}

			// No notification, poll
			time.Sleep(pollInterval)
		}
	}
}

// heartbeatLoop sends periodic heartbeats to keep runner status updated
func (w *Worker) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "unknown"
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := w.db.Queries.UpsertRunner(ctx, sqlc.UpsertRunnerParams{
				ID:       w.runnerID,
				Hostname: hostname,
			}); err != nil {
				w.logger.Warn().Err(err).Msg("failed to send heartbeat")
			}
		}
	}
}

// startLeaseReaper periodically requeues jobs with expired leases
func (w *Worker) startLeaseReaper(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			jobs, err := w.db.Queries.RequeueExpiredJobs(ctx)
			if err != nil {
				w.logger.Warn().Err(err).Msg("lease reaper failed")
				continue
			}
			if len(jobs) > 0 {
				w.logger.Info().Int("count", len(jobs)).Msg("requeued expired jobs")
				for _, job := range jobs {
					w.logger.Debug().Int64("job_id", job.ID).Str("name", job.Name).Msg("requeued job")
				}
			}
		}
	}
}

// Stop gracefully stops the worker
func (w *Worker) Stop() {
	close(w.stopCh)
}

// claimAndExecute attempts to claim and execute a job
func (w *Worker) claimAndExecute(ctx context.Context) error {
	// Claim a job using sqlc
	sqlcJob, err := w.db.Queries.ClaimJob(ctx, sqlc.ClaimJobParams{
		RunnerID: &w.runnerID,
		Column2:  database.DurationToPgInterval(leaseDuration),
	})
	if err != nil {
		if err == sql.ErrNoRows {
			// No jobs available
			return nil
		}
		return fmt.Errorf("failed to claim job: %w", err)
	}

	// Convert to internal model
	job, err := database.ToInternalJob(sqlcJob)
	if err != nil {
		return fmt.Errorf("failed to convert job: %w", err)
	}

	w.logger.Info().Int64("job_id", job.ID).Str("name", job.Name).Msg("claimed job")

	// Execute job with timeout
	jobCtx, cancel := context.WithTimeout(ctx, time.Duration(job.TimeoutSeconds)*time.Second)
	defer cancel()

	// Start heartbeat
	heartbeatCtx, heartbeatCancel := context.WithCancel(jobCtx)
	defer heartbeatCancel()
	go w.startHeartbeat(heartbeatCtx, job.ID, job.Attempt)

	// Parse and execute workflow
	workflow, err := ParseWorkflow(job.WorkflowYAML)
	if err != nil {
		w.updateJobFailure(ctx, job.ID, fmt.Sprintf("failed to parse workflow: %v", err))
		return fmt.Errorf("failed to parse workflow: %w", err)
	}

	// Request an execution JWT from the Control Plane and inject Edge access
	// env into the container. Failures are non-fatal: the job still runs, it
	// just cannot reach the Edge Gateway. Provider API keys are never part of
	// the container env.
	var edgeToken string
	if w.tokenClient.Enabled() {
		edgeToken, err = w.tokenClient.IssueJobToken(jobCtx, job.ID)
		if err != nil {
			w.logger.Warn().Err(err).Int64("job_id", job.ID).Msg("edge token issuance skipped")
		}
	}
	job.EnvVars = BuildEdgeEnv(job.EnvVars, edgeToken, w.cfg.EdgeGatewayURL, AgentEnvOptions{
		Model:        w.cfg.AgentModel,
		BaseURL:      agentBaseURL(w.cfg.AgentBaseURL, w.cfg.EdgeGatewayURL),
		AuthScheme:   w.cfg.AgentAuthScheme,
		NPMRegistry:  w.cfg.EdgeGatewayURL + "/npm/",
		GoProxyURL:   w.cfg.EdgeGatewayURL + "/goproxy",
		GONoSumPaths: w.cfg.GOPrivateModules,
		GitProxyURL:  w.cfg.EdgeGatewayURL + "/git/",
	})

	if err := w.backend.Execute(jobCtx, job, workflow); err != nil {
		// Check if should retry
		if job.Attempt < job.MaxAttempts {
			w.logger.Warn().Int64("job_id", job.ID).Int("attempt", job.Attempt).Msg("job failed, will retry")
			// Requeue for retry
			if err := w.db.Queries.RequeueJob(ctx, job.ID); err != nil {
				w.logger.Error().Err(err).Int64("job_id", job.ID).Msg("failed to requeue job")
			}
		} else {
			w.updateJobFailure(ctx, job.ID, err.Error())
		}
		return fmt.Errorf("job execution failed: %w", err)
	}

	// Worker-side publish flow: collect changed files and push them via the
	// Edge Gateway MCP endpoint. This runs only when BULLER_PUSH_CHANGES=true
	// is set in the job or workflow env. The workspace directory is kept by the
	// backend for this purpose (WorkspaceKept returns true), and removed here
	// once publishing is done regardless of publish outcome.
	publishOpts := publish.OptionsFromJob(workflow, job)
	if publishOpts.Enabled {
		workspaceDir := fmt.Sprintf("/tmp/buller/jobs/%d", job.ID)
		defer os.RemoveAll(workspaceDir) // always clean up after publish attempt

		if edgeToken != "" && w.cfg.EdgeGatewayURL != "" {
			mcpClient := publish.NewMCPClient(w.cfg.EdgeGatewayURL, edgeToken)
			result := publish.Publish(jobCtx, workspaceDir, publishOpts, mcpClient, w.logger)
			w.logger.Info().
				Int("pushed_files", result.PushedFiles).
				Bool("pr_created", result.PRCreated).
				Strs("notes", result.Notes).
				Int64("job_id", job.ID).
				Msg("publish flow complete")
		} else {
			w.logger.Warn().Int64("job_id", job.ID).Msg("publish requested but edge token or gateway URL not available; skipping")
			os.RemoveAll(workspaceDir)
		}
	}

	// Mark job as successful
	w.updateJobSuccess(ctx, job.ID)
	w.logger.Info().Int64("job_id", job.ID).Msg("job completed successfully")

	return nil
}

// startHeartbeat sends periodic heartbeats to maintain job lease
func (w *Worker) startHeartbeat(ctx context.Context, jobID int64, attempt int) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	w.logger.Debug().Int64("job_id", jobID).Msg("heartbeat started")

	for {
		select {
		case <-ctx.Done():
			w.logger.Debug().Int64("job_id", jobID).Msg("heartbeat stopped")
			return
		case <-ticker.C:
			err := w.db.Queries.Heartbeat(ctx, sqlc.HeartbeatParams{
				ID:       jobID,
				Column2:  database.DurationToPgInterval(leaseDuration),
				RunnerID: &w.runnerID,
				Attempt:  int32(attempt),
			})
			if err != nil {
				w.logger.Warn().Err(err).Int64("job_id", jobID).Msg("heartbeat failed, job may have been stolen")
				return
			}
			w.logger.Debug().Int64("job_id", jobID).Msg("heartbeat sent")
		}
	}
}

// updateJobSuccess marks job as successful and increments runner stats
func (w *Worker) updateJobSuccess(ctx context.Context, jobID int64) {
	err := w.db.Queries.UpdateJobStatus(ctx, sqlc.UpdateJobStatusParams{
		ID:        jobID,
		Status:    "success",
		LastError: nil,
	})
	if err != nil {
		w.logger.Error().Err(err).Int64("job_id", jobID).Msg("failed to update job status to success")
		return
	}

	// Increment runner completed jobs counter
	if err := w.db.Queries.IncrementRunnerJobCompleted(ctx, w.runnerID); err != nil {
		w.logger.Warn().Err(err).Msg("failed to increment runner job completed counter")
	}
}

// updateJobFailure marks job as failed and increments runner stats
func (w *Worker) updateJobFailure(ctx context.Context, jobID int64, errorMsg string) {
	err := w.db.Queries.UpdateJobStatus(ctx, sqlc.UpdateJobStatusParams{
		ID:        jobID,
		Status:    "failure",
		LastError: &errorMsg,
	})
	if err != nil {
		w.logger.Error().Err(err).Int64("job_id", jobID).Msg("failed to update job status to failure")
		return
	}

	// Increment runner failed jobs counter
	if err := w.db.Queries.IncrementRunnerJobFailed(ctx, w.runnerID); err != nil {
		w.logger.Warn().Err(err).Msg("failed to increment runner job failed counter")
	}
}

// calculateBackoff calculates exponential backoff delay
func calculateBackoff(attempt int) time.Duration {
	delay := time.Duration(math.Pow(2, float64(attempt))) * time.Second
	return min(delay, maxBackoffDelay)
}

// startArtifactCleanup periodically deletes expired artifacts from S3 and database
func (w *Worker) startArtifactCleanup(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	w.logger.Info().Msg("artifact cleanup goroutine started")

	for {
		select {
		case <-ctx.Done():
			w.logger.Info().Msg("artifact cleanup goroutine stopping")
			return
		case <-ticker.C:
			w.cleanupExpiredArtifacts(ctx)
		}
	}
}

// cleanupExpiredArtifacts deletes artifacts past their retention period
func (w *Worker) cleanupExpiredArtifacts(ctx context.Context) {
	expired, err := w.db.Queries.DeleteExpiredArtifacts(ctx)
	if err != nil {
		w.logger.Error().Err(err).Msg("failed to query expired artifacts")
		return
	}

	if len(expired) == 0 {
		w.logger.Debug().Msg("no expired artifacts to clean up")
		return
	}

	w.logger.Info().Int("count", len(expired)).Msg("cleaning up expired artifacts")

	successCount := 0
	for _, artifact := range expired {
		if err := w.artifactStorage.Delete(ctx, artifact.S3Key); err != nil {
			w.logger.Error().
				Err(err).
				Int64("id", artifact.ID).
				Str("s3_key", artifact.S3Key).
				Msg("failed to delete artifact from S3")
			// DB row already deleted by query; S3 object becomes orphaned
			// Future: manual cleanup script or orphan detection
		} else {
			successCount++
			w.logger.Info().
				Int64("id", artifact.ID).
				Str("s3_key", artifact.S3Key).
				Msg("artifact deleted")
		}
	}

	w.logger.Info().
		Int("success", successCount).
		Int("failed", len(expired)-successCount).
		Msg("artifact cleanup complete")
}

