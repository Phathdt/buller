package runner

import (
	"testing"

	"github.com/phathdt/buller/internal/models"
)

func TestParseWorkflow_SimpleRun(t *testing.T) {
	yaml := `
name: simple
jobs:
  build:
    steps:
      - name: Build
        run: make build
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if w.Name != "simple" {
		t.Errorf("expected name 'simple', got %q", w.Name)
	}
	steps := w.Jobs["build"].Steps
	if len(steps) != 1 {
		t.Fatalf("expected 1 step, got %d", len(steps))
	}
	if steps[0].Type() != models.StepTypeRun {
		t.Errorf("expected StepTypeRun")
	}
}

func TestParseWorkflow_UsesRemote(t *testing.T) {
	yaml := `
name: with-action
jobs:
  build:
    steps:
      - name: Checkout
        uses: actions/checkout@v4
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	step := w.Jobs["build"].Steps[0]
	if step.Type() != models.StepTypeUsesRemote {
		t.Errorf("expected StepTypeUsesRemote, got %v", step.Type())
	}
	if step.Uses != "actions/checkout@v4" {
		t.Errorf("expected uses 'actions/checkout@v4', got %q", step.Uses)
	}
}

func TestParseWorkflow_UsesLocal(t *testing.T) {
	yaml := `
name: local-action
jobs:
  build:
    steps:
      - name: Local
        uses: ./my-action
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	step := w.Jobs["build"].Steps[0]
	if step.Type() != models.StepTypeUsesLocal {
		t.Errorf("expected StepTypeUsesLocal, got %v", step.Type())
	}
}

func TestParseWorkflow_UsesDocker(t *testing.T) {
	yaml := `
name: docker-action
jobs:
  build:
    steps:
      - name: Alpine
        uses: docker://alpine:3.19
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	step := w.Jobs["build"].Steps[0]
	if step.Type() != models.StepTypeUsesDocker {
		t.Errorf("expected StepTypeUsesDocker, got %v", step.Type())
	}
}

func TestParseWorkflow_StepWithID(t *testing.T) {
	yaml := `
name: with-id
jobs:
  build:
    steps:
      - id: my-step
        name: My Step
        run: echo hello
        with:
          key: value
        env:
          FOO: bar
        continue-on-error: true
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	step := w.Jobs["build"].Steps[0]
	if step.ID != "my-step" {
		t.Errorf("expected id 'my-step', got %q", step.ID)
	}
	if !step.ContinueOnError {
		t.Error("expected continue-on-error to be true")
	}
	if step.With["key"] != "value" {
		t.Errorf("expected with.key 'value', got %q", step.With["key"])
	}
	if step.Env["FOO"] != "bar" {
		t.Errorf("expected env.FOO 'bar', got %q", step.Env["FOO"])
	}
}

func TestParseWorkflow_MissingNameError(t *testing.T) {
	yaml := `
jobs:
  build:
    steps:
      - run: echo hi
`
	_, err := ParseWorkflow(yaml)
	if err == nil {
		t.Error("expected error for missing name")
	}
}

func TestParseWorkflow_NeitherRunNorUsesError(t *testing.T) {
	yaml := `
name: bad
jobs:
  build:
    steps:
      - name: Empty
`
	_, err := ParseWorkflow(yaml)
	if err == nil {
		t.Error("expected error for step with neither run nor uses")
	}
}

func TestParseWorkflow_BothRunAndUsesError(t *testing.T) {
	yaml := `
name: bad
jobs:
  build:
    steps:
      - name: Conflict
        run: echo hi
        uses: actions/checkout@v4
`
	_, err := ParseWorkflow(yaml)
	if err == nil {
		t.Error("expected error for step with both run and uses")
	}
}

func TestParseWorkflow_JobEnvAndServices(t *testing.T) {
	yaml := `
name: with-services
jobs:
  test:
    env:
      DB_URL: postgres://localhost/test
    services:
      postgres:
        image: postgres:16
        env:
          POSTGRES_PASSWORD: secret
        ports:
          - "5432:5432"
    steps:
      - name: Run tests
        run: go test ./...
`
	w, err := ParseWorkflow(yaml)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	job := w.Jobs["test"]
	if job.Env["DB_URL"] != "postgres://localhost/test" {
		t.Errorf("expected DB_URL env, got %q", job.Env["DB_URL"])
	}
	svc, ok := job.Services["postgres"]
	if !ok {
		t.Fatal("expected postgres service")
	}
	if svc.Image != "postgres:16" {
		t.Errorf("expected postgres:16 image, got %q", svc.Image)
	}
	if len(svc.Ports) != 1 {
		t.Errorf("expected 1 port, got %d", len(svc.Ports))
	}
}
