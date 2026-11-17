package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// Executor handles job step execution
type Executor struct {
	db       *database.DB
	logger   zerolog.Logger
	logBatch []sqlc.CreateLogParams
	logMutex sync.Mutex
	logSeq   map[string]int
}

// NewExecutor creates a new executor
func NewExecutor(db *database.DB, logger zerolog.Logger) *Executor {
	return &Executor{
		db:       db,
		logger:   logger.With().Str("component", "executor").Logger(),
		logBatch: make([]sqlc.CreateLogParams, 0, 100),
		logSeq:   make(map[string]int),
	}
}

// Execute runs all workflow steps
func (e *Executor) Execute(ctx context.Context, job *models.Job, workflow *models.Workflow) error {
	// Create working directory
	workDir := filepath.Join("/tmp/work", fmt.Sprintf("%d", job.ID))
	if err := os.MkdirAll(workDir, 0755); err != nil {
		return fmt.Errorf("failed to create working directory: %w", err)
	}
	defer e.cleanup(workDir)

	e.logger.Info().Int64("job_id", job.ID).Str("work_dir", workDir).Msg("working directory created")

	// Execute first job (POC: only support single job workflows)
	for jobName, workflowJob := range workflow.Jobs {
		e.logger.Info().Int64("job_id", job.ID).Str("job", jobName).Int("steps", len(workflowJob.Steps)).Msg("executing job")

		for i, step := range workflowJob.Steps {
			stepName := step.Name
			if stepName == "" {
				stepName = fmt.Sprintf("step-%d", i+1)
			}

			e.logger.Info().Int64("job_id", job.ID).Str("step", stepName).Msg("executing step")

			if err := e.executeStep(ctx, job.ID, workDir, job.EnvVars, stepName, step); err != nil {
				// Flush remaining logs
				e.flushLogs(ctx)
				return fmt.Errorf("step %s failed: %w", stepName, err)
			}

			e.logger.Info().Int64("job_id", job.ID).Str("step", stepName).Msg("step completed")
		}

		// POC: only execute first job
		break
	}

	// Flush any remaining logs
	e.flushLogs(ctx)

	e.logger.Info().Int64("job_id", job.ID).Msg("job execution completed")
	return nil
}

// executeStep executes a single step
func (e *Executor) executeStep(ctx context.Context, jobID int64, workDir string, envVars map[string]string, stepName string, step models.Step) error {
	// Create command
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", step.Run)
	cmd.Dir = workDir

	// Set environment variables
	cmd.Env = os.Environ()
	for key, value := range envVars {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", key, value))
	}

	// Capture stdout and stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to create stderr pipe: %w", err)
	}

	// Start command
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	// Stream logs
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		e.streamLogs(ctx, jobID, stepName, stdout, "stdout")
	}()

	go func() {
		defer wg.Done()
		e.streamLogs(ctx, jobID, stepName, stderr, "stderr")
	}()

	// Wait for command to complete
	err = cmd.Wait()
	wg.Wait()

	// Flush logs after command completes
	e.flushLogs(ctx)

	if err != nil {
		return fmt.Errorf("command failed: %w", err)
	}

	return nil
}

// streamLogs reads from a pipe and batches logs
func (e *Executor) streamLogs(ctx context.Context, jobID int64, stepName string, reader io.Reader, stream string) {
	scanner := bufio.NewScanner(reader)
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for scanner.Scan() {
		line := scanner.Text()

		e.logMutex.Lock()
		seq := e.logSeq[stepName]
		e.logSeq[stepName]++

		e.logBatch = append(e.logBatch, sqlc.CreateLogParams{
			JobID:  jobID,
			Step:   stepName,
			Seq:    int32(seq),
			Line:   line,
			Stream: stream,
		})

		// Flush if batch is full
		if len(e.logBatch) >= 100 {
			e.flushLogsLocked(ctx)
		}
		e.logMutex.Unlock()

		// Periodic flush
		select {
		case <-ticker.C:
			e.flushLogs(ctx)
		default:
		}
	}
}

// flushLogs flushes batched logs to database
func (e *Executor) flushLogs(ctx context.Context) {
	e.logMutex.Lock()
	defer e.logMutex.Unlock()
	e.flushLogsLocked(ctx)
}

// flushLogsLocked flushes logs (must hold logMutex)
func (e *Executor) flushLogsLocked(ctx context.Context) {
	if len(e.logBatch) == 0 {
		return
	}

	// Insert logs using sqlc
	for _, logParam := range e.logBatch {
		if err := e.db.Queries.CreateLog(ctx, logParam); err != nil {
			e.logger.Error().Err(err).Msg("failed to insert log")
		}
	}

	e.logBatch = e.logBatch[:0]
}

// cleanup removes working directory
func (e *Executor) cleanup(workDir string) {
	if err := os.RemoveAll(workDir); err != nil {
		e.logger.Warn().Err(err).Str("work_dir", workDir).Msg("failed to cleanup working directory")
	}
}
