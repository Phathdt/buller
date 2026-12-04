package steps

import (
	"context"
	"fmt"

	"github.com/phathdt/buller/internal/expr"
	"github.com/rs/zerolog"
)

// RunStepHandler executes StepTypeRun steps by delegating to the backend StepRunner.
type RunStepHandler struct {
	runner     StepRunner
	logStreamer *LogStreamer
	logger     zerolog.Logger
}

// NewRunStepHandler creates a RunStepHandler backed by the given StepRunner.
func NewRunStepHandler(runner StepRunner, logStreamer *LogStreamer, logger zerolog.Logger) *RunStepHandler {
	return &RunStepHandler{
		runner:     runner,
		logStreamer: logStreamer,
		logger:     logger.With().Str("handler", "run").Logger(),
	}
}

// Execute expands expressions in step.Run and step.Env then delegates to the
// backend runner. The step's Run field is updated in place so the backend sees
// the already-expanded command.
func (h *RunStepHandler) Execute(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	if stepCtx.Step.Run == "" {
		return nil, fmt.Errorf("step %q has no run command", stepCtx.StepName)
	}

	evalCtx := stepCtx.EvalCtx
	if evalCtx == nil {
		evalCtx = &expr.EvalContext{}
	}

	// Expand ${{ }} in the run script.
	expanded, err := expr.Evaluate(stepCtx.Step.Run, evalCtx)
	if err != nil {
		return nil, fmt.Errorf("step %q: expand run: %w", stepCtx.StepName, err)
	}
	stepCtx.Step.Run = expanded

	// Expand ${{ }} in step-level env values and merge into EnvVars.
	if stepCtx.EnvVars == nil {
		stepCtx.EnvVars = make(map[string]string)
	}
	for k, v := range stepCtx.Step.Env {
		expanded, err := expr.Evaluate(v, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("step %q: expand env %s: %w", stepCtx.StepName, k, err)
		}
		stepCtx.EnvVars[k] = expanded
	}

	// Add INPUT_* from with: (GitHub Actions convention).
	for k, v := range stepCtx.Step.With {
		expanded, err := expr.Evaluate(v, evalCtx)
		if err != nil {
			return nil, fmt.Errorf("step %q: expand with %s: %w", stepCtx.StepName, k, err)
		}
		stepCtx.EnvVars["INPUT_"+toEnvKey(k)] = expanded
	}

	h.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Msg("executing run step")

	return h.runner.RunStep(ctx, stepCtx)
}

// toEnvKey converts an input name to the GitHub Actions INPUT_* convention:
// upper-case, spaces replaced with underscores.
func toEnvKey(name string) string {
	out := make([]byte, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' {
			out[i] = c - 32
		} else if c == ' ' || c == '-' {
			out[i] = '_'
		} else {
			out[i] = c
		}
	}
	return string(out)
}
