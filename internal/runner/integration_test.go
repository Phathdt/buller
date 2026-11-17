package runner

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"github.com/phathdt/buller/internal/runner/backend/docker"
	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"
)

// TestDockerBackendExecution runs whole workflows through the Docker backend
// and checks the job result and the stored logs. It needs a Docker daemon and
// BULLER_TEST_DATABASE_URL pointing at a disposable database.
func TestDockerBackendExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping Docker integration test in short mode")
	}
	dbURL := os.Getenv("BULLER_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("BULLER_TEST_DATABASE_URL not set; skipping integration test")
	}

	ctx := context.Background()
	db, err := database.Connect(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(db.Close)

	cfg := docker.DefaultDockerConfig()
	cfg.RunnerID = "integration-test-runner"
	if img := os.Getenv("BULLER_TEST_DOCKER_IMAGE"); img != "" {
		cfg.Image = img
	}

	backend, err := docker.NewDockerBackend(db, cfg, zerolog.Nop())
	if err != nil {
		t.Skipf("Docker backend unavailable: %v", err)
	}
	t.Cleanup(func() { backend.Close() })

	tests := []struct {
		name     string
		steps    []models.Step
		wantErr  bool
		wantLine string // a substring that must appear in the stored logs
	}{
		{
			name:     "single step success",
			steps:    []models.Step{{Name: "echo", Run: "echo hello-world"}},
			wantLine: "hello-world",
		},
		{
			name: "multi-step success runs in order",
			steps: []models.Step{
				{Name: "step1", Run: "echo step-one"},
				{Name: "step2", Run: "echo step-two"},
			},
			wantLine: "step-two",
		},
		{
			name:    "step failure fails the job",
			steps:   []models.Step{{Name: "failing", Run: "exit 1"}},
			wantErr: true,
		},
		{
			// Bug #1: a single line far beyond bufio.Scanner's 64KB limit.
			name:     "long line is stored intact (Bug #1)",
			steps:    []models.Step{{Name: "long", Run: "head -c 102400 /dev/zero | tr '\\0' A; echo"}},
			wantLine: strings.Repeat("A", 102400),
		},
		{
			// Bug #2: a silent step must still produce logs before it finishes.
			name:     "silent step logs flushed (Bug #2)",
			steps:    []models.Step{{Name: "silent", Run: "echo before-silence; sleep 3; echo after-silence"}},
			wantLine: "after-silence",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workflow := &models.Workflow{
				Name: tt.name,
				Jobs: map[string]models.WorkflowJob{"job": {Steps: tt.steps}},
			}
			yamlBytes, err := yaml.Marshal(workflow)
			if err != nil {
				t.Fatalf("marshal workflow: %v", err)
			}

			row, err := db.Queries.CreateJob(ctx, sqlc.CreateJobParams{
				Name:           "integration-" + tt.name,
				WorkflowYaml:   string(yamlBytes),
				Labels:         []string{},
				EnvVars:        []byte("{}"),
				MaxAttempts:    1,
				TimeoutSeconds: 120,
			})
			if err != nil {
				t.Fatalf("create job: %v", err)
			}
			t.Cleanup(func() {
				_, _ = db.Pool.Exec(context.Background(), "DELETE FROM jobs WHERE id = $1", row.ID)
			})

			job := &models.Job{ID: row.ID, Name: row.Name, TimeoutSeconds: 120}
			err = backend.Execute(ctx, job, workflow)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected the job to fail")
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}

			if tt.wantLine != "" {
				logs, err := db.Queries.GetLogs(ctx, job.ID)
				if err != nil {
					t.Fatalf("query logs: %v", err)
				}
				var found bool
				for _, l := range logs {
					if strings.Contains(l.Line, tt.wantLine) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected a log line containing %d bytes of expected output, none found in %d rows", len(tt.wantLine), len(logs))
				}
			}
		})
	}
}
