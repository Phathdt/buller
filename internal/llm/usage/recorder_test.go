package usage_test

import (
	"sync"
	"testing"

	"github.com/phathdt/buller/internal/llm/usage"
	"github.com/stretchr/testify/require"
)

func TestInMemoryRecorder_RecordAndSnapshot(t *testing.T) {
	rec := usage.NewInMemoryRecorder()
	rec.Record(usage.UsageRecord{Provider: "anthropic", Model: "claude-sonnet-5-5", InputTokens: 10, OutputTokens: 20, LatencyMs: 5, StatusCode: 200, JobID: "job-1", OrgID: "org-1"})
	rec.Record(usage.UsageRecord{Provider: "anthropic", Model: "claude-haiku-5-5", LatencyMs: 2, StatusCode: 403, JobID: "job-2", OrgID: "org-1"})

	records := rec.Records()
	require.Len(t, records, 2)
	require.Equal(t, "claude-sonnet-5-5", records[0].Model)
	require.Equal(t, 10, records[0].InputTokens)
	require.Equal(t, 403, records[1].StatusCode)
}

func TestInMemoryRecorder_SnapshotIsCopy(t *testing.T) {
	rec := usage.NewInMemoryRecorder()
	rec.Record(usage.UsageRecord{Provider: "anthropic", StatusCode: 200})

	snap := rec.Records()
	snap[0].StatusCode = 500

	require.Equal(t, 200, rec.Records()[0].StatusCode)
}

func TestInMemoryRecorder_ConcurrentAccess(t *testing.T) {
	rec := usage.NewInMemoryRecorder()
	const n = 50

	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			rec.Record(usage.UsageRecord{Provider: "anthropic", StatusCode: 200})
		})
	}
	wg.Wait()

	require.Len(t, rec.Records(), n)
}
