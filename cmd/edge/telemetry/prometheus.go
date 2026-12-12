package telemetry

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// PrometheusRecorder implements Recorder and also exposes an HTTP handler for
// /metrics. Use NewPrometheusRecorder with a custom registry so tests can
// create isolated registries without affecting the global default.
type PrometheusRecorder struct {
	registry prometheus.Registerer
	gatherer prometheus.Gatherer

	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
}

// NewPrometheusRecorder creates a PrometheusRecorder that registers its metrics
// with reg. Pass prometheus.NewRegistry() for test isolation or
// prometheus.DefaultRegisterer for production use.
func NewPrometheusRecorder(reg prometheus.Registerer, gath prometheus.Gatherer) *PrometheusRecorder {
	httpRequests := prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "edge_http_requests_total",
			Help: "Total number of HTTP requests handled by the edge gateway.",
		},
		[]string{"method", "path", "status"},
	)
	httpDuration := prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "edge_http_request_duration_seconds",
			Help:    "HTTP request latency histogram for the edge gateway.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "path"},
	)

	reg.MustRegister(httpRequests, httpDuration)

	return &PrometheusRecorder{
		registry:     reg,
		gatherer:     gath,
		httpRequests: httpRequests,
		httpDuration: httpDuration,
	}
}

// RecordRequest implements Recorder.
func (p *PrometheusRecorder) RecordRequest(method, path string, statusCode int, duration time.Duration) {
	status := strconv.Itoa(statusCode)
	p.httpRequests.WithLabelValues(method, path, status).Inc()
	p.httpDuration.WithLabelValues(method, path).Observe(duration.Seconds())
}

// Handler returns an http.Handler that serves Prometheus metrics output for
// the registry this recorder was constructed with.
func (p *PrometheusRecorder) Handler() http.Handler {
	return promhttp.HandlerFor(p.gatherer, promhttp.HandlerOpts{})
}
