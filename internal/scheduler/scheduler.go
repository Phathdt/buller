package scheduler

import (
	"context"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/rs/zerolog"
)

const pollInterval = 2 * time.Second

// terminalStatuses are job statuses that count as done.
var terminalStatuses = map[string]bool{
	"success": true,
	"failure": true,
	"skipped": true,
}

// Scheduler drives the DAG execution loop for all active workflow runs.
type Scheduler struct {
	db     *database.DB
	logger zerolog.Logger
	stopCh chan struct{}
}

// NewScheduler creates a Scheduler but does not start it.
func NewScheduler(db *database.DB, logger zerolog.Logger) *Scheduler {
	return &Scheduler{
		db:     db,
		logger: logger.With().Str("component", "scheduler").Logger(),
		stopCh: make(chan struct{}),
	}
}

// Start launches the polling loop in a background goroutine.
func (s *Scheduler) Start(ctx context.Context) {
	go s.loop(ctx)
}

// Stop signals the polling loop to exit.
func (s *Scheduler) Stop() {
	close(s.stopCh)
}

func (s *Scheduler) loop(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	s.logger.Info().Msg("scheduler started")

	for {
		select {
		case <-ctx.Done():
			s.logger.Info().Msg("scheduler stopped (context cancelled)")
			return
		case <-s.stopCh:
			s.logger.Info().Msg("scheduler stopped")
			return
		case <-ticker.C:
			s.tick(ctx)
		}
	}
}

func (s *Scheduler) tick(ctx context.Context) {
	runs, err := s.db.Queries.GetActiveRuns(ctx)
	if err != nil {
		s.logger.Error().Err(err).Msg("failed to fetch active runs")
		return
	}

	for _, run := range runs {
		s.processRun(ctx, run)
	}
}

func (s *Scheduler) processRun(ctx context.Context, run sqlc.WorkflowRun) {
	runID := run.ID

	// Mark run as running if it is still pending.
	if run.Status == "pending" {
		if err := s.db.Queries.UpdateWorkflowRunStatus(ctx, sqlc.UpdateWorkflowRunStatusParams{
			ID:     runID,
			Status: "running",
		}); err != nil {
			s.logger.Error().Err(err).Int64("run_id", runID).Msg("failed to set run to running")
			return
		}
	}

	// Fetch all jobs for the run to build the status map.
	allJobs, err := s.db.Queries.ListJobsByRunID(ctx, &runID)
	if err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("failed to list jobs")
		return
	}

	// Build jobName → status map.
	statusMap := make(map[string]string, len(allJobs))
	for _, j := range allJobs {
		if j.JobName != nil {
			statusMap[*j.JobName] = j.Status
		}
	}

	// Resolve pending jobs.
	pendingJobs, err := s.db.Queries.GetPendingJobs(ctx, &runID)
	if err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("failed to get pending jobs")
		return
	}

	for _, job := range pendingJobs {
		transition := resolveJobTransition(job.Needs, statusMap)
		switch transition {
		case "queued":
			if err := s.db.Queries.SetJobQueued(ctx, job.ID); err != nil {
				s.logger.Error().Err(err).Int64("job_id", job.ID).Msg("failed to queue job")
			} else {
				jobName := ""
				if job.JobName != nil {
					jobName = *job.JobName
				}
				s.logger.Info().Int64("run_id", runID).Int64("job_id", job.ID).Str("job_name", jobName).Msg("job queued")
			}
		case "skipped":
			if err := s.db.Queries.SetJobSkipped(ctx, job.ID); err != nil {
				s.logger.Error().Err(err).Int64("job_id", job.ID).Msg("failed to skip job")
			} else {
				jobName := ""
				if job.JobName != nil {
					jobName = *job.JobName
				}
				s.logger.Info().Int64("run_id", runID).Int64("job_id", job.ID).Str("job_name", jobName).Msg("job skipped")
			}
		}
		// "wait": do nothing this tick.
	}

	// Re-fetch all jobs to check for run completion (pending jobs may have changed).
	allJobs, err = s.db.Queries.ListJobsByRunID(ctx, &runID)
	if err != nil {
		s.logger.Error().Err(err).Int64("run_id", runID).Msg("failed to re-list jobs for completion check")
		return
	}

	if isRunComplete(allJobs) {
		finalStatus := finalRunStatus(allJobs)
		if err := s.db.Queries.UpdateWorkflowRunStatus(ctx, sqlc.UpdateWorkflowRunStatusParams{
			ID:     runID,
			Status: finalStatus,
		}); err != nil {
			s.logger.Error().Err(err).Int64("run_id", runID).Msg("failed to update run status")
		} else {
			s.logger.Info().Int64("run_id", runID).Str("status", finalStatus).Msg("workflow run complete")
		}
	}
}

// resolveJobTransition decides what to do with a pending job given its needs
// and the current status of sibling jobs. It is a pure function so it is easily tested.
//
// Returns one of: "queued", "skipped", "wait".
func resolveJobTransition(needs []string, statusMap map[string]string) string {
	if len(needs) == 0 {
		return "queued"
	}

	for _, need := range needs {
		status, ok := statusMap[need]
		if !ok {
			// Dependency not found — treat as not yet started, keep waiting.
			return "wait"
		}
		switch status {
		case "failure", "skipped":
			return "skipped"
		case "success":
			// This need is satisfied; check the next.
		default:
			// pending, queued, running — not yet done.
			return "wait"
		}
	}

	return "queued"
}

// isRunComplete returns true when every job in the run has reached a terminal status.
func isRunComplete(jobs []sqlc.Job) bool {
	if len(jobs) == 0 {
		return false
	}
	for _, j := range jobs {
		if !terminalStatuses[j.Status] {
			return false
		}
	}
	return true
}

// finalRunStatus returns "success" if all jobs succeeded, otherwise "failure".
func finalRunStatus(jobs []sqlc.Job) string {
	for _, j := range jobs {
		if j.Status != "success" {
			return "failure"
		}
	}
	return "success"
}
