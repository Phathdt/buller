package steps

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/phathdt/buller/internal/expr"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// JSActionStep executes JavaScript actions (using: node16/node20/node24).
type JSActionStep struct {
	logStreamer *LogStreamer
	logger     zerolog.Logger
}

// postStep records a deferred post-script to run after all main steps complete.
type postStep struct {
	stepCtx    *StepContext
	nodePath   string
	scriptPath string // absolute path to post script inside actionDir
	postIf     string
}

// NewJSActionStep creates a JSActionStep.
func NewJSActionStep(logStreamer *LogStreamer, logger zerolog.Logger) *JSActionStep {
	return &JSActionStep{
		logStreamer: logStreamer,
		logger:     logger.With().Str("handler", "js_action").Logger(),
	}
}

// Execute runs the action's pre (if applicable) then main script. Post
// registration is handled by the Executor via the returned postStep; callers
// must pass a non-nil postQueue pointer so it can be recorded.
func (j *JSActionStep) Execute(ctx context.Context, stepCtx *StepContext, postQueue *[]postStep) (*StepResult, error) {
	if stepCtx.Action == nil {
		return nil, fmt.Errorf("step %q: JS action requires a resolved action.yml", stepCtx.StepName)
	}
	action := stepCtx.Action
	if stepCtx.ActionDir == "" {
		return nil, fmt.Errorf("step %q: ActionDir is empty", stepCtx.StepName)
	}

	nodePath, err := resolveNode(action.Runs.Using)
	if err != nil {
		return nil, fmt.Errorf("step %q: %w", stepCtx.StepName, err)
	}

	env := buildJSEnv(stepCtx)

	// Run pre script if present and pre-if evaluates to true.
	if action.Runs.Pre != "" {
		preScript := filepath.Join(stepCtx.ActionDir, action.Runs.Pre)
		run, err := evalCondition(action.Runs.PreIf, stepCtx.EvalCtx)
		if err != nil {
			return nil, fmt.Errorf("step %q: pre-if: %w", stepCtx.StepName, err)
		}
		if run {
			result, err := j.runScript(ctx, stepCtx, nodePath, preScript, env)
			if err != nil {
				return nil, err
			}
			if result.ExitCode != 0 {
				return result, nil
			}
		}
	}

	// Run main script.
	mainScript := filepath.Join(stepCtx.ActionDir, action.Runs.Main)
	result, err := j.runScript(ctx, stepCtx, nodePath, mainScript, env)
	if err != nil {
		return nil, err
	}

	// Register post script if present.
	if action.Runs.Post != "" && postQueue != nil {
		postScript := filepath.Join(stepCtx.ActionDir, action.Runs.Post)
		*postQueue = append(*postQueue, postStep{
			stepCtx:    stepCtx,
			nodePath:   nodePath,
			scriptPath: postScript,
			postIf:     action.Runs.PostIf,
		})
	}

	return result, nil
}

// RunPost executes a registered post step.
func (j *JSActionStep) RunPost(ctx context.Context, ps postStep) (*StepResult, error) {
	run, err := evalCondition(ps.postIf, ps.stepCtx.EvalCtx)
	if err != nil {
		return nil, fmt.Errorf("step %q post-if: %w", ps.stepCtx.StepName, err)
	}
	if !run {
		j.logger.Info().Str("step", ps.stepCtx.StepName).Msg("skipping post step (post-if false)")
		return &StepResult{ExitCode: 0}, nil
	}
	env := buildJSEnv(ps.stepCtx)
	return j.runScript(ctx, ps.stepCtx, ps.nodePath, ps.scriptPath, env)
}

// runScript executes a node script and streams its output.
func (j *JSActionStep) runScript(ctx context.Context, stepCtx *StepContext, nodePath, scriptPath string, env []string) (*StepResult, error) {
	j.logger.Info().
		Int64("job_id", stepCtx.JobID).
		Str("step", stepCtx.StepName).
		Str("script", scriptPath).
		Msg("running JS script")

	cmd := exec.CommandContext(ctx, nodePath, scriptPath)
	cmd.Dir = stepCtx.ActionDir
	cmd.Env = env

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("step %q: stdout pipe: %w", stepCtx.StepName, err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("step %q: stderr pipe: %w", stepCtx.StepName, err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("step %q: start node: %w", stepCtx.StepName, err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		j.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stdoutPipe, "stdout")
	}()
	go func() {
		defer wg.Done()
		j.logStreamer.StreamLine(ctx, stepCtx.JobID, stepCtx.StepName, stderrPipe, "stderr")
	}()

	wg.Wait()
	if err := cmd.Wait(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return &StepResult{ExitCode: exitErr.ExitCode()}, nil
		}
		return nil, fmt.Errorf("step %q: node wait: %w", stepCtx.StepName, err)
	}

	return &StepResult{ExitCode: 0}, nil
}

// resolveNode finds the node binary for the given runtime (node16/node20/node24).
//
// Resolution order:
//  1. PROWFISH_NODE_PATH env var
//  2. RUNNER_TOOL_CACHE/node/{version}/x64/bin/node
//  3. System PATH
func resolveNode(using string) (string, error) {
	version := nodeVersion(using)

	// 1. Explicit override.
	if p := os.Getenv("PROWFISH_NODE_PATH"); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}

	// 2. Tool cache.
	if toolCache := os.Getenv("RUNNER_TOOL_CACHE"); toolCache != "" {
		candidate := filepath.Join(toolCache, "node", version, "x64", "bin", "node")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}

	// 3. System PATH.
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}

	return "", fmt.Errorf("node runtime not found for %s; set PROWFISH_NODE_PATH or install node in PATH", using)
}

// nodeVersion maps using: values to a version string used in RUNNER_TOOL_CACHE.
func nodeVersion(using string) string {
	switch using {
	case string(models.ActionRunsUsingNode16):
		return "16"
	case string(models.ActionRunsUsingNode20):
		return "20"
	case string(models.ActionRunsUsingNode24):
		return "24"
	default:
		return "20"
	}
}

// buildJSEnv constructs the process environment for a node script.
func buildJSEnv(stepCtx *StepContext) []string {
	evalCtx := stepCtx.EvalCtx
	if evalCtx == nil {
		evalCtx = &expr.EvalContext{}
	}

	seen := make(map[string]struct{})
	var env []string

	add := func(k, v string) {
		seen[k] = struct{}{}
		env = append(env, k+"="+v)
	}
	addOnce := func(k, v string) {
		if _, ok := seen[k]; !ok {
			add(k, v)
		}
	}

	// Inherit host OS environment so node can find its own modules.
	for _, kv := range os.Environ() {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) == 2 {
			addOnce(parts[0], parts[1])
		}
	}

	// Step-level env vars (overrides host).
	for k, v := range stepCtx.EnvVars {
		add(k, v)
	}

	// Step.Env (expanded, overrides everything above).
	for k, v := range stepCtx.Step.Env {
		expanded, _ := expr.Evaluate(v, evalCtx)
		add(k, expanded)
	}

	// INPUT_* from with:.
	for k, v := range stepCtx.Step.With {
		expanded, _ := expr.Evaluate(v, evalCtx)
		add("INPUT_"+toEnvKey(k), expanded)
	}

	// Standard GitHub Actions env vars.
	add("GITHUB_WORKSPACE", stepCtx.WorkDir)
	fileCommandsDir := filepath.Join(os.TempDir(), fmt.Sprintf("buller-fc-%d", stepCtx.JobID))
	add("GITHUB_OUTPUT", filepath.Join(fileCommandsDir, "github_output"))
	add("GITHUB_ENV", filepath.Join(fileCommandsDir, "github_env"))
	add("GITHUB_PATH", filepath.Join(fileCommandsDir, "github_path"))

	return env
}

// evalCondition evaluates an if-condition string. An empty string or
// "always()" returns true unconditionally.
func evalCondition(cond string, evalCtx *expr.EvalContext) (bool, error) {
	if cond == "" || cond == "always()" {
		return true, nil
	}
	if evalCtx == nil {
		evalCtx = &expr.EvalContext{}
	}
	return expr.EvaluateBool(cond, evalCtx)
}

// parseCommandOutput scans a reader for GitHub Actions workflow commands
// (lines beginning with "::") and returns any set-output values found.
// Phase 5 will extend this into a full command processor.
func parseCommandOutput(reader *bufio.Reader) map[string]string {
	outputs := make(map[string]string)
	for {
		line, err := reader.ReadString('\n')
		if strings.HasPrefix(line, "::set-output name=") {
			rest := strings.TrimPrefix(line, "::set-output name=")
			if idx := strings.Index(rest, "::"); idx != -1 {
				name := rest[:idx]
				value := strings.TrimRight(rest[idx+2:], "\r\n")
				outputs[name] = value
			}
		}
		if err != nil {
			break
		}
	}
	return outputs
}
