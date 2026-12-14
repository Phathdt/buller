package server

import (
	"net/http"

	"github.com/gofiber/fiber/v3/middleware/adaptor"
)

// RegisterMetrics mounts a GET route at path that serves Prometheus metrics
// output via the adaptor. It is called after server.New and before Start.
// The route stays unauthenticated because the auth middleware skips /metrics;
// a custom metrics path therefore also requires updating that skip list.
func (s *Server) RegisterMetrics(path string, h http.Handler) {
	s.app.Get(path, adaptor.HTTPHandler(h))
}
