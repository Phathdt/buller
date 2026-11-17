package steps

import (
	"context"

	"github.com/phathdt/buller/internal/models"
)

// StepRunner executes individual workflow steps in a specific backend environment
type StepRunner interface {
	// RunStep executes a single step and streams logs
	RunStep(ctx context.Context, stepCtx *StepContext) (*StepResult, error)

	// Cleanup releases resources for the step
	// FIX Bug #3: Should use context.Background() instead of cancelled parent context
	Cleanup(ctx context.Context, stepCtx *StepContext) error
}

// StepContext holds the execution context for a single step
type StepContext struct {
	JobID    int64
	WorkDir  string
	StepName string
	Step     models.Step
	EnvVars  map[string]string
}

// StepResult contains the outcome of step execution
type StepResult struct {
	ExitCode int
	Error    error
}

// StepConfig holds configuration for step execution
type StepConfig struct {
	MaxLogBatchSize int
	FlushInterval   int // seconds
}

// DefaultStepConfig returns default step execution configuration
func DefaultStepConfig() *StepConfig {
	return &StepConfig{
		MaxLogBatchSize: 100,
		FlushInterval:   1,
	}
}
