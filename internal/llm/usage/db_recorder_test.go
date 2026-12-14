package usage_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/phathdt/buller/internal/database"
	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Compile-time proof that DBRecorder satisfies the Recorder interface.
var _ usage.Recorder = (*usage.DBRecorder)(nil)

// migrationUpSQL extracts the goose Up section from a migration file so the
// test can apply the table without depending on the goose CLI.
func migrationUpSQL(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	content := string(raw)

	const upMarker = "-- +goose Up"
	const downMarker = "-- +goose Down"

	upIdx := strings.Index(content, upMarker)
	require.GreaterOrEqual(t, upIdx, 0, "migration file %s lacks an Up section", path)
	body := content[upIdx+len(upMarker):]

	if downIdx := strings.Index(body, downMarker); downIdx >= 0 {
		body = body[:downIdx]
	}
	return body
}

func TestDBRecorder_InsertsRecord(t *testing.T) {
	dbURL := os.Getenv("BULLER_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("BULLER_TEST_DATABASE_URL not set; skipping database-backed test")
	}

	ctx := context.Background()
	db, err := database.Connect(ctx, dbURL)
	require.NoError(t, err)
	t.Cleanup(db.Close)

	// Apply the llm_usage_records migration inline so the test is self-contained
	// even when the target database has not run `make migrate`.
	upSQL := migrationUpSQL(t, "../../database/migrations/20261214000000_add_llm_usage_records.sql")
	_, err = db.Pool.Exec(ctx, upSQL)
	if err != nil && strings.Contains(err.Error(), "already exists") {
		// The table was created by a previous run or by `make migrate`.
		err = nil
	}
	require.NoError(t, err)

	recorder := usage.NewDBRecorder(db, zerolog.Nop())

	jobID := "usage-test-" + uuid.New().String()
	rec := usage.UsageRecord{
		Provider:         "anthropic",
		Model:            "claude-sonnet-5-5",
		InputTokens:      42,
		OutputTokens:     17,
		CacheWriteTokens: 5,
		CacheReadTokens:  3,
		CostUSD:          0.00012345,
		LatencyMs:        123,
		StatusCode:       200,
		JobID:            jobID,
		OrgID:            "org-test",
	}
	recorder.Record(rec)

	var (
		gotInput, gotOutput, gotCacheW, gotCacheR int32
		gotCostStr                                string
		gotProvider, gotModel                     string
		gotLatency                                int64
		gotStatus                                 int32
	)
	// Record persists asynchronously; poll until the row is visible.
	require.Eventually(t, func() bool {
		err := db.Pool.QueryRow(ctx, `
			SELECT input_tokens, output_tokens, cache_write_tokens, cache_read_tokens,
			       cost_usd::text, provider, model, latency_ms, status_code
			FROM llm_usage_records WHERE job_id = $1`, jobID).
			Scan(&gotInput, &gotOutput, &gotCacheW, &gotCacheR, &gotCostStr, &gotProvider, &gotModel, &gotLatency, &gotStatus)
		return err == nil
	}, 5*time.Second, 25*time.Millisecond, "usage record row was never inserted")

	require.Equal(t, int32(rec.InputTokens), gotInput)
	require.Equal(t, int32(rec.OutputTokens), gotOutput)
	require.Equal(t, int32(rec.CacheWriteTokens), gotCacheW)
	require.Equal(t, int32(rec.CacheReadTokens), gotCacheR)
	require.Equal(t, rec.Provider, gotProvider)
	require.Equal(t, rec.Model, gotModel)
	require.Equal(t, rec.LatencyMs, gotLatency)
	require.Equal(t, int32(rec.StatusCode), gotStatus)

	gotCost, err := strconv.ParseFloat(strings.TrimSpace(gotCostStr), 64)
	require.NoError(t, err)
	require.InDelta(t, rec.CostUSD, gotCost, 1e-9)
}
