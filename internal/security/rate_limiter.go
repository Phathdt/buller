package security

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// TokenBucketLimiter enforces per-jti request rate limits using a token bucket
// algorithm. One limiter is created per jti on first use; stale entries are
// removed by Cleanup once the token's expiry has passed.
type TokenBucketLimiter struct {
	mu      sync.Mutex
	buckets map[string]*jtiEntry
	rateVal rate.Limit
	burst   int
}

type jtiEntry struct {
	limiter   *rate.Limiter
	expiresAt time.Time
}

// NewTokenBucketLimiter creates a limiter with the given per-second rate and
// burst ceiling. Typical production values: rate=10, burst=20.
func NewTokenBucketLimiter(ratePerSec float64, burst int) *TokenBucketLimiter {
	return &TokenBucketLimiter{
		buckets: make(map[string]*jtiEntry),
		rateVal: rate.Limit(ratePerSec),
		burst:   burst,
	}
}

// Allow returns true if the request identified by jti is within the rate limit.
// expiresAt is the token's ExpiresAt time, used to schedule eviction of the
// entry. If jti is empty, Allow always returns true.
func (l *TokenBucketLimiter) Allow(jti string, expiresAt time.Time) bool {
	if jti == "" {
		return true
	}
	l.mu.Lock()
	entry, ok := l.buckets[jti]
	if !ok {
		entry = &jtiEntry{
			limiter:   rate.NewLimiter(l.rateVal, l.burst),
			expiresAt: expiresAt,
		}
		l.buckets[jti] = entry
	}
	lim := entry.limiter
	l.mu.Unlock()

	return lim.Allow()
}

// Cleanup removes entries whose token has already expired. Call periodically
// (e.g. every 5 minutes) from a background goroutine to prevent unbounded
// memory growth.
func (l *TokenBucketLimiter) Cleanup() {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for jti, entry := range l.buckets {
		if !entry.expiresAt.IsZero() && entry.expiresAt.Before(now) {
			delete(l.buckets, jti)
		}
	}
}

// Len returns the current number of tracked entries. Intended for tests and
// metrics only.
func (l *TokenBucketLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
