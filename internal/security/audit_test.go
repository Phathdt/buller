package security

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestZerologAuditLogger_LogsRequiredFields(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	a := NewZerologAuditLogger(logger)

	a.Log(AuditEvent{
		TraceID:     "trace-1",
		JobID:       "job-1",
		OrgID:       "org-1",
		Provider:    "anthropic",
		Model:       "claude-sonnet-5-5",
		RequestType: "llm",
		StatusCode:  200,
		LatencyMs:   42,
		Timestamp:   time.Now(),
	})

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "trace-1", entry["trace_id"])
	require.Equal(t, "job-1", entry["job_id"])
	require.Equal(t, "org-1", entry["org_id"])
	require.Equal(t, "anthropic", entry["provider"])
	require.Equal(t, "claude-sonnet-5-5", entry["model"])
	require.Equal(t, "llm", entry["request_type"])
	require.EqualValues(t, 200, entry["status_code"])
	require.EqualValues(t, 42, entry["latency_ms"])
	require.Equal(t, false, entry["blocked"])
	require.Equal(t, "audit", entry["message"])
}

func TestZerologAuditLogger_BlockedEvent(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	a := NewZerologAuditLogger(logger)

	a.Log(AuditEvent{
		TraceID:     "trace-block",
		JobID:       "job-2",
		RequestType: "llm",
		Blocked:     true,
		BlockReason: "ssrf: blocked IP address in range 10.0.0.0/8",
		StatusCode:  403,
		Timestamp:   time.Now(),
	})

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, true, entry["blocked"])
	require.Equal(t, "ssrf: blocked IP address in range 10.0.0.0/8", entry["block_reason"])
}

func TestZerologAuditLogger_NoSecretFields(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	a := NewZerologAuditLogger(logger)

	a.Log(AuditEvent{
		TraceID:     "trace-nosensitive",
		JobID:       "job-3",
		RequestType: "mcp",
		StatusCode:  200,
		Timestamp:   time.Now(),
	})

	raw := buf.String()
	// These substrings must never appear in audit output.
	require.NotContains(t, raw, "api_key")
	require.NotContains(t, raw, "jwt")
	require.NotContains(t, raw, "bearer")
	require.NotContains(t, raw, "authorization")
	require.NotContains(t, raw, "password")
}

func TestZerologAuditLogger_MCPToolCallFields(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	a := NewZerologAuditLogger(logger)

	a.Log(AuditEvent{
		TraceID:     "trace-mcp",
		JobID:       "job-4",
		RequestType: "mcp",
		Provider:    "github",
		ToolName:    "get_file_contents",
		StatusCode:  200,
		LatencyMs:   15,
		Timestamp:   time.Now(),
	})

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	require.Equal(t, "get_file_contents", entry["tool_name"])
	require.Equal(t, "github", entry["provider"])
}

func TestZerologAuditLogger_FillsTimestampWhenZero(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	a := NewZerologAuditLogger(logger)

	// Truncate to second because zerolog emits RFC3339 (second precision).
	before := time.Now().Truncate(time.Second)
	a.Log(AuditEvent{TraceID: "ts-zero", RequestType: "health", StatusCode: 200})
	after := time.Now().Add(time.Second)

	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	raw, ok := entry["ts"]
	require.True(t, ok, "ts field must be present")
	tsStr, ok := raw.(string)
	require.True(t, ok)
	ts, err := time.Parse(time.RFC3339, tsStr)
	require.NoError(t, err)
	require.False(t, ts.Before(before), "timestamp must not be before log call")
	require.False(t, ts.After(after), "timestamp must not be far in the future")
}

func TestInMemoryAuditLog_StoresAndRetrieves(t *testing.T) {
	log := NewInMemoryAuditLog()
	log.Log(AuditEvent{TraceID: "t1", JobID: "j1", RequestType: "llm", StatusCode: 200})
	log.Log(AuditEvent{TraceID: "t2", JobID: "j2", RequestType: "mcp", StatusCode: 200})

	events := log.Events()
	require.Len(t, events, 2)
	require.Equal(t, "t1", events[0].TraceID)
	require.Equal(t, "t2", events[1].TraceID)
}

func TestInMemoryAuditLog_EventsIsSnapshot(t *testing.T) {
	log := NewInMemoryAuditLog()
	log.Log(AuditEvent{TraceID: "snap"})

	snap1 := log.Events()
	log.Log(AuditEvent{TraceID: "snap2"})
	snap2 := log.Events()

	require.Len(t, snap1, 1)
	require.Len(t, snap2, 2)
}
