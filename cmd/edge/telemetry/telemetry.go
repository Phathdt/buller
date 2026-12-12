package telemetry

import (
	"sync"
	"sync/atomic"
	"time"
)

// Recorder records HTTP request metrics.
type Recorder interface {
	RecordRequest(method, path string, statusCode int, duration time.Duration)
}

// InMemoryRecorder accumulates request metrics in memory using atomic counters
// for the total count and a mutex-protected slice for duration samples.
type InMemoryRecorder struct {
	totalRequests atomic.Int64
	mu            sync.Mutex
	durations     []time.Duration
}

// NewInMemoryRecorder creates an InMemoryRecorder ready for use.
func NewInMemoryRecorder() *InMemoryRecorder {
	return &InMemoryRecorder{}
}

// RecordRequest records one HTTP request observation.
func (r *InMemoryRecorder) RecordRequest(method, path string, statusCode int, duration time.Duration) {
	r.totalRequests.Add(1)
	r.mu.Lock()
	r.durations = append(r.durations, duration)
	r.mu.Unlock()
}
