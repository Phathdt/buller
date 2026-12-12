package telemetry_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/phathdt/buller/cmd/edge/telemetry"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRegistry() (*prometheus.Registry, prometheus.Registerer, prometheus.Gatherer) {
	reg := prometheus.NewRegistry()
	return reg, reg, reg
}

func TestPrometheusRecorder_RecordRequest(t *testing.T) {
	_, reg, gath := newTestRegistry()
	r := telemetry.NewPrometheusRecorder(reg, gath)

	r.RecordRequest("GET", "/health", 200, 5*time.Millisecond)
	r.RecordRequest("POST", "/v1/chat/completions", 503, 120*time.Millisecond)

	mfs, err := gath.Gather()
	require.NoError(t, err)

	nameSet := map[string]bool{}
	for _, mf := range mfs {
		nameSet[mf.GetName()] = true
	}

	assert.True(t, nameSet["edge_http_requests_total"], "edge_http_requests_total must be present")
	assert.True(t, nameSet["edge_http_request_duration_seconds"], "edge_http_request_duration_seconds must be present")
}

func TestPrometheusRecorder_Handler(t *testing.T) {
	_, reg, gath := newTestRegistry()
	r := telemetry.NewPrometheusRecorder(reg, gath)

	r.RecordRequest("GET", "/ping", 200, 1*time.Millisecond)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "edge_http_requests_total")
	assert.Contains(t, body, `method="GET"`)
}

func TestPrometheusRecorder_ImplementsRecorder(t *testing.T) {
	_, reg, gath := newTestRegistry()
	var _ telemetry.Recorder = telemetry.NewPrometheusRecorder(reg, gath)
}
