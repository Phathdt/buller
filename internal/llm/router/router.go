// Package router maps model aliases to upstream provider routes.
package router

import (
	"encoding/json"
	"fmt"
	"maps"
	"sync"
)

// Route describes where a model request should be proxied.
type Route struct {
	Provider string // provider alias, e.g. "anthropic"
	Model    string // upstream model name, e.g. "claude-sonnet-5-5"
}

// defaultRoutes are the built-in model aliases available without any config.
var defaultRoutes = map[string]Route{
	"claude-sonnet-5-5": {Provider: "anthropic", Model: "claude-sonnet-5-5"},
	"claude-opus-5-5":   {Provider: "anthropic", Model: "claude-opus-5-5"},
	"claude-haiku-5-5":  {Provider: "anthropic", Model: "claude-haiku-5-5"},
	"claude-fable-5-2":  {Provider: "anthropic", Model: "claude-fable-5-2"},
}

// ModelRouter resolves model aliases to routes.
// The routes map can be replaced at runtime by the config syncer, so access is
// guarded by a RWMutex: Resolve takes the read lock, SetRoutes the write lock.
type ModelRouter struct {
	mu     sync.RWMutex
	routes map[string]Route
}

// New returns a ModelRouter seeded with the default built-in routes.
func New() *ModelRouter {
	routes := make(map[string]Route, len(defaultRoutes))
	maps.Copy(routes, defaultRoutes)
	return &ModelRouter{routes: routes}
}

// NewWithRoutes returns a ModelRouter seeded with the defaults plus the given
// extra routes, which override defaults on alias collision.
func NewWithRoutes(extra map[string]Route) *ModelRouter {
	r := New()
	r.mu.Lock()
	maps.Copy(r.routes, extra)
	r.mu.Unlock()
	return r
}

// Resolve returns the Route registered for the given alias.
func (r *ModelRouter) Resolve(alias string) (Route, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	route, ok := r.routes[alias]
	if !ok {
		return Route{}, fmt.Errorf("router: unknown model alias %q", alias)
	}
	return route, nil
}

// SetRoutes replaces the route table with the given map merged over the
// built-in defaults; aliases absent from routes keep their default route.
// It is called by the config syncer after a successful Control Plane pull.
func (r *ModelRouter) SetRoutes(routes map[string]Route) {
	next := make(map[string]Route, len(defaultRoutes)+len(routes))
	maps.Copy(next, defaultRoutes)
	maps.Copy(next, routes)

	r.mu.Lock()
	r.routes = next
	r.mu.Unlock()
}

// Snapshot returns a copy of the current route table, including defaults.
func (r *ModelRouter) Snapshot() map[string]Route {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]Route, len(r.routes))
	maps.Copy(out, r.routes)
	return out
}

// ParseModelRoutes decodes a JSON alias → {provider, model} map, as supplied
// via EDGE_MODEL_ROUTES. Each entry maps a public alias callers request to
// the upstream provider and model name the gateway forwards. Example:
//
//	{"claude-sonnet-5-5":{"provider":"anthropic","model":"my-sonnet"}}
//
// An empty input yields an empty (non-nil) map.
func ParseModelRoutes(raw string) (map[string]Route, error) {
	out := map[string]Route{}
	if raw == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("router: parse model routes: %w", err)
	}
	for alias, route := range out {
		if route.Provider == "" || route.Model == "" {
			return nil, fmt.Errorf("router: route for alias %q must set both provider and model", alias)
		}
	}
	return out, nil
}
