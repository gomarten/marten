package marten

import (
	"net/http"
	"slices"
	"strings"
)

// Group represents a route group with shared prefix and middleware.
type Group struct {
	prefix     string
	middleware []Middleware
	router     *Router
}

// Group creates a new route group with the given prefix.
func (r *Router) Group(prefix string, mw ...Middleware) *Group {
	// Normalize prefix: remove trailing slash
	if len(prefix) > 1 && strings.HasSuffix(prefix, "/") {
		prefix = strings.TrimSuffix(prefix, "/")
	}
	return &Group{
		prefix:     prefix,
		middleware: mw,
		router:     r,
	}
}

// Use adds middleware to the group.
func (g *Group) Use(mw ...Middleware) {
	g.middleware = append(g.middleware, mw...)
}

// Group creates a nested group.
func (g *Group) Group(prefix string, mw ...Middleware) *Group {
	// Normalize prefix: remove trailing slash
	if len(prefix) > 1 && strings.HasSuffix(prefix, "/") {
		prefix = strings.TrimSuffix(prefix, "/")
	}
	return &Group{
		prefix: g.prefix + prefix,
		// Each child owns its slice so registering a sibling cannot change it.
		middleware: slices.Concat(g.middleware, mw),
		router:     g.router,
	}
}

// Handle registers a route within the group.
func (g *Group) Handle(method, path string, h Handler, mw ...Middleware) {
	combined := slices.Concat(g.middleware, mw)

	// Ensure path starts with / when combining with prefix
	fullPath := g.prefix + path
	if !strings.HasPrefix(path, "/") && g.prefix != "" {
		fullPath = g.prefix + "/" + path
	}

	g.router.Handle(method, fullPath, h, combined...)
}

// GET registers a GET route within the group.
func (g *Group) GET(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodGet, path, h, mw...)
}

// POST registers a POST route within the group.
func (g *Group) POST(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodPost, path, h, mw...)
}

// PUT registers a PUT route within the group.
func (g *Group) PUT(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodPut, path, h, mw...)
}

// DELETE registers a DELETE route within the group.
func (g *Group) DELETE(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodDelete, path, h, mw...)
}

// PATCH registers a PATCH route within the group.
func (g *Group) PATCH(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodPatch, path, h, mw...)
}

// HEAD registers a HEAD route within the group.
func (g *Group) HEAD(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodHead, path, h, mw...)
}

// OPTIONS registers an OPTIONS route within the group.
func (g *Group) OPTIONS(path string, h Handler, mw ...Middleware) {
	g.Handle(http.MethodOptions, path, h, mw...)
}
