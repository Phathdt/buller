package steps

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/database/sqlc"
	"github.com/rs/zerolog"
)

// testDatabaseURL returns the test database URL, or skips the test when it is unset.
// Tests write to job_logs, so they must never point at a live database.
func testDatabaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("BULLER_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("BULLER_TEST_DATABASE_URL not set; skipping database-backed test")
	}
	return url
}

// newTestDB connects to the test database and creates a fresh job row to attach logs to.
func newTestDB(t *testing.T) (*database.DB, int64) {
	t.Helper()
	ctx := context.Background()

	db, err := database.Connect(ctx, testDatabaseURL(t))
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	t.Cleanup(db.Close)

	job, err := db.Queries.CreateJob(ctx, sqlc.CreateJobParams{
		Name:           "steps-logger-test",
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
		// job_logs rows cascade on delete
		_, _ = db.Pool.Exec(context.Background(), "DELETE FROM jobs WHERE id = $1", job.ID)
	})
	return db, job.ID
}

// fetchLogs returns all stored log lines for a job and step, ordered by seq.
func fetchLogs(t *testing.T, db *database.DB, jobID int64, step string) []sqlc.JobLog {
	t.Helper()
	logs, err := db.Queries.GetLogsByStep(context.Background(), sqlc.GetLogsByStepParams{
		JobID: jobID,
		Step:  step,
	})
	if err != nil {
		t.Fatalf("query logs: %v", err)
	}
	return logs
}

func newTestStreamer(db *database.DB, cfg *StepConfig) *LogStreamer {
	return NewLogStreamer(db, zerolog.Nop(), cfg, nil)
}

// Bug #1: a single line longer than bufio.Scanner's 64KB limit must be stored intact.
func TestLogStreamer_LongLineNotTruncated(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, DefaultStepConfig())

	const size = 100 * 1024
	longLine := strings.Repeat("A", size)
	ctx := context.Background()

	ls.StreamLine(ctx, jobID, "long", strings.NewReader(longLine+"\n"), "stdout")
	ls.Flush(ctx)

	logs := fetchLogs(t, db, jobID, "long")
	if len(logs) != 1 {
		t.Fatalf("expected 1 log row, got %d", len(logs))
	}
	if len(logs[0].Line) != size {
		t.Fatalf("expected line length %d, got %d", size, len(logs[0].Line))
	}
	if logs[0].Line != longLine {
		t.Fatal("stored line content does not match input")
	}
}

// Bug #1 regression check: lines after a long line must still be captured.
func TestLogStreamer_LinesAfterLongLineAreCaptured(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, DefaultStepConfig())

	input := strings.Repeat("B", 70*1024) + "\nsecond\nthird\n"
	ctx := context.Background()

	ls.StreamLine(ctx, jobID, "after-long", strings.NewReader(input), "stdout")
	ls.Flush(ctx)

	logs := fetchLogs(t, db, jobID, "after-long")
	if len(logs) != 3 {
		t.Fatalf("expected 3 log rows, got %d", len(logs))
	}
	if logs[1].Line != "second" || logs[2].Line != "third" {
		t.Fatalf("unexpected trailing lines: %q, %q", logs[1].Line, logs[2].Line)
	}
}

// Bug #2: logs written before a silent period must reach the database while
// the step produces no further output, without waiting for the step to finish.
func TestLogStreamer_FlushesDuringSilentStep(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, &StepConfig{MaxLogBatchSize: 100, FlushInterval: 1})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ls.StartFlusher(ctx)
	defer ls.Stop()

	// Write one line, then leave the pipe open so the step is silent.
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ls.StreamLine(ctx, jobID, "silent", pr, "stdout")
	}()
	if _, err := pw.Write([]byte("starting\n")); err != nil {
		t.Fatalf("write to pipe: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(fetchLogs(t, db, jobID, "silent")) == 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n := len(fetchLogs(t, db, jobID, "silent")); n != 1 {
		t.Fatalf("expected the flusher to store the line during silence, got %d rows", n)
	}

	pw.Close()
	<-done
}

// Batch size: exceeding MaxLogBatchSize must flush without an explicit Flush call.
func TestLogStreamer_FlushesWhenBatchFull(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, &StepConfig{MaxLogBatchSize: 5, FlushInterval: 60})

	var sb strings.Builder
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&sb, "line-%d\n", i)
	}
	ls.StreamLine(context.Background(), jobID, "batch", strings.NewReader(sb.String()), "stdout")

	if n := len(fetchLogs(t, db, jobID, "batch")); n != 5 {
		t.Fatalf("expected a full batch of 5 rows to flush automatically, got %d", n)
	}
}

// Sequence numbers must be contiguous per step, starting at zero.
func TestLogStreamer_SequenceNumbersPerStep(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, DefaultStepConfig())
	ctx := context.Background()

	ls.StreamLine(ctx, jobID, "seq", strings.NewReader("a\nb\nc\n"), "stdout")
	ls.Flush(ctx)

	logs := fetchLogs(t, db, jobID, "seq")
	for i, l := range logs {
		if int(l.Seq) != i {
			t.Fatalf("row %d has seq %d, want %d", i, l.Seq, i)
		}
	}
}

// Concurrent stdout and stderr writers must not lose or duplicate lines.
func TestLogStreamer_ConcurrentWritesNoLoss(t *testing.T) {
	db, jobID := newTestDB(t)
	ls := newTestStreamer(db, DefaultStepConfig())
	ctx := context.Background()

	const perStream = 200
	build := func(prefix string) string {
		var sb strings.Builder
		for i := 0; i < perStream; i++ {
			fmt.Fprintf(&sb, "%s-%d\n", prefix, i)
		}
		return sb.String()
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		ls.StreamLine(ctx, jobID, "concurrent", strings.NewReader(build("out")), "stdout")
	}()
	go func() {
		defer wg.Done()
		ls.StreamLine(ctx, jobID, "concurrent", strings.NewReader(build("err")), "stderr")
	}()
	wg.Wait()
	ls.Flush(ctx)

	logs := fetchLogs(t, db, jobID, "concurrent")
	if len(logs) != 2*perStream {
		t.Fatalf("expected %d rows, got %d", 2*perStream, len(logs))
	}
	seen := make(map[int32]bool, len(logs))
	for _, l := range logs {
		if seen[l.Seq] {
			t.Fatalf("duplicate seq %d", l.Seq)
		}
		seen[l.Seq] = true
	}
}
