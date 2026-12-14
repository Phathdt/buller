package usage

import (
	"context"
	"testing"
)

func TestMemorySummarizer_JobAggregatesAcrossModels(t *testing.T) {
	rec := NewInMemoryRecorder()
	// One job whose loop escalates between models, plus an unrelated job.
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-haiku-5-5", JobID: "job-1", OrgID: "org-1", InputTokens: 100, OutputTokens: 50, CacheWriteTokens: 10, CacheReadTokens: 5, CostUSD: 0.001})
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-opus-5-5", JobID: "job-1", OrgID: "org-1", InputTokens: 200, OutputTokens: 80, CostUSD: 0.004})
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-opus-5-5", JobID: "job-1", OrgID: "org-1", InputTokens: 300, OutputTokens: 20, CostUSD: 0.005})
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-opus-5-5", JobID: "job-2", OrgID: "org-1", InputTokens: 999, CostUSD: 9})

	s := NewMemorySummarizer(rec)
	sum, err := s.SummarizeJob(context.Background(), "job-1")
	if err != nil {
		t.Fatalf("SummarizeJob: %v", err)
	}
	if sum.Totals.RequestCount != 3 {
		t.Errorf("totals request_count = %d, want 3", sum.Totals.RequestCount)
	}
	if sum.Totals.InputTokens != 600 {
		t.Errorf("totals input_tokens = %d, want 600", sum.Totals.InputTokens)
	}
	if sum.Totals.OutputTokens != 150 {
		t.Errorf("totals output_tokens = %d, want 150", sum.Totals.OutputTokens)
	}
	if sum.Totals.CacheWriteTokens != 10 || sum.Totals.CacheReadTokens != 5 {
		t.Errorf("cache totals wrong: write=%d read=%d", sum.Totals.CacheWriteTokens, sum.Totals.CacheReadTokens)
	}
	if sum.Totals.CostUSD < 0.00999 || sum.Totals.CostUSD > 0.01001 {
		t.Errorf("totals cost_usd = %f, want ~0.010", sum.Totals.CostUSD)
	}
	if len(sum.Models) != 2 {
		t.Fatalf("per-model rows = %d, want 2", len(sum.Models))
	}
	perModel := map[string]ModelUsage{}
	for _, m := range sum.Models {
		perModel[m.Model] = m
	}
	if perModel["claude-opus-5-5"].RequestCount != 2 {
		t.Errorf("opus request_count = %d, want 2", perModel["claude-opus-5-5"].RequestCount)
	}
	if perModel["claude-haiku-5-5"].InputTokens != 100 {
		t.Errorf("haiku input_tokens = %d, want 100", perModel["claude-haiku-5-5"].InputTokens)
	}
}

func TestMemorySummarizer_OrgSpansJobs(t *testing.T) {
	rec := NewInMemoryRecorder()
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-sonnet-5-5", JobID: "job-a", OrgID: "org-1", InputTokens: 10, CostUSD: 0.01})
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-sonnet-5-5", JobID: "job-b", OrgID: "org-1", InputTokens: 20, CostUSD: 0.02})
	rec.Record(UsageRecord{Provider: "anthropic", Model: "claude-sonnet-5-5", JobID: "job-c", OrgID: "org-2", InputTokens: 999, CostUSD: 9})

	s := NewMemorySummarizer(rec)
	sum, err := s.SummarizeOrg(context.Background(), "org-1")
	if err != nil {
		t.Fatalf("SummarizeOrg: %v", err)
	}
	if sum.Totals.RequestCount != 2 {
		t.Errorf("totals request_count = %d, want 2", sum.Totals.RequestCount)
	}
	if sum.Totals.InputTokens != 30 {
		t.Errorf("totals input_tokens = %d, want 30", sum.Totals.InputTokens)
	}
	if sum.Totals.CostUSD < 0.02999 || sum.Totals.CostUSD > 0.03001 {
		t.Errorf("totals cost_usd = %f, want ~0.030", sum.Totals.CostUSD)
	}
}

func TestMemorySummarizer_EmptyScopeReturnsZeroTotals(t *testing.T) {
	s := NewMemorySummarizer(NewInMemoryRecorder())
	sum, err := s.SummarizeJob(context.Background(), "job-none")
	if err != nil {
		t.Fatalf("SummarizeJob: %v", err)
	}
	if sum.Totals.RequestCount != 0 || sum.Totals.CostUSD != 0 {
		t.Errorf("expected zero totals, got %+v", sum.Totals)
	}
	if len(sum.Models) != 0 {
		t.Errorf("expected no model rows, got %d", len(sum.Models))
	}
}
