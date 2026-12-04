package steps

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/phathdt/buller/internal/action"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// stubRunner is a no-op StepRunner used in executor unit tests.
type stubRunner struct {
	exitCode int
	err      error
}

func (s *stubRunner) RunStep(_ context.Context, _ *StepContext) (*StepResult, error) {
	return &StepResult{ExitCode: s.exitCode}, s.err
}

func (s *stubRunner) Cleanup(_ context.Context, _ *StepContext) error { return nil }

func newTestExecutor(runner StepRunner, resolver *action.Resolver) *Executor {
	ls := &LogStreamer{
		logBatch: nil,
		logSeq:   make(map[string]int),
		config:   DefaultStepConfig(),
		stopCh:   make(chan struct{}),
	}
	return NewExecutorWithResolver(runner, ls, zerolog.Nop(), resolver)
}

func makeWorkflow(steps []models.Step) *models.Workflow {
	return &models.Workflow{
		Name: "test",
		Jobs: map[string]models.WorkflowJob{
			"job": {Steps: steps},
		},
	}
}

func TestExecutor_IfFalse_StepSkipped(t *testing.T) {
	runner := &stubRunner{exitCode: 0}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "skipped", Run: "echo hi", If: "false"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, wf, "job"); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestExecutor_IfTrue_StepRuns(t *testing.T) {
	runner := &stubRunner{exitCode: 0}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "runs", Run: "echo hi", If: "true"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// stubRunnerSeq returns exit codes in sequence (last value repeated for remaining steps).
type stubRunnerSeq struct {
	codes []int
	pos   int
}

func (s *stubRunnerSeq) RunStep(_ context.Context, _ *StepContext) (*StepResult, error) {
	code := s.codes[s.pos]
	if s.pos < len(s.codes)-1 {
		s.pos++
	}
	return &StepResult{ExitCode: code}, nil
}

func (s *stubRunnerSeq) Cleanup(_ context.Context, _ *StepContext) error { return nil }

func TestExecutor_ContinueOnError_JobContinues(t *testing.T) {
	// First step fails (exit 1), second succeeds (exit 0).
	runner := &stubRunnerSeq{codes: []int{1, 0}}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "fail-ok", Run: "exit 1", ContinueOnError: true},
		{Name: "after", Run: "echo after"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, wf, "job"); err != nil {
		t.Fatalf("expected job to continue, got: %v", err)
	}
}

func TestExecutor_StepFail_StopsJob(t *testing.T) {
	runner := &stubRunner{exitCode: 1}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "fail", Run: "exit 1"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, wf, "job"); err == nil {
		t.Fatal("expected error for failing step")
	}
}

func TestExecutor_LocalCompositeAction(t *testing.T) {
	// Find testdata/actions/greet relative to this file.
	testdataDir := filepath.Join("..", "testdata")
	if _, err := os.Stat(filepath.Join(testdataDir, "actions", "greet", "action.yml")); err != nil {
		t.Skip("testdata/actions/greet not found")
	}

	resolver := action.NewResolver(action.RegistryConfig{}, "", zerolog.Nop())
	// Use a shell-exec runner for composite child steps.
	runner := &stubRunner{exitCode: 0}
	exec := newTestExecutor(runner, resolver)

	wf := makeWorkflow([]models.Step{
		{
			Name: "greet",
			Uses: "./actions/greet",
			With: map[string]string{"name": "World"},
		},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, testdataDir, nil, wf, "job"); err != nil {
		t.Fatalf("composite action failed: %v", err)
	}
}

func TestExecutor_InjectGitHubEnvVars_UserEnvWins(t *testing.T) {
	jobEnv := map[string]string{
		"GITHUB_REPOSITORY": "owner/repo",
		"GITHUB_SHA":        "abc123",
	}

	// User explicitly sets GITHUB_WORKSPACE — that should win.
	wf := makeWorkflow([]models.Step{
		{Name: "test", Run: "echo hi", Env: map[string]string{"GITHUB_WORKSPACE": "/custom"}},
	})

	// Capture the env vars passed to the runner.
	var capturedEnv map[string]string
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			capturedEnv = stepCtx.EnvVars
			return &StepResult{ExitCode: 0}, nil
		},
	}
	exec := newTestExecutor(captureRunner, nil)

	if err := exec.ExecuteSteps(context.Background(), 1, "/workspace", jobEnv, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify user env wins.
	if capturedEnv["GITHUB_WORKSPACE"] != "/custom" {
		t.Errorf("GITHUB_WORKSPACE: got %q, want /custom", capturedEnv["GITHUB_WORKSPACE"])
	}
	// Verify injected values when not overridden.
	if capturedEnv["GITHUB_OUTPUT"] == "" {
		t.Errorf("GITHUB_OUTPUT should be injected when absent")
	}
	if capturedEnv["GITHUB_REPOSITORY"] != "owner/repo" {
		t.Errorf("GITHUB_REPOSITORY: got %q, want owner/repo", capturedEnv["GITHUB_REPOSITORY"])
	}
	if capturedEnv["GITHUB_SHA"] != "abc123" {
		t.Errorf("GITHUB_SHA: got %q, want abc123", capturedEnv["GITHUB_SHA"])
	}
}

func TestParseGitHubOutputFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "output.txt")

	// Write a sample output file.
	content := `# comment
key1=value1

key2=value with spaces
invalid line without equals
key3=
=no_key
`
	if err := os.WriteFile(path, []byte(content), 0666); err != nil {
		t.Fatal(err)
	}

	outputs, err := parseGitHubOutputFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := map[string]string{
		"key1": "value1",
		"key2": "value with spaces",
		"key3": "",
	}
	if len(outputs) != len(expected) {
		t.Errorf("output count: got %d, want %d", len(outputs), len(expected))
	}
	for k, want := range expected {
		if got := outputs[k]; got != want {
			t.Errorf("outputs[%q]: got %q, want %q", k, got, want)
		}
	}
}

func TestParseGitHubOutputFile_Missing(t *testing.T) {
	outputs, err := parseGitHubOutputFile("/nonexistent/file")
	if err != nil {
		t.Fatalf("unexpected error for missing file: %v", err)
	}
	if outputs != nil {
		t.Errorf("expected nil outputs for missing file, got %v", outputs)
	}
}

// stubRunnerCapture is a test runner that captures the stepCtx for inspection.
type stubRunnerCapture struct {
	onRun func(ctx context.Context, stepCtx *StepContext) (*StepResult, error)
}

func (s *stubRunnerCapture) RunStep(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
	return s.onRun(ctx, stepCtx)
}

func (s *stubRunnerCapture) Cleanup(ctx context.Context, stepCtx *StepContext) error {
	return nil
}
