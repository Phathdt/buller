// Package router maps model aliases to upstream provider routes.
package router

import (
	"fmt"
	"maps"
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
type ModelRouter struct {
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
	maps.Copy(r.routes, extra)
	return r
}

// Resolve returns the Route registered for the given alias.
func (r *ModelRouter) Resolve(alias string) (Route, error) {
	route, ok := r.routes[alias]
	if !ok {
		return Route{}, fmt.Errorf("router: unknown model alias %q", alias)
	}
	return route, nil
}
