package docker

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/phathdt/buller/internal/models"
	"github.com/rs/zerolog"
)

// testImage is the image used by the Docker integration tests. Override with
// BULLER_TEST_DOCKER_IMAGE when the default is not available locally.
func testImage() string {
	if img := os.Getenv("BULLER_TEST_DOCKER_IMAGE"); img != "" {
		return img
	}
	return "ubuntu:22.04"
}

// requireDocker skips the test unless the Docker daemon is reachable.
func requireDocker(t *testing.T) *client.Client {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping Docker integration test in short mode")
	}
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		t.Skipf("Docker client unavailable: %v", err)
	}
	if _, err := cli.Ping(context.Background()); err != nil {
		cli.Close()
		t.Skipf("Docker daemon unreachable: %v", err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

func testDockerConfig() DockerConfig {
	return DockerConfig{
		Image:     testImage(),
		CPUs:      1.0,
		MemoryGB:  1,
		PidsLimit: 256,
		RunnerID:  "test-runner",
	}
}

// newTestBackend builds a DockerBackend wired to the test database, or skips
// the test when the database or daemon is unavailable.
func newTestBackend(t *testing.T) (*DockerBackend, *database.DB) {
	t.Helper()
	cli := requireDocker(t)
	db := newTestDatabase(t)
	return &DockerBackend{
		client: cli,
		db:     db,
		logger: zerolog.Nop(),
		config: testDockerConfig(),
	}, db
}

// newTestDatabase connects to BULLER_TEST_DATABASE_URL. Tests write job_logs
// rows, so they must never point at a live database.
func newTestDatabase(t *testing.T) *database.DB {
	t.Helper()
	url := os.Getenv("BULLER_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("BULLER_TEST_DATABASE_URL not set; skipping database-backed Docker test")
	}
	db, err := database.Connect(context.Background(), url)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

// createTestJob inserts a job row so job_logs foreign keys are satisfied.
func createTestJob(t *testing.T, db *database.DB) *models.Job {
	t.Helper()
	ctx := context.Background()
	row, err := db.Queries.CreateJob(ctx, sqlc.CreateJobParams{
		Name:           "docker-backend-test",
		WorkflowYaml:   "name: t\njobs:\n  j:\n    steps:\n      - run: echo x\n",
		Labels:         []string{},
		EnvVars:        []byte("{}"),
		Priority:       0,
		MaxAttempts:    1,
		TimeoutSeconds: 60,
	})
	if err != nil {
		t.Fatalf("create test job: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), "DELETE FROM jobs WHERE id = $1", row.ID)
	})
	return &models.Job{ID: row.ID, TimeoutSeconds: 60}
}

func singleStepWorkflow(run string) *models.Workflow {
	return &models.Workflow{
		Name: "test",
		Jobs: map[string]models.WorkflowJob{
			"job": {Steps: []models.Step{{Name: "step", Run: run}}},
		},
	}
}

// Bug #3: when the job context times out during a long step, Execute must
// return promptly and the container, network, and workspace must all be removed.
func TestDockerBackend_CleanupOnTimeout(t *testing.T) {
	b, db := newTestBackend(t)
	job := createTestJob(t, db)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	start := time.Now()
	err := b.Execute(ctx, job, singleStepWorkflow("sleep 60"))
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected an error when the job times out")
	}
	if elapsed > 30*time.Second {
		t.Fatalf("Execute took %s after a 3s timeout; step output was not interrupted", elapsed)
	}

	assertJobResourcesRemoved(t, b.client, job.ID)
}

// Each step runs through docker exec and the exit code of the step is returned.
func TestDockerBackend_StepFailureReturnsError(t *testing.T) {
	b, db := newTestBackend(t)
	job := createTestJob(t, db)

	err := b.Execute(context.Background(), job, singleStepWorkflow("exit 3"))
	if err == nil {
		t.Fatal("expected step failure to propagate as an error")
	}
	assertJobResourcesRemoved(t, b.client, job.ID)
}

func TestDockerBackend_SuccessfulJobCleansUp(t *testing.T) {
	b, db := newTestBackend(t)
	job := createTestJob(t, db)

	if err := b.Execute(context.Background(), job, singleStepWorkflow("echo ok")); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	assertJobResourcesRemoved(t, b.client, job.ID)
}

// Resource limits and security options must be applied to the created container.
// This inspects the config builder directly so it does not need a running job.
func TestDockerBackend_ResourceAndSecurityConfig(t *testing.T) {
	cfg := testDockerConfig()
	hc := buildHostConfig("/tmp/buller/jobs/1", "buller-job-1", cfg)

	if hc.NanoCPUs != int64(cfg.CPUs*1e9) {
		t.Errorf("NanoCPUs = %d, want %d", hc.NanoCPUs, int64(cfg.CPUs*1e9))
	}
	if hc.Memory != cfg.MemoryGB*1024*1024*1024 {
		t.Errorf("Memory = %d, want %d", hc.Memory, cfg.MemoryGB*1024*1024*1024)
	}
	if hc.PidsLimit == nil || *hc.PidsLimit != cfg.PidsLimit {
		t.Errorf("PidsLimit not set to %d", cfg.PidsLimit)
	}
	if len(hc.CapDrop) != 1 || hc.CapDrop[0] != "ALL" {
		t.Errorf("CapDrop = %v, want [ALL]", hc.CapDrop)
	}
	if !contains(hc.SecurityOpt, "no-new-privileges") {
		t.Errorf("SecurityOpt = %v, missing no-new-privileges", hc.SecurityOpt)
	}
	if string(hc.NetworkMode) != "buller-job-1" {
		t.Errorf("NetworkMode = %q, want the per-job network", hc.NetworkMode)
	}
	if !contains(hc.Binds, "/tmp/buller/jobs/1:/workspace:rw") {
		t.Errorf("Binds = %v, missing workspace mount", hc.Binds)
	}
}

// The job network must be attached at creation time, because a container created
// with NetworkMode none cannot be connected to another network afterward.
func TestDockerBackend_JobContainerStartsOnJobNetwork(t *testing.T) {
	b, db := newTestBackend(t)
	job := createTestJob(t, db)

	ctx := context.Background()
	if err := b.Execute(ctx, job, singleStepWorkflow("cat /proc/net/route >/dev/null && echo ok")); err != nil {
		t.Fatalf("job on per-job network failed: %v", err)
	}
	assertJobResourcesRemoved(t, b.client, job.ID)
}

func TestContainerLabelsIncludeRunnerID(t *testing.T) {
	cfg := testDockerConfig()
	labels := map[string]string{
		"buller.job.id":    "42",
		"buller.managed":   "true",
		"buller.runner.id": cfg.RunnerID,
	}
	cc := buildContainerConfig(cfg.Image, labels)
	if cc.Labels["buller.runner.id"] != cfg.RunnerID {
		t.Fatalf("runner label = %q, want %q", cc.Labels["buller.runner.id"], cfg.RunnerID)
	}
}

// assertJobResourcesRemoved checks that no container, network, or workspace from a job remains.
func assertJobResourcesRemoved(t *testing.T, cli *client.Client, jobID int64) {
	t.Helper()
	ctx := context.Background()
	name := fmt.Sprintf("buller-job-%d", jobID)

	containers, err := cli.ContainerList(ctx, types.ContainerListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("name", name)),
	})
	if err != nil {
		t.Fatalf("list containers: %v", err)
	}
	if len(containers) != 0 {
		t.Errorf("container %s still exists after job cleanup", name)
	}

	networks, err := cli.NetworkList(ctx, types.NetworkListOptions{
		Filters: filters.NewArgs(filters.Arg("name", name)),
	})
	if err != nil {
		t.Fatalf("list networks: %v", err)
	}
	for _, n := range networks {
		if n.Name == name {
			t.Errorf("network %s still exists after job cleanup", name)
		}
	}

	if _, err := os.Stat(fmt.Sprintf("/tmp/buller/jobs/%d", jobID)); err == nil {
		t.Errorf("workspace for job %d still exists after cleanup", jobID)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
