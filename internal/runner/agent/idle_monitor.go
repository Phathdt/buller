package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/rs/zerolog"
)

// IdleMonitor tracks job inactivity and suspends container after timeout
type IdleMonitor struct {
	db            *database.DB
	jobID         int64
	idleTimeout   time.Duration
	checkInterval time.Duration
	lifecycle     *ContainerLifecycle
	logger        zerolog.Logger
	stopCh        chan struct{}
}

// NewIdleMonitor creates a new idle monitor
func NewIdleMonitor(
	db *database.DB,
	jobID int64,
	idleTimeout time.Duration,
	lifecycle *ContainerLifecycle,
	logger zerolog.Logger,
) *IdleMonitor {
	return &IdleMonitor{
		db:            db,
		jobID:         jobID,
		idleTimeout:   idleTimeout,
		checkInterval: 1 * time.Minute, // Check every minute
		lifecycle:     lifecycle,
		logger:        logger.With().Int64("job_id", jobID).Str("component", "idle_monitor").Logger(),
		stopCh:        make(chan struct{}),
	}
}

// Start begins monitoring for idle timeout in a background goroutine
func (m *IdleMonitor) Start(ctx context.Context) {
	m.logger.Info().
		Dur("idle_timeout", m.idleTimeout).
		Dur("check_interval", m.checkInterval).
		Msg("idle monitor started")

	ticker := time.NewTicker(m.checkInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.logger.Info().Msg("idle monitor stopped: context cancelled")
			return
		case <-m.stopCh:
			m.logger.Info().Msg("idle monitor stopped: requested")
			return
		case <-ticker.C:
			if err := m.checkIdle(ctx); err != nil {
				m.logger.Error().Err(err).Msg("idle check failed")
			}
		}
	}
}

// Stop stops the idle monitor
func (m *IdleMonitor) Stop() {
	close(m.stopCh)
}

// checkIdle checks if job is idle and suspends if necessary
func (m *IdleMonitor) checkIdle(ctx context.Context) error {
	// Get job info
	job, err := m.db.Queries.GetJob(ctx, m.jobID)
	if err != nil {
		return fmt.Errorf("get job: %w", err)
	}

	// Only check running jobs
	if job.Status != "running" {
		return nil
	}

	// Check if last_activity_at is set
	if !job.LastActivityAt.Valid {
		// No activity recorded yet, skip
		return nil
	}

	// Calculate idle duration
	lastActivity := job.LastActivityAt.Time
	idleDuration := time.Since(lastActivity)

	m.logger.Debug().
		Time("last_activity", lastActivity).
		Dur("idle_duration", idleDuration).
		Dur("threshold", m.idleTimeout).
		Msg("checking idle status")

	// Check if exceeded timeout
	if idleDuration > m.idleTimeout {
		m.logger.Info().
			Dur("idle_duration", idleDuration).
			Msg("job idle timeout exceeded, suspending")

		if err := m.suspend(ctx); err != nil {
			return fmt.Errorf("suspend job: %w", err)
		}
	}

	return nil
}

// suspend stops the container and marks job as suspended
func (m *IdleMonitor) suspend(ctx context.Context) error {
	// Stop container
	if err := m.lifecycle.Stop(ctx); err != nil {
		m.logger.Error().Err(err).Msg("failed to stop container during suspend")
		// Continue anyway to update status
	}

	// Update job status to suspended
	if err := m.db.Queries.UpdateJobStatus(ctx, sqlc.UpdateJobStatusParams{
		ID:        m.jobID,
		Status:    "suspended",
		LastError: nil,
	}); err != nil {
		return fmt.Errorf("update job status: %w", err)
	}

	m.logger.Info().Msg("job suspended due to inactivity")
	return nil
}

// UpdateActivity updates the last_activity_at timestamp for the job
func (m *IdleMonitor) UpdateActivity(ctx context.Context) error {
	if err := m.db.Queries.UpdateJobActivity(ctx, m.jobID); err != nil {
		return fmt.Errorf("update job activity: %w", err)
	}

	m.logger.Debug().Msg("updated job activity timestamp")
	return nil
}
