package observability_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/phathdt/buller/internal/observability"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
)

func TestWithTraceIDAndJobID_RoundTrip(t *testing.T) {
	ctx := observability.WithTraceID(context.Background(), "trace-123")
	ctx = observability.WithJobID(ctx, "job-456")

	assert.Equal(t, "trace-123", observability.TraceID(ctx))
	assert.Equal(t, "job-456", observability.JobID(ctx))
}

func TestFromContext_EnrichesLogger(t *testing.T) {
	ctx := observability.WithTraceID(context.Background(), "trace-123")
	ctx = observability.WithJobID(ctx, "job-456")

	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	log := observability.FromContext(ctx, logger)
	log.Info().Msg("hello")

	out := buf.String()
	assert.Contains(t, out, "trace-123")
	assert.Contains(t, out, "job-456")
}

func TestFromContext_OmitsAbsentFields(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	log := observability.FromContext(context.Background(), logger)
	log.Info().Msg("hello")

	assert.NotContains(t, buf.String(), "trace_id")
	assert.NotContains(t, buf.String(), "job_id")
}

func TestWithEmptyValues_NoOp(t *testing.T) {
	ctx := observability.WithTraceID(context.Background(), "")
	ctx = observability.WithJobID(ctx, "")

	assert.Equal(t, "", observability.TraceID(ctx))
	assert.Equal(t, "", observability.JobID(ctx))
}

func TestNilContextSafety(t *testing.T) {
	assert.Equal(t, "", observability.TraceID(nil))
	assert.Equal(t, "", observability.JobID(nil))

	// FromContext with nil must not panic.
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	corr := observability.FromContext(nil, logger)
	corr.Info().Msg("ok")
	assert.Contains(t, buf.String(), "ok")
}
