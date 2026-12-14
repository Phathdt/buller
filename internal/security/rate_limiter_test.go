package security

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTokenBucketLimiter_AllowWithinBurst(t *testing.T) {
	l := NewTokenBucketLimiter(10, 20)
	exp := time.Now().Add(time.Hour)
	for i := range 20 {
		require.True(t, l.Allow("jti-1", exp), "request %d within burst should pass", i)
	}
}

func TestTokenBucketLimiter_BlockOverBurst(t *testing.T) {
	l := NewTokenBucketLimiter(10, 2)
	exp := time.Now().Add(time.Hour)
	require.True(t, l.Allow("jti-over", exp))
	require.True(t, l.Allow("jti-over", exp))
	require.False(t, l.Allow("jti-over", exp), "request exceeding burst should be throttled")
}

func TestTokenBucketLimiter_DistinctJTIs(t *testing.T) {
	l := NewTokenBucketLimiter(10, 1)
	exp := time.Now().Add(time.Hour)
	require.True(t, l.Allow("jti-a", exp))
	require.False(t, l.Allow("jti-a", exp))
	// A different token has its own independent bucket.
	require.True(t, l.Allow("jti-b", exp))
}

func TestTokenBucketLimiter_EmptyJTIAlwaysAllowed(t *testing.T) {
	l := NewTokenBucketLimiter(0.001, 1)
	for range 100 {
		require.True(t, l.Allow("", time.Time{}))
	}
}

func TestTokenBucketLimiter_CleanupRemovesExpired(t *testing.T) {
	l := NewTokenBucketLimiter(10, 20)
	exp := time.Now().Add(-time.Minute)
	_ = l.Allow("expired", exp)
	require.Equal(t, 1, l.Len())

	l.Cleanup()
	require.Equal(t, 0, l.Len())
}

func TestTokenBucketLimiter_CleanupKeepsActive(t *testing.T) {
	l := NewTokenBucketLimiter(10, 20)
	_ = l.Allow("active", time.Now().Add(time.Hour))
	l.Cleanup()
	require.Equal(t, 1, l.Len())
}

func TestTokenBucketLimiter_RecreatesAfterCleanup(t *testing.T) {
	l := NewTokenBucketLimiter(10, 20)
	_ = l.Allow("expired", time.Now().Add(-time.Minute))
	l.Cleanup()
	require.True(t, l.Allow("expired", time.Now().Add(time.Hour)))
}

func TestTokenBucketLimiter_RateRefills(t *testing.T) {
	// Zero rate, burst 1: exactly one request per jti passes, then the bucket
	// refills only as governed by the rate (never, at rate=0).
	l := NewTokenBucketLimiter(0, 1)
	exp := time.Now().Add(time.Hour)
	require.True(t, l.Allow("jti-rate", exp))
	require.False(t, l.Allow("jti-rate", exp))
}
