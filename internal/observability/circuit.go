// Package observability provides cross-cutting runtime observability helpers
// for the Edge Gateway: per-provider circuit breakers and structured log
// correlation (trace_id / job_id) carried through context.
package observability

import (
	"sync"
	"time"
)

// State enumerates circuit breaker states. The numeric values match the
// edge_breaker_state Prometheus gauge mapping (0=closed, 1=half-open, 2=open).
type State int

const (
	// StateClosed means requests flow normally to the upstream.
	StateClosed State = iota
	// StateHalfOpen means a single probe request is allowed through to test
	// whether the upstream has recovered.
	StateHalfOpen
	// StateOpen means all requests are rejected immediately without hitting
	// the upstream.
	StateOpen
)

// String implements fmt.Stringer for log-friendly output.
func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateHalfOpen:
		return "half-open"
	case StateOpen:
		return "open"
	default:
		return "unknown"
	}
}

// BreakerConfig tunes a CircuitBreaker. Zero values are replaced by defaults
// from DefaultBreakerConfig.
type BreakerConfig struct {
	// ErrorThreshold is the number of consecutive upstream failures that trip
	// the breaker from Closed to Open. Default 5.
	ErrorThreshold int
	// SuccessThreshold is the number of consecutive probe successes required
	// in HalfOpen before the breaker closes again. Default 2.
	SuccessThreshold int
	// OpenTimeout is how long the breaker stays Open before allowing one
	// half-open probe. Default 30s.
	OpenTimeout time.Duration
}

// DefaultBreakerConfig returns the production defaults for BreakerConfig.
func DefaultBreakerConfig() BreakerConfig {
	return BreakerConfig{
		ErrorThreshold:   5,
		SuccessThreshold: 2,
		OpenTimeout:      30 * time.Second,
	}
}

// withDefaults fills non-positive fields from DefaultBreakerConfig.
func (c BreakerConfig) withDefaults() BreakerConfig {
	d := DefaultBreakerConfig()
	if c.ErrorThreshold <= 0 {
		c.ErrorThreshold = d.ErrorThreshold
	}
	if c.SuccessThreshold <= 0 {
		c.SuccessThreshold = d.SuccessThreshold
	}
	if c.OpenTimeout <= 0 {
		c.OpenTimeout = d.OpenTimeout
	}
	return c
}

// Breaker is the circuit breaker contract used by gateways before proxying to
// an upstream provider.
type Breaker interface {
	// Allow reports whether a request may proceed to the upstream. When the
	// breaker is Open it returns false until the cooldown elapses, after which
	// exactly one probe is admitted (HalfOpen).
	Allow() bool
	// RecordSuccess reports a successful upstream call.
	RecordSuccess()
	// RecordFailure reports a failed upstream call.
	RecordFailure()
	// State returns the current breaker state.
	State() State
}

// CircuitBreaker is a per-provider circuit breaker with Closed → Open →
// HalfOpen transitions. It is safe for concurrent use.
type CircuitBreaker struct {
	mu  sync.Mutex
	cfg BreakerConfig

	state State
	// failures counts consecutive failures while Closed.
	failures int
	// successes counts consecutive probe successes while HalfOpen.
	successes int
	// openedAt is when the breaker entered its current Open period.
	openedAt time.Time
	// probeInFlight is true while the single HalfOpen probe is outstanding.
	probeInFlight bool

	// onStateChange, when set, is invoked after every state transition as
	// onStateChange(from, to). It runs while b.mu is held, so implementations
	// must not call back into this breaker.
	onStateChange func(from, to State)
	// now allows tests to fake the clock.
	now func() time.Time
}

// NewCircuitBreaker creates a standalone breaker with cfg (zero fields
// defaulted). State-change observers are only available via
// NewProviderBreakerMap.
func NewCircuitBreaker(cfg BreakerConfig) *CircuitBreaker {
	return &CircuitBreaker{
		cfg: cfg.withDefaults(),
		now: time.Now,
	}
}

// SetNow replaces the internal clock function. It is intended for use in tests
// to advance time without real sleeps. Do not call it after the breaker is in
// active use by multiple goroutines.
func (b *CircuitBreaker) SetNow(fn func() time.Time) {
	b.now = fn
}

// Allow implements Breaker.
func (b *CircuitBreaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateClosed:
		return true
	case StateOpen:
		if b.now().Sub(b.openedAt) >= b.cfg.OpenTimeout {
			// Cooldown elapsed: admit exactly one probe.
			b.transition(StateHalfOpen)
			b.probeInFlight = true
			return true
		}
		return false
	default: // StateHalfOpen
		if b.probeInFlight {
			// The single probe is still outstanding; reject everything else.
			return false
		}
		// A completed probe that did not resolve the state (its failure
		// transitioned back to Open and another cooldown elapsed) — admit the
		// next probe.
		if b.now().Sub(b.openedAt) >= b.cfg.OpenTimeout {
			b.probeInFlight = true
			return true
		}
		return false
	}
}

// RecordSuccess implements Breaker.
func (b *CircuitBreaker) RecordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateHalfOpen:
		b.probeInFlight = false
		b.successes++
		if b.successes >= b.cfg.SuccessThreshold {
			b.transition(StateClosed)
		}
	default:
		// Healthy call while Closed: reset the consecutive-failure streak.
		b.failures = 0
	}
}

// RecordFailure implements Breaker.
func (b *CircuitBreaker) RecordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateHalfOpen:
		b.probeInFlight = false
		b.transition(StateOpen)
	case StateClosed:
		b.failures++
		if b.failures >= b.cfg.ErrorThreshold {
			b.transition(StateOpen)
		}
	default: // StateOpen: a late failure restarts the cooldown window.
		b.openedAt = b.now()
	}
}

// State implements Breaker.
func (b *CircuitBreaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// transition moves the breaker to the target state, resets per-state
// counters, and fires the state-change observer. The caller must hold b.mu.
func (b *CircuitBreaker) transition(target State) {
	from := b.state
	if from == target {
		return
	}

	switch target {
	case StateClosed:
		b.failures = 0
		b.successes = 0
		b.probeInFlight = false
	case StateOpen:
		b.openedAt = b.now()
		b.successes = 0
		b.probeInFlight = false
	case StateHalfOpen:
		b.successes = 0
	}
	b.state = target

	if b.onStateChange != nil {
		b.onStateChange(from, target)
	}
}

// ProviderBreakerMap manages one Breaker per upstream provider name. It is
// safe for concurrent use.
type ProviderBreakerMap struct {
	mu       sync.Mutex
	cfg      BreakerConfig
	breakers map[string]*CircuitBreaker
	// onStateChange is invoked as onStateChange(provider, from, to) after
	// every state transition of any provider breaker in the map.
	onStateChange func(provider string, from, to State)
}

// NewProviderBreakerMap creates a breaker map using cfg for every provider.
func NewProviderBreakerMap(cfg BreakerConfig) *ProviderBreakerMap {
	return &ProviderBreakerMap{
		cfg:      cfg.withDefaults(),
		breakers: make(map[string]*CircuitBreaker),
	}
}

// SetStateChangeObserver registers a callback invoked after every breaker
// state transition. It must be called before any Breaker lookup so no
// transition is missed.
func (m *ProviderBreakerMap) SetStateChangeObserver(fn func(provider string, from, to State)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStateChange = fn
}

// Breaker returns (creating on first use) the breaker for provider.
func (m *ProviderBreakerMap) Breaker(provider string) Breaker {
	m.mu.Lock()
	defer m.mu.Unlock()

	if b, ok := m.breakers[provider]; ok {
		return b
	}
	b := &CircuitBreaker{
		cfg: m.cfg,
		now: time.Now,
	}
	b.onStateChange = func(from, to State) { m.notify(provider, from, to) }
	m.breakers[provider] = b
	return b
}

// State returns the current state of the provider's breaker, creating it on
// first use (StateClosed for unknown providers).
func (m *ProviderBreakerMap) State(provider string) State {
	return m.Breaker(provider).State()
}

// notify fans one breaker's transition out to the map-level observer. It runs
// while the breaker's own mutex is held, so the observer must not call back
// into the same breaker.
func (m *ProviderBreakerMap) notify(provider string, from, to State) {
	m.mu.Lock()
	fn := m.onStateChange
	m.mu.Unlock()
	if fn != nil {
		fn(provider, from, to)
	}
}
