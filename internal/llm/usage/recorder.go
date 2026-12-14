// Package usage records metadata about proxied LLM requests.
package usage

import "sync"

// UsageRecord captures metadata about a single proxied LLM request.
type UsageRecord struct {
	Provider         string
	Model            string
	InputTokens      int
	OutputTokens     int
	CacheWriteTokens int // cache_creation_input_tokens
	CacheReadTokens  int // cache_read_input_tokens
	CostUSD          float64
	LatencyMs        int64
	StatusCode       int
	JobID            string
	OrgID            string
}

// Recorder records LLM usage metadata after each proxied request.
type Recorder interface {
	Record(r UsageRecord)
}

// InMemoryRecorder stores records in memory (Epic 2 / testing).
// Epic 6 replaces it with a persistent implementation.
type InMemoryRecorder struct {
	mu      sync.Mutex
	records []UsageRecord
}

// NewInMemoryRecorder creates a ready InMemoryRecorder.
func NewInMemoryRecorder() *InMemoryRecorder {
	return &InMemoryRecorder{}
}

// Record appends one usage record.
func (r *InMemoryRecorder) Record(rec UsageRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, rec)
}

// Records returns a snapshot copy of all recorded entries.
func (r *InMemoryRecorder) Records() []UsageRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]UsageRecord, len(r.records))
	copy(out, r.records)
	return out
}
