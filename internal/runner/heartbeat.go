package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

// HeartbeatManager manages lease renewal for a job
type HeartbeatManager struct {
	pool     *pgxpool.Pool
	jobID    int64
	runnerID string
	interval time.Duration
	logger   zerolog.Logger
	stopCh   chan struct{}
	doneCh   chan error
}

// NewHeartbeatManager creates a new heartbeat manager
func NewHeartbeatManager(pool *pgxpool.Pool, jobID int64, runnerID string, logger zerolog.Logger) *HeartbeatManager {
	return &HeartbeatManager{
		pool:     pool,
		jobID:    jobID,
		runnerID: runnerID,
		interval: 30 * time.Second,
		logger:   logger.With().Int64("job_id", jobID).Str("component", "heartbeat").Logger(),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan error, 1),
	}
}

// Start begins the heartbeat loop in a goroutine
func (h *HeartbeatManager) Start(ctx context.Context) {
	go h.run(ctx)
}

// Stop gracefully stops the heartbeat loop
func (h *HeartbeatManager) Stop() error {
	close(h.stopCh)
	return <-h.doneCh
}

// run is the main heartbeat loop
func (h *HeartbeatManager) run(ctx context.Context) {
	ticker := time.NewTicker(h.interval)
	defer ticker.Stop()
	defer close(h.doneCh)

	h.logger.Info().Msg("heartbeat started")

	for {
		select {
		case <-ctx.Done():
			h.logger.Info().Msg("heartbeat stopped: context cancelled")
			h.doneCh <- ctx.Err()
			return
		case <-h.stopCh:
			h.logger.Info().Msg("heartbeat stopped: requested")
			h.doneCh <- nil
			return
		case <-ticker.C:
			if err := h.renew(ctx); err != nil {
				h.logger.Error().Err(err).Msg("heartbeat renewal failed")
				h.doneCh <- err
				return
			}
		}
	}
}

// renew updates the lease_until timestamp
func (h *HeartbeatManager) renew(ctx context.Context) error {
	query := `
		UPDATE jobs
		SET lease_until = now() + interval '90 seconds'
		WHERE id = $1 AND runner_id = $2 AND status = 'running'
	`

	result, err := h.pool.Exec(ctx, query, h.jobID, h.runnerID)
	if err != nil {
		return fmt.Errorf("failed to update lease: %w", err)
	}

	rowsAffected := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("lease renewal failed: job no longer owned by this runner (rows affected: 0)")
	}

	h.logger.Debug().Msg("lease renewed")
	return nil
}
