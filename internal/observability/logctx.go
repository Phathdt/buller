package observability

import (
	"context"

	"github.com/rs/zerolog"
)

// Context keys for structured log correlation. Unexported struct types prevent
// collisions with context values set by other packages.
type traceIDKey struct{}

type jobIDKey struct{}

// WithTraceID returns a child context carrying traceID. An empty traceID is
// ignored so callers can pass-through optional values without branching.
func WithTraceID(ctx context.Context, traceID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if traceID == "" {
		return ctx
	}
	return context.WithValue(ctx, traceIDKey{}, traceID)
}

// WithJobID returns a child context carrying jobID. An empty jobID is ignored.
func WithJobID(ctx context.Context, jobID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if jobID == "" {
		return ctx
	}
	return context.WithValue(ctx, jobIDKey{}, jobID)
}

// TraceID returns the trace_id stored in ctx, or "" when absent.
func TraceID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(traceIDKey{}).(string); ok {
		return v
	}
	return ""
}

// JobID returns the job_id stored in ctx, or "" when absent.
func JobID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(jobIDKey{}).(string); ok {
		return v
	}
	return ""
}

// FromContext returns base enriched with trace_id and job_id fields for every
// value present in ctx. Absent fields are simply omitted, so the returned
// logger never emits empty correlation fields.
func FromContext(ctx context.Context, base zerolog.Logger) zerolog.Logger {
	if ctx == nil {
		return base
	}
	evt := base.With()
	if traceID := TraceID(ctx); traceID != "" {
		evt = evt.Str("trace_id", traceID)
	}
	if jobID := JobID(ctx); jobID != "" {
		evt = evt.Str("job_id", jobID)
	}
	return evt.Logger()
}
