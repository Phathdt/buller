package steps

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/phathdt/buller/internal/action"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/expr"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// githubOutputFilename is the filename inside the workspace used for $GITHUB_OUTPUT.
// The workspace is bind-mounted into the container, so the host and container
// see the same file — no extra mount is required.
const githubOutputFilename = ".github-output"

// githubEnvFilename is the filename inside the workspace used for $GITHUB_ENV.
// Steps append KEY=VALUE lines to this file; after each run step the executor
// reads it and merges the values into jobEnvVars for all subsequent steps.
const githubEnvFilename = ".github-env"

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
// (backward compat for single-job workflows). secrets populates
// ${{ secrets.KEY }} expressions; pass nil when no secrets are needed.
func (e *Executor) ExecuteSteps(ctx context.Context, jobID int64, workDir string, jobEnvVars map[string]string, secrets map[string]string, workflow *models.Workflow, jobName string) error {
	// Register secrets with redactor BEFORE starting flusher to prevent race condition
	// where fast-failing steps could log before secrets are registered
	if e.logStreamer != nil && e.logStreamer.redactor != nil && secrets != nil {
		if err := e.logStreamer.redactor.AddSecrets(secrets); err != nil {
			e.logger.Warn().Err(err).Msg("failed to register secrets for masking")
			// Continue execution - masking failure should not block job
		}
	}

	// Start periodic log flusher after secrets are registered
	e.logStreamer.StartFlusher(ctx)
	defer e.logStreamer.Stop()
	defer e.logStreamer.Flush(ctx)

	// Build a fresh EvalContext for this job. Env starts as a non-nil map so
	// $GITHUB_ENV merges can write into it directly.
	jobEnv := jobEnvVars
	if jobEnv == nil {
		jobEnv = make(map[string]string)
	}
	evalCtx := &expr.EvalContext{
		Steps:     make(map[string]expr.StepResult),
		Env:       copyStringMap(jobEnv),
		Secrets:   secrets,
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
	if err := e.executeChildSteps(ctx, jobID, workDir, jobEnv, selectedJob.Steps, evalCtx, 0); err != nil {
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
	// $GITHUB_ENV writes merge into jobEnvVars in place; the map must be
	// non-nil for those merges to succeed. Composite actions call this
	// recursively, so normalise here rather than at every call site.
	if jobEnvVars == nil {
		jobEnvVars = make(map[string]string)
	}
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
		if envVars == nil {
			envVars = make(map[string]string)
		}
		for k, v := range step.Env {
			envVars[k] = v
		}

		// Inject GitHub context env vars (lowest priority — only set if absent).
		e.injectGitHubEnvVars(envVars, workDir, jobEnvVars)

		// Reset $GITHUB_OUTPUT before each step so outputs from previous steps
		// do not bleed through (run steps only; composite steps manage their own
		// child resets recursively).
		if step.Type() == models.StepTypeRun {
			e.resetGitHubOutputFile(workDir)
			e.resetGitHubEnvFile(workDir)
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

		// Collect any outputs the run script wrote to $GITHUB_OUTPUT.
		e.collectGitHubOutput(stepCtx)

		// Check for approval signal in step outputs
		if needsApproval, approvalErr := e.checkAndHandleApproval(ctx, jobID, stepCtx); needsApproval {
			if approvalErr != nil {
				return approvalErr
			}
			// Approval was handled successfully, continue to next step
			e.logger.Info().Int64("job_id", jobID).Str("step", stepName).Msg("job resumed after approval")
		}

		// Collect env vars written to $GITHUB_ENV and merge into jobEnvVars so
		// subsequent steps in this loop see them. Because jobEnvVars is a map,
		// writes are visible to the next iteration without extra plumbing.
		// Run steps only — the file is reset before each run step, so reading
		// it after a non-run step would just re-merge stale values.
		if step.Type() == models.StepTypeRun {
			e.collectGitHubEnv(workDir, jobEnvVars, evalCtx)
		}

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

// injectGitHubEnvVars sets GitHub-style context env vars (GITHUB_WORKSPACE,
// GITHUB_OUTPUT, GITHUB_REPOSITORY, GITHUB_SHA, GITHUB_REF) at lowest
// priority: a value already present in the step env (job env / step env) is
// never overridden.
func (e *Executor) injectGitHubEnvVars(envVars map[string]string, workDir string, jobEnvVars map[string]string) {
	outputPath := filepath.Join(workDir, githubOutputFilename)
	envPath := filepath.Join(workDir, githubEnvFilename)
	defaults := map[string]string{
		"GITHUB_WORKSPACE": workDir,
		"GITHUB_OUTPUT":    outputPath,
		"GITHUB_ENV":       envPath,
	}
	// Add optional vars from job env if present (nil-safe).
	if jobEnvVars != nil {
		if repo := jobEnvVars["GITHUB_REPOSITORY"]; repo != "" {
			defaults["GITHUB_REPOSITORY"] = repo
		}
		if sha := jobEnvVars["GITHUB_SHA"]; sha != "" {
			defaults["GITHUB_SHA"] = sha
		}
		if ref := jobEnvVars["GITHUB_REF"]; ref != "" {
			defaults["GITHUB_REF"] = ref
		}
	}
	for k, v := range defaults {
		if _, exists := envVars[k]; !exists {
			envVars[k] = v
		}
	}
}

// githubOutputHostPath returns the host-side path of the $GITHUB_OUTPUT file
// for a given container workDir. workDir is the path visible inside the
// container (e.g. /workspace), which is bind-mounted from the host job dir.
// The file lives directly inside the workspace so it is shared through the
// existing bind mount.
func githubOutputHostPath(workDir string) string {
	return filepath.Join(workDir, githubOutputFilename)
}

// parseGitHubOutputFile reads a $GITHUB_OUTPUT file and parses `key=value`
// lines (single-line format only). Blank lines and lines starting with `#`
// are ignored. Lines without `=` are ignored. Returns nil when the file does
// not exist.
func parseGitHubOutputFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	outputs := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		outputs[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return outputs, nil
}

// collectGitHubOutput merges values written by the step into $GITHUB_OUTPUT
// into stepCtx.Outputs (file values win over programmatic outputs).
func (e *Executor) collectGitHubOutput(stepCtx *StepContext) {
	if stepCtx.Step.Type() != models.StepTypeRun {
		return
	}
	outputs, err := parseGitHubOutputFile(githubOutputHostPath(stepCtx.WorkDir))
	if err != nil {
		e.logger.Warn().Err(err).Str("step", stepCtx.StepName).Msg("failed to read $GITHUB_OUTPUT file")
		return
	}
	if len(outputs) == 0 {
		return
	}
	if stepCtx.Outputs == nil {
		stepCtx.Outputs = make(map[string]string, len(outputs))
	}
	for k, v := range outputs {
		stepCtx.Outputs[k] = v
	}
}

// resetGitHubOutputFile truncates the $GITHUB_OUTPUT file on the host so
// outputs from one step do not leak into the next. Missing file is fine (it
// will be created by the step itself). Truncation errors are logged, not
// fatal — a leftover file only merges stale values, it does not stop the job.
func (e *Executor) resetGitHubOutputFile(workDir string) {
	path := githubOutputHostPath(workDir)
	if err := os.WriteFile(path, nil, 0666); err != nil {
		e.logger.Warn().Err(err).Str("path", path).Msg("failed to reset $GITHUB_OUTPUT file")
	}
}

// resetGitHubEnvFile truncates the $GITHUB_ENV file on the host before each
// run step so env vars from one step do not bleed into the next step's file
// (the merged jobEnvVars map already carries them forward). Missing file is
// fine. Truncation errors are logged, not fatal.
func (e *Executor) resetGitHubEnvFile(workDir string) {
	path := filepath.Join(workDir, githubEnvFilename)
	if err := os.WriteFile(path, nil, 0666); err != nil {
		e.logger.Warn().Err(err).Str("path", path).Msg("failed to reset $GITHUB_ENV file")
	}
}

// collectGitHubEnv reads values written to $GITHUB_ENV by the last run step
// and merges them into jobEnvVars (affects subsequent steps in the same loop)
// and evalCtx.Env (affects ${{ env.KEY }} expressions in subsequent steps).
// Heredoc lines (KEY<<EOF) are silently skipped — single-line format only.
func (e *Executor) collectGitHubEnv(workDir string, jobEnvVars map[string]string, evalCtx *expr.EvalContext) {
	path := filepath.Join(workDir, githubEnvFilename)
	vars, err := parseGitHubEnvFile(path)
	if err != nil {
		e.logger.Warn().Err(err).Str("path", path).Msg("failed to read $GITHUB_ENV file")
		return
	}
	for k, v := range vars {
		jobEnvVars[k] = v
		if evalCtx != nil {
			if evalCtx.Env == nil {
				evalCtx.Env = make(map[string]string)
			}
			evalCtx.Env[k] = v
		}
	}
}

// parseGitHubEnvFile reads a $GITHUB_ENV file and parses KEY=VALUE lines.
// Blank lines, lines starting with '#', lines without '=', and heredoc lines
// (KEY<<) are skipped. Returns nil when the file does not exist.
func parseGitHubEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	vars := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Skip heredoc lines (KEY<<DELIMITER) — not supported.
		if strings.Contains(line, "<<") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		vars[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return vars, nil
}

// persistStepOutputs writes step outputs to the database via the log streamer's DB handle.
func (e *Executor) persistStepOutputs(ctx context.Context, jobID int64, stepID string, outputs map[string]string) {
	db := e.logStreamer.DB()
	if db == nil {
		return
	}

	// Mask secrets in output values before persisting
	maskedOutputs := outputs
	if e.logStreamer != nil && e.logStreamer.redactor != nil && e.logStreamer.redactor.HasSecrets() {
		maskedOutputs = make(map[string]string, len(outputs))
		for key, value := range outputs {
			maskedOutputs[key] = e.logStreamer.redactor.Mask(value)
		}
	}

	for k, v := range maskedOutputs {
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

// checkAndHandleApproval checks if the step output contains an approval signal.
// If approval is required, it updates the job status and waits for approval via polling.
// Returns (needsApproval, error).
func (e *Executor) checkAndHandleApproval(ctx context.Context, jobID int64, stepCtx *StepContext) (bool, error) {
	// Check if APPROVAL_REQUIRED is set in step outputs
	approvalRequired := stepCtx.Outputs["APPROVAL_REQUIRED"]
	if approvalRequired != "true" {
		return false, nil
	}

	e.logger.Info().Int64("job_id", jobID).Str("step", stepCtx.StepName).Msg("approval required, waiting for approval")

	// Get DB from log streamer
	db := e.logStreamer.DB()
	if db == nil {
		return true, fmt.Errorf("cannot handle approval: database not available")
	}

	// Update job status to waiting_approval
	approvalReq := true
	if err := db.Queries.UpdateJobApprovalStatus(ctx, sqlc.UpdateJobApprovalStatusParams{
		ID:               jobID,
		Status:           "waiting_approval",
		ApprovalRequired: &approvalReq,
	}); err != nil {
		return true, fmt.Errorf("failed to update job approval status: %w", err)
	}

	e.logger.Info().Int64("job_id", jobID).Msg("job status updated to waiting_approval")

	// Wait for approval via polling (simple implementation)
	// In production, you might want to use PostgreSQL LISTEN/NOTIFY
	return true, e.waitForApproval(ctx, jobID, db)
}

// waitForApproval polls the database for approval status changes.
// Blocks until job is approved (status = success) or rejected (status = failure).
func (e *Executor) waitForApproval(ctx context.Context, jobID int64, db *database.DB) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	// Get timeout from outputs if specified (default 1 hour)
	timeoutDuration := 1 * time.Hour
	deadline := time.Now().Add(timeoutDuration)

	e.logger.Info().Int64("job_id", jobID).Msg("waiting for approval (polling every 5 seconds)")

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			// Check job status
			job, err := db.Queries.GetJob(ctx, jobID)
			if err != nil {
				e.logger.Error().Err(err).Int64("job_id", jobID).Msg("failed to get job status during approval wait")
				continue
			}

			switch job.Status {
			case "success":
				// Approved - continue execution
				e.logger.Info().Int64("job_id", jobID).Msg("job approved, resuming execution")
				return nil
			case "failure":
				// Rejected - fail the job
				errorMsg := "job rejected"
				if job.LastError != nil {
					errorMsg = *job.LastError
				}
				return fmt.Errorf("job rejected: %s", errorMsg)
			case "waiting_approval":
				// Still waiting, check timeout
				if time.Now().After(deadline) {
					return fmt.Errorf("approval timeout exceeded")
				}
				// Continue polling
			default:
				// Unexpected status
				e.logger.Warn().Int64("job_id", jobID).Str("status", job.Status).Msg("unexpected job status during approval wait")
			}
		}
	}
}

