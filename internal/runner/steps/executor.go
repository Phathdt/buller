package steps

import (
	"context"
	"fmt"

	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// Executor handles sequential execution of workflow steps
type Executor struct {
	runner      StepRunner
	logStreamer *LogStreamer
	logger      zerolog.Logger
}

// NewExecutor creates a new step executor
func NewExecutor(runner StepRunner, logStreamer *LogStreamer, logger zerolog.Logger) *Executor {
	return &Executor{
		runner:      runner,
		logStreamer: logStreamer,
		logger:      logger.With().Str("component", "steps_executor").Logger(),
	}
}

// ExecuteSteps runs all steps in a workflow job sequentially
func (e *Executor) ExecuteSteps(ctx context.Context, jobID int64, workDir string, jobEnvVars map[string]string, workflow *models.Workflow) error {
	// Start periodic log flusher
	e.logStreamer.StartFlusher(ctx)
	defer e.logStreamer.Stop()
	defer e.logStreamer.Flush(ctx)

	// Execute first job (POC: only support single job workflows)
	for jobName, workflowJob := range workflow.Jobs {
		e.logger.Info().Int64("job_id", jobID).Str("job", jobName).Int("steps", len(workflowJob.Steps)).Msg("executing job")

		for i, step := range workflowJob.Steps {
			// Generate step name
			stepName := step.Name
			if stepName == "" {
				stepName = fmt.Sprintf("step-%d", i+1)
			}

			e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Msg("executing step")

			// Merge environment variables (job env takes precedence)
			envVars := make(map[string]string)
			for k, v := range jobEnvVars {
				envVars[k] = v
			}

			// Create step context
			stepCtx := &StepContext{
				JobID:    jobID,
				WorkDir:  workDir,
				StepName: stepName,
				Step:     step,
				EnvVars:  envVars,
			}

			// Execute step using the backend-specific runner
			result, err := e.runner.RunStep(ctx, stepCtx)
			if err != nil {
				// Flush remaining logs before returning error
				e.logStreamer.Flush(ctx)
				return fmt.Errorf("step %s failed: %w", stepName, err)
			}

			// Check exit code
			if result.ExitCode != 0 {
				e.logStreamer.Flush(ctx)
				return fmt.Errorf("step %s failed with exit code %d", stepName, result.ExitCode)
			}

			e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Msg("step completed")
		}

		// POC: only execute first job
		break
	}

	e.logger.Info().Int64("job_id", jobID).Msg("all steps executed successfully")
	return nil
}

// Cleanup releases resources for all steps
// FIX Bug #3: Uses context.Background() to avoid using cancelled parent context
func (e *Executor) Cleanup(stepCtx *StepContext) error {
	return e.runner.Cleanup(context.Background(), stepCtx)
}
