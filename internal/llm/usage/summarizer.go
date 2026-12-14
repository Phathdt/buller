package usage

import (
	"context"

	"github.com/phathdt/buller/internal/database"
)

// ModelUsage aggregates all recorded requests for one (provider, model) pair
// within a scope (job or org).
type ModelUsage struct {
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	RequestCount     int64   `json:"request_count"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// UsageSummary is the aggregated usage of one scope plus its per-model
// breakdown. Totals sum across every model row, so a job that fans out across
// subagents or escalates to a stronger model still reports one total.
type UsageSummary struct {
	ScopeID string       `json:"scope_id"`
	Totals  ModelUsage   `json:"totals"`
	Models  []ModelUsage `json:"models"`
}

// Summarizer aggregates recorded usage per job or per org.
type Summarizer interface {
	SummarizeJob(ctx context.Context, jobID string) (UsageSummary, error)
	SummarizeOrg(ctx context.Context, orgID string) (UsageSummary, error)
}

// DBSummarizer aggregates usage from the llm_usage_records table.
type DBSummarizer struct {
	db *database.DB
}

// NewDBSummarizer returns a Summarizer backed by Postgres aggregation queries.
func NewDBSummarizer(db *database.DB) *DBSummarizer {
	return &DBSummarizer{db: db}
}

// SummarizeJob aggregates all usage rows recorded for jobID.
func (s *DBSummarizer) SummarizeJob(ctx context.Context, jobID string) (UsageSummary, error) {
	rows, err := s.db.Queries.GetLLMUsageByJob(ctx, jobID)
	if err != nil {
		return UsageSummary{}, err
	}
	sum := UsageSummary{ScopeID: jobID}
	for _, r := range rows {
		m := ModelUsage{
			Provider:         r.Provider,
			Model:            r.Model,
			RequestCount:     r.RequestCount,
			InputTokens:      r.InputTokens,
			OutputTokens:     r.OutputTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			CacheReadTokens:  r.CacheReadTokens,
			CostUSD:          r.CostUsd,
		}
		sum.Models = append(sum.Models, m)
		sum.Totals.RequestCount += m.RequestCount
		sum.Totals.InputTokens += m.InputTokens
		sum.Totals.OutputTokens += m.OutputTokens
		sum.Totals.CacheWriteTokens += m.CacheWriteTokens
		sum.Totals.CacheReadTokens += m.CacheReadTokens
		sum.Totals.CostUSD += m.CostUSD
	}
	return sum, nil
}

// SummarizeOrg aggregates all usage rows recorded for orgID.
func (s *DBSummarizer) SummarizeOrg(ctx context.Context, orgID string) (UsageSummary, error) {
	rows, err := s.db.Queries.GetLLMUsageByOrg(ctx, orgID)
	if err != nil {
		return UsageSummary{}, err
	}
	sum := UsageSummary{ScopeID: orgID}
	for _, r := range rows {
		m := ModelUsage{
			Provider:         r.Provider,
			Model:            r.Model,
			RequestCount:     r.RequestCount,
			InputTokens:      r.InputTokens,
			OutputTokens:     r.OutputTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			CacheReadTokens:  r.CacheReadTokens,
			CostUSD:          r.CostUsd,
		}
		sum.Models = append(sum.Models, m)
		sum.Totals.RequestCount += m.RequestCount
		sum.Totals.InputTokens += m.InputTokens
		sum.Totals.OutputTokens += m.OutputTokens
		sum.Totals.CacheWriteTokens += m.CacheWriteTokens
		sum.Totals.CacheReadTokens += m.CacheReadTokens
		sum.Totals.CostUSD += m.CostUSD
	}
	return sum, nil
}

// Compile-time checks that DBSummarizer satisfies Summarizer.
var _ Summarizer = (*DBSummarizer)(nil)

// MemorySummarizer aggregates usage from an InMemoryRecorder's records. It
// backs the usage endpoints when Postgres is unavailable, so the API shape
// stays identical in the degraded state (totals cover records kept in this
// process only).
type MemorySummarizer struct {
	recorder *InMemoryRecorder
}

// NewMemorySummarizer returns a Summarizer over an InMemoryRecorder.
func NewMemorySummarizer(recorder *InMemoryRecorder) *MemorySummarizer {
	return &MemorySummarizer{recorder: recorder}
}

func (s *MemorySummarizer) summarize(scopeField func(UsageRecord) string, scopeID string) UsageSummary {
	sum := UsageSummary{ScopeID: scopeID}
	byModel := map[string]*ModelUsage{}
	for _, rec := range s.recorder.Records() {
		if scopeField(rec) != scopeID {
			continue
		}
		key := rec.Provider + "\x00" + rec.Model
		m, ok := byModel[key]
		if !ok {
			m = &ModelUsage{Provider: rec.Provider, Model: rec.Model}
			byModel[key] = m
		}
		m.RequestCount++
		m.InputTokens += int64(rec.InputTokens)
		m.OutputTokens += int64(rec.OutputTokens)
		m.CacheWriteTokens += int64(rec.CacheWriteTokens)
		m.CacheReadTokens += int64(rec.CacheReadTokens)
		m.CostUSD += rec.CostUSD
	}
	for _, m := range byModel {
		sum.Models = append(sum.Models, *m)
		sum.Totals.RequestCount += m.RequestCount
		sum.Totals.InputTokens += m.InputTokens
		sum.Totals.OutputTokens += m.OutputTokens
		sum.Totals.CacheWriteTokens += m.CacheWriteTokens
		sum.Totals.CacheReadTokens += m.CacheReadTokens
		sum.Totals.CostUSD += m.CostUSD
	}
	return sum
}

// SummarizeJob aggregates in-memory records recorded for jobID.
func (s *MemorySummarizer) SummarizeJob(_ context.Context, jobID string) (UsageSummary, error) {
	return s.summarize(func(r UsageRecord) string { return r.JobID }, jobID), nil
}

// SummarizeOrg aggregates in-memory records recorded for orgID.
func (s *MemorySummarizer) SummarizeOrg(_ context.Context, orgID string) (UsageSummary, error) {
	return s.summarize(func(r UsageRecord) string { return r.OrgID }, orgID), nil
}

var _ Summarizer = (*MemorySummarizer)(nil)
