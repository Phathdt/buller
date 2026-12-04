package steps

import (
	"context"
	"fmt"

	"github.com/phathdt/buller/internal/expr"
	"github.com/rs/zerolog"
)

// CompositeActionStep expands a composite action into child steps and runs them
// in an isolated EvalContext that maps the step's with: inputs to inputs.*.
type CompositeActionStep struct {
	executor *Executor
	logger   zerolog.Logger
}

// NewCompositeActionStep creates a CompositeActionStep backed by the given executor.
func NewCompositeActionStep(executor *Executor, logger zerolog.Logger) *CompositeActionStep {
	return &CompositeActionStep{
		executor: executor,
		logger:   logger.With().Str("handler", "composite_action").Logger(),
	}
}

// Execute builds a child EvalContext, runs the action's steps via the executor,
// then collects the action's declared outputs by evaluating their Value
// expressions in the child context.
func (c *CompositeActionStep) Execute(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	if stepCtx.Action == nil {
		return nil, fmt.Errorf("step %q: composite action requires a resolved action.yml", stepCtx.StepName)
	}
	if stepCtx.Depth >= 1 {
		return nil, fmt.Errorf("step %q: composite actions cannot be nested (depth limit 1)", stepCtx.StepName)
	}

	action := stepCtx.Action
	parentEvalCtx := stepCtx.EvalCtx
	if parentEvalCtx == nil {
		parentEvalCtx = &expr.EvalContext{}
	}

	// Build child inputs: start with action defaults, then overlay with:.
	childInputs := make(map[string]interface{}, len(action.Inputs))
	for name, input := range action.Inputs {
		if input.Default != "" {
			childInputs[name] = input.Default
		}
	}
	for k, v := range stepCtx.Step.With {
		expanded, err := expr.Evaluate(v, parentEvalCtx)
		if err != nil {
			return nil, fmt.Errorf("step %q: expand with.%s: %w", stepCtx.StepName, k, err)
		}
		childInputs[k] = expanded
	}

	// Child EvalContext inherits env and github from parent; inputs are the
	// action's inputs mapped from the step's with:.
	childEvalCtx := &expr.EvalContext{
		Github:    parentEvalCtx.Github,
		Env:       parentEvalCtx.Env,
		Runner:    parentEvalCtx.Runner,
		Secrets:   parentEvalCtx.Secrets,
		Matrix:    parentEvalCtx.Matrix,
		Needs:     parentEvalCtx.Needs,
		JobStatus: parentEvalCtx.JobStatus,
		Inputs:    childInputs,
		Steps:     make(map[string]expr.StepResult),
	}

	c.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Int("child_steps", len(action.Runs.Steps)).
		Msg("expanding composite action")

	// Build child env: inherit parent env then inject INPUT_* from resolved inputs
	// so shell scripts inside the composite action can read $INPUT_<KEY>.
	childEnvVars := copyStringMap(stepCtx.EnvVars)
	if childEnvVars == nil {
		childEnvVars = make(map[string]string)
	}
	for k, v := range childInputs {
		if s, ok := v.(string); ok {
			childEnvVars["INPUT_"+toEnvKey(k)] = s
		}
	}

	// Run child steps. Depth is incremented so nested composites are rejected.
	childDepth := stepCtx.Depth + 1
	if err := c.executor.executeChildSteps(ctx, stepCtx.JobID, stepCtx.WorkDir, childEnvVars, action.Runs.Steps, childEvalCtx, childDepth); err != nil {
		return nil, fmt.Errorf("step %q: composite child steps: %w", stepCtx.StepName, err)
	}

	// Collect declared outputs by evaluating their Value expressions in the
	// child context (which now has steps.* populated from child execution).
	if stepCtx.Outputs == nil {
		stepCtx.Outputs = make(map[string]string)
	}
	for name, output := range action.Outputs {
		if output.Value == "" {
			continue
		}
		val, err := expr.Evaluate(output.Value, childEvalCtx)
		if err != nil {
			c.logger.Warn().
				Err(err).
				Str("step", stepCtx.StepName).
				Str("output", name).
				Msg("failed to evaluate composite output expression")
			continue
		}
		stepCtx.Outputs[name] = val
	}

	c.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Int("outputs", len(stepCtx.Outputs)).
		Msg("composite action complete")

	return &StepResult{ExitCode: 0}, nil
}
