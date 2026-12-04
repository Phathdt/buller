package steps

import (
	"context"
	"fmt"
	"strings"

	"github.com/phathdt/buller/internal/action"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/expr"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// Executor handles sequential execution of workflow steps.
type Executor struct {
	runner      StepRunner
	logStreamer  *LogStreamer
	logger      zerolog.Logger
	resolver    *action.Resolver

	// handlers — initialised lazily on first use via initHandlers
	runStep       *RunStepHandler
	dockerAction  *DockerActionStep
	jsAction      *JSActionStep
	compositeStep *CompositeActionStep

	// postQueue collects JS action post-steps to run after all main steps.
	postQueue []postStep
}

// NewExecutor creates a new step executor without an action resolver.
// Use NewExecutorWithResolver when uses: steps are present.
func NewExecutor(runner StepRunner, logStreamer *LogStreamer, logger zerolog.Logger) *Executor {
	return NewExecutorWithResolver(runner, logStreamer, logger, nil)
}

// NewExecutorWithResolver creates a new step executor with an optional action resolver.
func NewExecutorWithResolver(runner StepRunner, logStreamer *LogStreamer, logger zerolog.Logger, resolver *action.Resolver) *Executor {
	e := &Executor{
		runner:     runner,
		logStreamer: logStreamer,
		logger:     logger.With().Str("component", "steps_executor").Logger(),
		resolver:   resolver,
	}
	e.initHandlers()
	return e
}

// initHandlers wires the per-type step handlers. compositeStep is set after
// creation because it holds a back-reference to e.
func (e *Executor) initHandlers() {
	e.runStep = NewRunStepHandler(e.runner, e.logStreamer, e.logger)
	e.jsAction = NewJSActionStep(e.logStreamer, e.logger)
	// dockerAction requires a Docker client; it is set to nil here and
	// initialised on demand by the caller via SetDockerActionStep, or stays nil
	// if no docker actions are present (the dispatch will return a clear error).
	e.dockerAction = nil
	e.compositeStep = NewCompositeActionStep(e, e.logger)
}

// SetDockerActionStep wires a Docker action handler. Required before any
// docker:// or using: docker step runs.
func (e *Executor) SetDockerActionStep(d *DockerActionStep) {
	e.dockerAction = d
}

// ExecuteSteps runs all steps in a workflow job sequentially, then drains the
// post-step queue in reverse order. jobName selects which job in the workflow
// to execute; pass "" or a name that doesn't exist to fall back to the first job
// (backward compat for single-job workflows).
func (e *Executor) ExecuteSteps(ctx context.Context, jobID int64, workDir string, jobEnvVars map[string]string, workflow *models.Workflow, jobName string) error {
	// Start periodic log flusher.
	e.logStreamer.StartFlusher(ctx)
	defer e.logStreamer.Stop()
	defer e.logStreamer.Flush(ctx)

	// Build a fresh EvalContext for this job.
	evalCtx := &expr.EvalContext{
		Steps:     make(map[string]expr.StepResult),
		Env:       copyStringMap(jobEnvVars),
		JobStatus: "success",
		Github: map[string]interface{}{
			"workspace": workDir,
		},
		Runner: map[string]interface{}{
			"os":   "Linux",
			"arch": "X64",
		},
	}

	// Select the correct job by name; fall back to first entry for single-job workflows.
	var selectedName string
	var selectedJob *models.WorkflowJob
	if jobName != "" {
		if wfJob, ok := workflow.Jobs[jobName]; ok {
			selectedName = jobName
			selectedJob = &wfJob
		}
	}
	if selectedJob == nil {
		for name, wfJob := range workflow.Jobs {
			wfJobCopy := wfJob
			selectedName = name
			selectedJob = &wfJobCopy
			break
		}
	}
	if selectedJob == nil {
		return fmt.Errorf("no jobs found in workflow")
	}

	e.logger.Info().Int64("job_id", jobID).Str("job", selectedName).Int("steps", len(selectedJob.Steps)).Msg("executing job")
	if err := e.executeChildSteps(ctx, jobID, workDir, jobEnvVars, selectedJob.Steps, evalCtx, 0); err != nil {
		return err
	}

	// Drain post-queue in reverse order using a fresh context so a cancelled
	// job context does not skip post steps.
	e.drainPostQueue()

	e.logger.Info().Int64("job_id", jobID).Msg("all steps executed successfully")
	return nil
}

// executeChildSteps runs a slice of steps — used both by ExecuteSteps and by
// CompositeActionStep for child steps. depth controls composite nesting.
func (e *Executor) executeChildSteps(
	ctx context.Context,
	jobID int64,
	workDir string,
	jobEnvVars map[string]string,
	steps []models.Step,
	evalCtx *expr.EvalContext,
	depth int,
) error {
	for i, step := range steps {
		stepName := step.Name
		if stepName == "" {
			stepName = fmt.Sprintf("step-%d", i+1)
		}
		stepID := step.ID
		if stepID == "" {
			stepID = stepName
		}

		// Evaluate if: condition before dispatching.
		if step.If != "" {
			shouldRun, err := expr.EvaluateBool(step.If, evalCtx)
			if err != nil {
				e.logger.Warn().Err(err).Str("step", stepName).Str("if", step.If).Msg("if condition evaluation error — skipping step")
				shouldRun = false
			}
			if !shouldRun {
				e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Msg("step skipped (if condition false)")
				evalCtx.Steps[stepID] = expr.StepResult{
					Outputs:    map[string]string{},
					Conclusion: "skipped",
					Outcome:    "skipped",
				}
				continue
			}
		}

		e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Msg("executing step")

		// Merge env: job env then step env (step wins).
		envVars := copyStringMap(jobEnvVars)
		for k, v := range step.Env {
			envVars[k] = v
		}

		stepCtx := &StepContext{
			JobID:    jobID,
			WorkDir:  workDir,
			StepName: stepName,
			StepID:   stepID,
			Step:     step,
			EnvVars:  envVars,
			EvalCtx:  evalCtx,
			Depth:    depth,
		}

		result, err := e.dispatchStep(ctx, stepCtx)

		// Determine raw outcome.
		outcome := "success"
		if err != nil || (result != nil && result.ExitCode != 0) {
			outcome = "failure"
		}

		// conclusion = outcome unless continue-on-error absorbs failure.
		conclusion := outcome
		if outcome == "failure" {
			evalCtx.JobStatus = "failure"
			if step.ContinueOnError {
				conclusion = "success"
				e.logger.Warn().Int64("job_id", jobID).Str("step", stepName).Msg("step failed but continue-on-error is true")
			} else {
				e.logStreamer.Flush(ctx)
				if err != nil {
					return fmt.Errorf("step %s failed: %w", stepName, err)
				}
				return fmt.Errorf("step %s failed with exit code %d", stepName, result.ExitCode)
			}
		}

		// Record step result into EvalContext.
		evalCtx.Steps[stepID] = expr.StepResult{
			Outputs:    copyStringMap(stepCtx.Outputs),
			Conclusion: conclusion,
			Outcome:    outcome,
		}

		// Persist step outputs to DB (best-effort — do not fail the step).
		if len(stepCtx.Outputs) > 0 && e.logStreamer != nil {
			e.persistStepOutputs(ctx, jobID, stepID, stepCtx.Outputs)
		}

		e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Str("conclusion", conclusion).Msg("step completed")
	}
	return nil
}

// persistStepOutputs writes step outputs to the database via the log streamer's DB handle.
func (e *Executor) persistStepOutputs(ctx context.Context, jobID int64, stepID string, outputs map[string]string) {
	db := e.logStreamer.DB()
	if db == nil {
		return
	}
	for k, v := range outputs {
		if err := db.Queries.UpsertStepOutput(ctx, sqlc.UpsertStepOutputParams{
			JobID:  jobID,
			StepID: stepID,
			Key:    k,
			Value:  v,
		}); err != nil {
			e.logger.Warn().Err(err).Str("step", stepID).Str("key", k).Msg("failed to persist step output")
		}
	}
}

// dispatchStep classifies a step and routes it to the correct handler.
func (e *Executor) dispatchStep(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	switch stepCtx.Step.Type() {
	case models.StepTypeRun:
		return e.runStep.Execute(ctx, stepCtx)

	case models.StepTypeUsesDocker:
		// Direct docker:// reference — no action.yml needed.
		if e.dockerAction == nil {
			return nil, fmt.Errorf("step %q: docker action handler not configured", stepCtx.StepName)
		}
		return e.dockerAction.Execute(ctx, stepCtx)

	case models.StepTypeUsesLocal, models.StepTypeUsesRemote:
		return e.dispatchActionStep(ctx, stepCtx)

	default:
		return nil, fmt.Errorf("step %q: unknown step type", stepCtx.StepName)
	}
}

// dispatchActionStep resolves a local or remote action then dispatches by
// action.Runs.Using.
func (e *Executor) dispatchActionStep(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	if e.resolver == nil {
		return nil, fmt.Errorf("step %q: action resolver not configured (uses: steps require a resolver)", stepCtx.StepName)
	}

	ref, err := action.ParseActionRef(stepCtx.Step.Uses)
	if err != nil {
		return nil, fmt.Errorf("step %q: parse uses ref: %w", stepCtx.StepName, err)
	}

	actionDir, parsedAction, err := e.resolver.Resolve(ctx, ref, stepCtx.WorkDir)
	if err != nil {
		return nil, fmt.Errorf("step %q: resolve action: %w", stepCtx.StepName, err)
	}

	stepCtx.ActionDir = actionDir
	stepCtx.Action = parsedAction

	using := strings.ToLower(parsedAction.Runs.Using)

	switch using {
	case string(models.ActionRunsUsingComposite):
		return e.compositeStep.Execute(ctx, stepCtx)

	case string(models.ActionRunsUsingDocker):
		if e.dockerAction == nil {
			return nil, fmt.Errorf("step %q: docker action handler not configured", stepCtx.StepName)
		}
		return e.dockerAction.Execute(ctx, stepCtx)

	case string(models.ActionRunsUsingNode16),
		string(models.ActionRunsUsingNode20),
		string(models.ActionRunsUsingNode24):
		return e.jsAction.Execute(ctx, stepCtx, &e.postQueue)

	default:
		return nil, fmt.Errorf("step %q: unsupported action runtime %q", stepCtx.StepName, parsedAction.Runs.Using)
	}
}

// drainPostQueue runs registered post steps in reverse order using
// context.Background() so a cancelled job context does not skip them.
func (e *Executor) drainPostQueue() {
	postCtx := context.Background()
	for i := len(e.postQueue) - 1; i >= 0; i-- {
		ps := e.postQueue[i]
		e.logger.Info().Str("step", ps.stepCtx.StepName).Msg("running post step")
		if _, err := e.jsAction.RunPost(postCtx, ps); err != nil {
			e.logger.Error().Err(err).Str("step", ps.stepCtx.StepName).Msg("post step failed")
		}
	}
	e.postQueue = e.postQueue[:0]
}

// Cleanup releases resources for all steps.
func (e *Executor) Cleanup(stepCtx *StepContext) error {
	return e.runner.Cleanup(context.Background(), stepCtx)
}

// copyStringMap returns a shallow copy of m; nil input returns nil.
func copyStringMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
