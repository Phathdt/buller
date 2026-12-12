package security

import (
	"sync"
	"time"

	"github.com/rs/zerolog"
)

// AuditEvent is a single structured entry emitted for every gateway request.
// Fields must never carry JWT values, API keys, tokens, or raw
// request/response bodies.
type AuditEvent struct {
	TraceID     string
	JobID       string
	OrgID       string
	Provider    string
	Model       string
	RequestType string // "llm", "mcp", or "health"
	ToolName    string // populated for MCP tool calls
	StatusCode  int
	LatencyMs   int64
	Blocked     bool
	BlockReason string
	Timestamp   time.Time
}

// AuditLogger emits structured audit events.
type AuditLogger interface {
	Log(event AuditEvent)
}

// ZerologAuditLogger writes audit events to a zerolog.Logger. It never logs
// fields that may contain secrets.
type ZerologAuditLogger struct {
	logger zerolog.Logger
}

// NewZerologAuditLogger creates an AuditLogger backed by the provided zerolog
// logger. The caller is responsible for configuring the underlying writer.
func NewZerologAuditLogger(logger zerolog.Logger) *ZerologAuditLogger {
	return &ZerologAuditLogger{
		logger: logger.With().Str("component", "audit").Logger(),
	}
}

// Log emits an audit event. Fields with zero values are omitted from the
// output to keep log lines concise.
func (a *ZerologAuditLogger) Log(event AuditEvent) {
	ts := event.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}

	e := a.logger.Info().
		Time("ts", ts).
		Str("trace_id", event.TraceID).
		Str("job_id", event.JobID).
		Str("org_id", event.OrgID).
		Str("request_type", event.RequestType).
		Int("status_code", event.StatusCode).
		Int64("latency_ms", event.LatencyMs).
		Bool("blocked", event.Blocked)

	if event.Provider != "" {
		e = e.Str("provider", event.Provider)
	}
	if event.Model != "" {
		e = e.Str("model", event.Model)
	}
	if event.ToolName != "" {
		e = e.Str("tool_name", event.ToolName)
	}
	if event.Blocked && event.BlockReason != "" {
		e = e.Str("block_reason", event.BlockReason)
	}

	e.Msg("audit")
}

// InMemoryAuditLog stores events in memory. Intended for Epic 5; a persistent
// implementation replaces it in Epic 6.
type InMemoryAuditLog struct {
	mu     sync.Mutex
	events []AuditEvent
}

// NewInMemoryAuditLog creates an in-memory audit log.
func NewInMemoryAuditLog() *InMemoryAuditLog {
	return &InMemoryAuditLog{}
}

// Log appends the event to the in-memory store.
func (m *InMemoryAuditLog) Log(event AuditEvent) {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
}

// Events returns a snapshot of all stored events. Each call returns a new
// slice so the caller cannot mutate the internal state.
func (m *InMemoryAuditLog) Events() []AuditEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]AuditEvent, len(m.events))
	copy(out, m.events)
	return out
}
