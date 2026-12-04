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
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, nil, wf, "job"); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestExecutor_IfTrue_StepRuns(t *testing.T) {
	runner := &stubRunner{exitCode: 0}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "runs", Run: "echo hi", If: "true"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, nil, wf, "job"); err != nil {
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
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, nil, wf, "job"); err != nil {
		t.Fatalf("expected job to continue, got: %v", err)
	}
}

func TestExecutor_StepFail_StopsJob(t *testing.T) {
	runner := &stubRunner{exitCode: 1}
	exec := newTestExecutor(runner, nil)
	wf := makeWorkflow([]models.Step{
		{Name: "fail", Run: "exit 1"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, "/tmp", nil, nil, wf, "job"); err == nil {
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
	if err := exec.ExecuteSteps(context.Background(), 1, testdataDir, nil, nil, wf, "job"); err != nil {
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

	if err := exec.ExecuteSteps(context.Background(), 1, "/workspace", jobEnv, nil, wf, "job"); err != nil {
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

func TestCollectGitHubEnv_PersistsToNextStep(t *testing.T) {
	workDir := t.TempDir()

	// Capture the env of each step as the runner sees it.
	var envs []map[string]string
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			envs = append(envs, stepCtx.EnvVars)
			// Simulate the first step writing to $GITHUB_ENV.
			if stepCtx.StepName == "set-env" {
				path := stepCtx.EnvVars["GITHUB_ENV"]
				if path == "" {
					t.Fatal("GITHUB_ENV env var not injected")
				}
				content := "MY_VAR=hello\n# comment\n\nMULTI_WORD=some value\nINVALID_LINE_NO_EQUALS\n"
				if err := os.WriteFile(path, []byte(content), 0666); err != nil {
					t.Fatal(err)
				}
			}
			return &StepResult{ExitCode: 0}, nil
		},
	}
	exec := newTestExecutor(captureRunner, nil)

	wf := makeWorkflow([]models.Step{
		{Name: "set-env", Run: "echo writing env"},
		{Name: "use-env", Run: "echo using env"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, workDir, nil, nil, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(envs) != 2 {
		t.Fatalf("expected 2 steps to run, got %d", len(envs))
	}

	// The GITHUB_ENV path injected into the first step must point at the env file
	// inside the workDir.
	wantPath := filepath.Join(workDir, ".github-env")
	if envs[0]["GITHUB_ENV"] != wantPath {
		t.Errorf("GITHUB_ENV: got %q, want %q", envs[0]["GITHUB_ENV"], wantPath)
	}

	// Second step must see the values written by the first.
	if envs[1]["MY_VAR"] != "hello" {
		t.Errorf("MY_VAR in next step env: got %q, want %q", envs[1]["MY_VAR"], "hello")
	}
	if envs[1]["MULTI_WORD"] != "some value" {
		t.Errorf("MULTI_WORD in next step env: got %q, want %q", envs[1]["MULTI_WORD"], "some value")
	}
}

func TestCollectGitHubEnv_ExprContextUpdated(t *testing.T) {
	workDir := t.TempDir()

	var secondStepCtx *StepContext
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			if stepCtx.StepName == "set-env" {
				path := stepCtx.EnvVars["GITHUB_ENV"]
				if err := os.WriteFile(path, []byte("MY_VAR=world\n"), 0666); err != nil {
					t.Fatal(err)
				}
			} else {
				secondStepCtx = stepCtx
			}
			return &StepResult{ExitCode: 0}, nil
		},
	}
	exec := newTestExecutor(captureRunner, nil)

	// The second step's if: expression reads env.MY_VAR, which is only true
	// after the first step's $GITHUB_ENV write has been collected.
	wf := makeWorkflow([]models.Step{
		{Name: "set-env", Run: "echo writing env"},
		{Name: "use-env", Run: "echo using env", If: "env.MY_VAR == 'world'"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, workDir, nil, nil, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if secondStepCtx == nil {
		t.Fatal("second step should have run (if condition evaluated true after $GITHUB_ENV merge)")
	}
}

func TestCollectGitHubEnv_FileResetBeforeRunStep(t *testing.T) {
	workDir := t.TempDir()

	var runCount int
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			runCount++
			path := stepCtx.EnvVars["GITHUB_ENV"]
			// Step 1 writes MY_VAR; step 2 writes nothing but must still see MY_VAR
			// from jobEnvVars (not from a stale file re-read).
			if stepCtx.StepName == "first" {
				if err := os.WriteFile(path, []byte("MY_VAR=persisted\n"), 0666); err != nil {
					t.Fatal(err)
				}
			} else if stepCtx.StepName == "third" {
				// After the reset before this step, the file on disk should be empty.
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read env file: %v", err)
				}
				if len(data) != 0 {
					t.Errorf("env file should be truncated before a run step, got %q", string(data))
				}
			}
			return &StepResult{ExitCode: 0}, nil
		},
	}
	exec := newTestExecutor(captureRunner, nil)

	wf := makeWorkflow([]models.Step{
		{Name: "first", Run: "echo 1"},
		{Name: "second", Run: "echo 2"},
		{Name: "third", Run: "echo 3"},
	})
	if err := exec.ExecuteSteps(context.Background(), 1, workDir, nil, nil, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if runCount != 3 {
		t.Fatalf("expected 3 run steps, got %d", runCount)
	}
}

func TestParseGitHubEnvFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".github-env")

	content := `# comment
KEY1=value1

KEY2=value with spaces
no equals line
HEREDOC<<EOF
key3=
=bad
`
	if err := os.WriteFile(path, []byte(content), 0666); err != nil {
		t.Fatal(err)
	}

	vars, err := parseGitHubEnvFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := map[string]string{
		"KEY1": "value1",
		"KEY2": "value with spaces",
		"key3": "",
	}
	if len(vars) != len(expected) {
		t.Errorf("var count: got %d, want %d (got %v)", len(vars), len(expected), vars)
	}
	for k, want := range expected {
		if got := vars[k]; got != want {
			t.Errorf("vars[%q]: got %q, want %q", k, got, want)
		}
	}
}

func TestParseGitHubEnvFile_Missing(t *testing.T) {
	vars, err := parseGitHubEnvFile("/nonexistent/.github-env")
	if err != nil {
		t.Fatalf("unexpected error for missing file: %v", err)
	}
	if vars != nil {
		t.Errorf("expected nil vars for missing file, got %v", vars)
	}
}

func TestExecuteSteps_SecretsPopulateEnv(t *testing.T) {
	workDir := t.TempDir()

	// Capture the env the runner receives for the step.
	var capturedEnv map[string]string
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			capturedEnv = stepCtx.EnvVars
			return &StepResult{ExitCode: 0}, nil
		},
	}
	exec := newTestExecutor(captureRunner, nil)

	// The step's env: block references ${{ secrets.ANTHROPIC_API_KEY }} — it
	// must resolve to the value passed via the secrets parameter.
	wf := makeWorkflow([]models.Step{
		{
			Name: "use-secret",
			Run:  "echo using secret",
			Env:  map[string]string{"API_KEY": "${{ secrets.ANTHROPIC_API_KEY }}"},
		},
	})
	secrets := map[string]string{"ANTHROPIC_API_KEY": "sk-test-123"}
	if err := exec.ExecuteSteps(context.Background(), 1, workDir, nil, secrets, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedEnv["API_KEY"] != "sk-test-123" {
		t.Errorf("API_KEY: got %q, want %q", capturedEnv["API_KEY"], "sk-test-123")
	}
}

func TestExecuteSteps_SecretsInWithInputs(t *testing.T) {
	// A uses: step's with: values are evaluated against the parent eval
	// context, so ${{ secrets.* }} must resolve there too. Requires the
	// testdata composite action (actions/greet); skipped when absent.
	testdataDir := filepath.Join("..", "testdata")
	if _, err := os.Stat(filepath.Join(testdataDir, "actions", "greet", "action.yml")); err != nil {
		t.Skip("testdata/actions/greet not found")
	}
	workDir := testdataDir

	var capturedEnv map[string]string
	captureRunner := &stubRunnerCapture{
		onRun: func(ctx context.Context, stepCtx *StepContext) (*StepResult, error) {
			capturedEnv = stepCtx.EnvVars
			return &StepResult{ExitCode: 0}, nil
		},
	}
	resolver := action.NewResolver(action.RegistryConfig{}, "", zerolog.Nop())
	exec := newTestExecutor(captureRunner, resolver)

	wf := makeWorkflow([]models.Step{
		{
			Name: "uses-secret",
			Uses: "./actions/greet",
			With: map[string]string{"name": "${{ secrets.ANTHROPIC_API_KEY }}"},
		},
	})
	secrets := map[string]string{"ANTHROPIC_API_KEY": "sk-with-456"}
	if err := exec.ExecuteSteps(context.Background(), 1, workDir, nil, secrets, wf, "job"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedEnv["INPUT_NAME"] != "sk-with-456" {
		t.Errorf("INPUT_NAME: got %q, want %q", capturedEnv["INPUT_NAME"], "sk-with-456")
	}
}
