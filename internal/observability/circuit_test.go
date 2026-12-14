package observability_test

import (
	"testing"
	"time"

	"github.com/phathdt/buller/internal/observability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func smallCfg() observability.BreakerConfig {
	return observability.BreakerConfig{
		ErrorThreshold:   3,
		SuccessThreshold: 2,
		OpenTimeout:      100 * time.Millisecond,
	}
}

// fakeClock returns a pointer to a time.Time so tests can advance it.
type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time { return f.t }

func newBreakerWithClock(cfg observability.BreakerConfig, clk *fakeClock) *observability.CircuitBreaker {
	b := observability.NewCircuitBreaker(cfg)
	b.SetNow(clk.now)
	return b
}

// TestCircuitBreaker_ClosedToOpen verifies that the breaker trips after
// ErrorThreshold consecutive failures.
func TestCircuitBreaker_ClosedToOpen(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	b := newBreakerWithClock(smallCfg(), clk)

	assert.Equal(t, observability.StateClosed, b.State())
	assert.True(t, b.Allow())

	for i := 0; i < 2; i++ {
		b.RecordFailure()
		assert.Equal(t, observability.StateClosed, b.State(), "should stay closed before threshold")
	}
	b.RecordFailure() // 3rd failure — trips to Open
	assert.Equal(t, observability.StateOpen, b.State())
	assert.False(t, b.Allow(), "open breaker must reject requests")
}

// TestCircuitBreaker_OpenToHalfOpen verifies the cooldown → half-open probe.
func TestCircuitBreaker_OpenToHalfOpen(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	b := newBreakerWithClock(smallCfg(), clk)

	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}
	require.Equal(t, observability.StateOpen, b.State())
	assert.False(t, b.Allow())

	// Advance past the cooldown.
	clk.t = clk.t.Add(200 * time.Millisecond)
	assert.True(t, b.Allow(), "first Allow() after cooldown should admit probe")
	assert.Equal(t, observability.StateHalfOpen, b.State())

	// Second Allow() while probe is in-flight must be rejected.
	assert.False(t, b.Allow(), "second Allow() while probe in-flight must be rejected")
}

// TestCircuitBreaker_HalfOpenRecovery verifies that SuccessThreshold successes
// close the breaker.
func TestCircuitBreaker_HalfOpenRecovery(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	b := newBreakerWithClock(smallCfg(), clk)

	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}
	clk.t = clk.t.Add(200 * time.Millisecond)
	b.Allow() // enter HalfOpen

	b.RecordSuccess()
	assert.Equal(t, observability.StateHalfOpen, b.State(), "one success not enough")

	// Need a second probe: advance clock and admit it.
	clk.t = clk.t.Add(200 * time.Millisecond)
	b.Allow()
	b.RecordSuccess()
	assert.Equal(t, observability.StateClosed, b.State(), "two successes should close the breaker")
}

// TestCircuitBreaker_HalfOpenFailureReopens verifies a failed probe reopens the breaker.
func TestCircuitBreaker_HalfOpenFailureReopens(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	b := newBreakerWithClock(smallCfg(), clk)

	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}
	clk.t = clk.t.Add(200 * time.Millisecond)
	b.Allow() // enter HalfOpen
	b.RecordFailure()
	assert.Equal(t, observability.StateOpen, b.State(), "failed probe must reopen the breaker")
}

// TestCircuitBreaker_SuccessResetFailureStreak verifies that a success while
// Closed resets the consecutive-failure counter.
func TestCircuitBreaker_SuccessResetFailureStreak(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	b := newBreakerWithClock(smallCfg(), clk)

	b.RecordFailure()
	b.RecordFailure()
	b.RecordSuccess() // reset streak
	b.RecordFailure()
	b.RecordFailure()
	// Only 2 failures after the reset — should still be closed.
	assert.Equal(t, observability.StateClosed, b.State())
}

// TestProviderBreakerMap_IsolatedPerProvider verifies that two providers have
// independent breakers.
func TestProviderBreakerMap_IsolatedPerProvider(t *testing.T) {
	m := observability.NewProviderBreakerMap(smallCfg())

	ba := m.Breaker("anthropic")
	bg := m.Breaker("github")

	for i := 0; i < 3; i++ {
		ba.RecordFailure()
	}
	assert.Equal(t, observability.StateOpen, ba.State())
	assert.Equal(t, observability.StateClosed, bg.State(), "github breaker must remain closed")
}

// TestProviderBreakerMap_StateChangeObserver verifies the observer fires on
// every transition.
func TestProviderBreakerMap_StateChangeObserver(t *testing.T) {
	m := observability.NewProviderBreakerMap(smallCfg())

	type event struct{ provider string; from, to observability.State }
	var events []event
	m.SetStateChangeObserver(func(provider string, from, to observability.State) {
		events = append(events, event{provider, from, to})
	})

	ba := m.Breaker("anthropic")
	for i := 0; i < 3; i++ {
		ba.RecordFailure()
	}

	require.Len(t, events, 1)
	assert.Equal(t, "anthropic", events[0].provider)
	assert.Equal(t, observability.StateClosed, events[0].from)
	assert.Equal(t, observability.StateOpen, events[0].to)
}
