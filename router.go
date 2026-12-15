package marten

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// node represents a node in the radix tree.
type node struct {
	path     string
	children []*node
	param    *node
	wildcard *node
	handlers map[string]routeHandler
	exact    [2]map[string]routeHandler
}

type routeHandler struct {
	handler    Handler
	middleware []Middleware
}

// Router handles HTTP routing with a radix tree.
type Router struct {
	root          *node
	middleware    []Middleware
	notFound      Handler
	trailingSlash TrailingSlashMode
}

// TrailingSlashMode defines how trailing slashes are handled.
type TrailingSlashMode int

const (
	// TrailingSlashIgnore treats /users and /users/ as the same (default)
	TrailingSlashIgnore TrailingSlashMode = iota
	// TrailingSlashRedirect redirects to the canonical path (301)
	TrailingSlashRedirect
	// TrailingSlashStrict treats /users and /users/ as different routes
	TrailingSlashStrict
)

// NewRouter creates a new router.
func NewRouter() *Router {
	return &Router{
		root: &node{},
		notFound: func(c *Ctx) error {
			_ = c.Text(http.StatusNotFound, "Not Found")
			return nil
		},
		trailingSlash: TrailingSlashIgnore,
	}
}

// SetTrailingSlash configures trailing slash handling.
func (r *Router) SetTrailingSlash(mode TrailingSlashMode) {
	r.trailingSlash = mode
}

// Use adds global middleware.
func (r *Router) Use(mw ...Middleware) {
	r.middleware = append(r.middleware, mw...)
}

// NotFound sets a custom 404 handler.
func (r *Router) NotFound(h Handler) {
	r.notFound = h
}

// Handle registers a route with optional route-specific middleware.
// Panics if a conflicting param route is detected (e.g., :id vs :name at same position).
func (r *Router) Handle(method, path string, h Handler, mw ...Middleware) {
	parts := splitPath(path)
	current := r.root

	for _, part := range parts {
		current = current.findOrCreateWithConflictCheck(part, path)
	}

	if current.handlers == nil {
		current.handlers = make(map[string]routeHandler)
	}
	// Keep the latest registration for normalized matching, and retain both
	// spellings for strict matching even if the mode changes after registration.
	entry := routeHandler{handler: h, middleware: mw}
	current.handlers[method] = entry
	slash := slashIndex(path)
	if current.exact[slash] == nil {
		current.exact[slash] = make(map[string]routeHandler)
	}
	current.exact[slash][method] = entry
}

// GET registers a GET route.
func (r *Router) GET(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodGet, path, h, mw...)
}

// POST registers a POST route.
func (r *Router) POST(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodPost, path, h, mw...)
}

// PUT registers a PUT route.
func (r *Router) PUT(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodPut, path, h, mw...)
}

// DELETE registers a DELETE route.
func (r *Router) DELETE(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodDelete, path, h, mw...)
}

// PATCH registers a PATCH route.
func (r *Router) PATCH(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodPatch, path, h, mw...)
}

// HEAD registers a HEAD route.
func (r *Router) HEAD(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodHead, path, h, mw...)
}

// OPTIONS registers an OPTIONS route.
func (r *Router) OPTIONS(path string, h Handler, mw ...Middleware) {
	r.Handle(http.MethodOptions, path, h, mw...)
}

// Routes returns all registered routes for debugging, sorted by path then method.
func (r *Router) Routes() []Route {
	var routes []Route
	r.collectRoutes(r.root, "", &routes)
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Path != routes[j].Path {
			return routes[i].Path < routes[j].Path
		}
		return routes[i].Method < routes[j].Method
	})
	return routes
}

// Route represents a registered route.
type Route struct {
	Method string
	Path   string
}

func (r *Router) collectRoutes(n *node, path string, routes *[]Route) {
	currentPath := path
	if n.path != "" {
		if path == "" || path == "/" {
			currentPath = "/" + n.path
		} else {
			currentPath = path + "/" + n.path
		}
	}

	// Root node (no path segment) maps to "/".
	if currentPath == "" {
		currentPath = "/"
	}

	if r.trailingSlash == TrailingSlashStrict {
		for slash, handlers := range n.exact {
			routePath := currentPath
			if slash == 1 && currentPath != "/" {
				routePath += "/"
			}
			for method := range handlers {
				*routes = append(*routes, Route{Method: method, Path: routePath})
			}
		}
	} else {
		for method := range n.handlers {
			*routes = append(*routes, Route{Method: method, Path: currentPath})
		}
	}

	for _, child := range n.children {
		r.collectRoutes(child, currentPath, routes)
	}
	if n.param != nil {
		r.collectRoutes(n.param, currentPath, routes)
	}
	if n.wildcard != nil {
		r.collectRoutes(n.wildcard, currentPath, routes)
	}
}

func (n *node) findOrCreateWithConflictCheck(segment, fullPath string) *node {
	if strings.HasPrefix(segment, "*") {
		if n.wildcard == nil {
			n.wildcard = &node{path: segment}
		}
		return n.wildcard
	}

	if strings.HasPrefix(segment, ":") {
		if n.param == nil {
			n.param = &node{path: segment}
		} else if n.param.path != segment {
			// Conflict: different param names at same position
			panic(fmt.Sprintf("route conflict: param '%s' conflicts with existing param '%s' in path '%s'",
				segment, n.param.path, fullPath))
		}
		return n.param
	}

	for _, child := range n.children {
		if child.path == segment {
			return child
		}
	}

	child := &node{path: segment}
	n.children = append(n.children, child)
	return child
}

func slashIndex(path string) int {
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		return 1
	}
	return 0
}

func (r *Router) routeHandlers(n *node, path string) map[string]routeHandler {
	if r.trailingSlash == TrailingSlashStrict {
		return n.exact[slashIndex(path)]
	}
	return n.handlers
}

func (r *Router) lookup(method string, path string, params map[string]string) (Handler, []Middleware, []string) {
	parts := splitPath(path)
	current := r.root

	for i, part := range parts {
		found := false

		for _, child := range current.children {
			if child.path == part {
				current = child
				found = true
				break
			}
		}

		if !found && current.param != nil {
			paramName := current.param.path[1:]
			params[paramName] = part
			current = current.param
			found = true
		}

		if !found && current.wildcard != nil {
			wildcardName := current.wildcard.path[1:]
			remaining := strings.Join(parts[i:], "/")
			params[wildcardName] = remaining
			current = current.wildcard
			break
		}

		if !found {
			return nil, nil, nil
		}
	}

	// Check if we have a handler at current node
	handlers := r.routeHandlers(current, path)
	if entry, ok := handlers[method]; ok {
		return entry.handler, entry.middleware, nil
	}

	// If no handler but we have a wildcard child, try matching with empty wildcard
	if current.wildcard != nil {
		wildcardName := current.wildcard.path[1:]
		params[wildcardName] = ""
		wildcardHandlers := r.routeHandlers(current.wildcard, path)
		if entry, ok := wildcardHandlers[method]; ok {
			return entry.handler, entry.middleware, nil
		}
		allowed := make([]string, 0, len(handlers)+len(wildcardHandlers))
		for m := range wildcardHandlers {
			if _, exists := handlers[m]; !exists {
				allowed = append(allowed, m)
			}
		}
		for m := range handlers {
			allowed = append(allowed, m)
		}
		sort.Strings(allowed)
		return nil, nil, allowed
	}

	// Path matched but method didn't - collect allowed methods
	if len(handlers) > 0 {
		allowed := make([]string, 0, len(handlers))
		for m := range handlers {
			allowed = append(allowed, m)
		}
		sort.Strings(allowed)
		return nil, nil, allowed
	}

	return nil, nil, nil
}

// lookupWithTrailingSlash tries to find a route, applying trailing slash policy.
// Returns: handler, middleware, allowed methods, redirect path (if should redirect)
func (r *Router) lookupWithTrailingSlash(method string, path string, params map[string]string) (Handler, []Middleware, []string, string) {
	h, mw, allowed := r.lookup(method, path, params)
	if r.trailingSlash == TrailingSlashRedirect && slashIndex(path) == 1 && (h != nil || len(allowed) > 0) {
		return nil, nil, nil, "/" + strings.Trim(path, "/")
	}
	return h, mw, allowed, ""
}

func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}
