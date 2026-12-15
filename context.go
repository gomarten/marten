package marten

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Ctx wraps a request with helpers for clean handler code.
type Ctx struct {
	Request        *http.Request
	Writer         http.ResponseWriter
	params         map[string]string
	store          map[string]any
	written        bool
	statusCode     int
	requestID      string
	trustedProxies []netip.Prefix
}

// Param returns a path parameter by name.
func (c *Ctx) Param(name string) string {
	return c.params[name]
}

// ParamInt returns a path parameter as int (0 if invalid).
func (c *Ctx) ParamInt(name string) int {
	v, _ := strconv.Atoi(c.params[name])
	return v
}

// ParamInt64 returns a path parameter as int64 (0 if invalid).
func (c *Ctx) ParamInt64(name string) int64 {
	v, _ := strconv.ParseInt(c.params[name], 10, 64)
	return v
}

// Query returns a query parameter by name.
func (c *Ctx) Query(name string) string {
	if c.Request.URL == nil {
		return ""
	}
	return c.Request.URL.Query().Get(name)
}

// QueryInt returns a query parameter as int (0 if invalid).
func (c *Ctx) QueryInt(name string) int {
	v, _ := strconv.Atoi(c.Query(name))
	return v
}

// QueryInt64 returns a query parameter as int64 (0 if invalid).
func (c *Ctx) QueryInt64(name string) int64 {
	v, _ := strconv.ParseInt(c.Query(name), 10, 64)
	return v
}

// QueryBool returns a query parameter as bool (false if invalid).
func (c *Ctx) QueryBool(name string) bool {
	v, _ := strconv.ParseBool(c.Query(name))
	return v
}

// QueryFloat64 returns a query parameter as float64 (0 if invalid).
func (c *Ctx) QueryFloat64(name string) float64 {
	v, _ := strconv.ParseFloat(c.Query(name), 64)
	return v
}

// QueryDefault returns a query parameter or default if empty.
func (c *Ctx) QueryDefault(name, def string) string {
	if v := c.Query(name); v != "" {
		return v
	}
	return def
}

// QueryValues returns all values for a query parameter.
func (c *Ctx) QueryValues(name string) []string {
	if c.Request.URL == nil {
		return nil
	}
	return c.Request.URL.Query()[name]
}

// Status sets the response status code.
func (c *Ctx) Status(code int) *Ctx {
	if !c.written {
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	return c
}

// StatusCode returns the response status code (0 if not yet written).
func (c *Ctx) StatusCode() int {
	return c.statusCode
}

// Text writes a plain text response.
func (c *Ctx) Text(code int, text string) error {
	if !c.written {
		c.Writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	_, err := c.Writer.Write([]byte(text))
	return err
}

// JSON writes a JSON response.
func (c *Ctx) JSON(code int, v any) error {
	if !c.written {
		c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	return json.NewEncoder(c.Writer).Encode(v)
}

// OK sends a 200 JSON response.
func (c *Ctx) OK(v any) error {
	return c.JSON(http.StatusOK, v)
}

// Created sends a 201 JSON response.
func (c *Ctx) Created(v any) error {
	return c.JSON(http.StatusCreated, v)
}

// Accepted sends a 202 JSON response (useful for async / queued operations).
func (c *Ctx) Accepted(v any) error {
	return c.JSON(http.StatusAccepted, v)
}

// NoContent sends a 204 response.
func (c *Ctx) NoContent() error {
	c.Status(http.StatusNoContent)
	return nil
}

// BadRequest sends a 400 JSON error response.
func (c *Ctx) BadRequest(message string) error {
	return c.JSON(http.StatusBadRequest, E(message))
}

// Unauthorized sends a 401 JSON error response.
func (c *Ctx) Unauthorized(message string) error {
	return c.JSON(http.StatusUnauthorized, E(message))
}

// Forbidden sends a 403 JSON error response.
func (c *Ctx) Forbidden(message string) error {
	return c.JSON(http.StatusForbidden, E(message))
}

// NotFound sends a 404 JSON error response.
func (c *Ctx) NotFound(message string) error {
	return c.JSON(http.StatusNotFound, E(message))
}

// ServerError sends a 500 JSON error response.
func (c *Ctx) ServerError(message string) error {
	return c.JSON(http.StatusInternalServerError, E(message))
}

// E creates a simple error response map.
func E(message string) map[string]string {
	return map[string]string{"error": message}
}

// M is a shorthand for map[string]any.
type M map[string]any

// Redirect sends a redirect response.
func (c *Ctx) Redirect(code int, url string) error {
	c.Writer.Header().Set("Location", url)
	c.Status(code)
	return nil
}

// Context returns the request's context.
func (c *Ctx) Context() context.Context {
	if c.Request == nil {
		return context.Background()
	}
	return c.Request.Context()
}

// Bind decodes request body into v based on Content-Type.
// Supports application/json, application/x-www-form-urlencoded, and multipart/form-data.
func (c *Ctx) Bind(v any) error {
	if c.Request.Body == nil {
		return &BindError{Message: "empty request body"}
	}

	contentType := c.Request.Header.Get("Content-Type")

	switch {
	case strings.HasPrefix(contentType, "application/json"):
		return bindJSON(c.Request.Body, v)

	case strings.HasPrefix(contentType, "application/x-www-form-urlencoded"):
		if err := c.Request.ParseForm(); err != nil {
			return invalidBody("invalid form data", err)
		}
		return bindForm(c.Request.Form, v)

	case strings.HasPrefix(contentType, "multipart/form-data"):
		if err := c.Request.ParseMultipartForm(32 << 20); err != nil { // 32MB max
			return invalidBody("invalid multipart data", err)
		}
		return bindForm(c.Request.Form, v)

	default:
		// Default to JSON for backwards compatibility
		return bindJSON(c.Request.Body, v)
	}
}

func bindJSON(body io.Reader, dest any) error {
	err := json.NewDecoder(body).Decode(dest)
	if errors.Is(err, io.EOF) {
		return &BindError{Message: "empty request body"}
	}
	if err != nil {
		return invalidBody("invalid JSON", err)
	}
	return nil
}

func invalidBody(message string, cause error) error {
	bindErr := &BindError{Message: message + ": " + cause.Error()}
	var limit *http.MaxBytesError
	if errors.As(cause, &limit) {
		// Let body-limit middleware recognize this error without changing
		// the public fields of BindError or its message.
		return &bodyLimitBindError{BindError: bindErr, limit: limit}
	}
	return bindErr
}

type bodyLimitBindError struct {
	*BindError
	limit *http.MaxBytesError
}

func (e *bodyLimitBindError) Unwrap() []error { return []error{e.BindError, e.limit} }

// bindForm binds form values to a struct using json tags.
func bindForm(form url.Values, v any) error {
	// Use JSON marshal/unmarshal for simplicity
	data := make(map[string]any)
	for key, values := range form {
		if len(values) == 1 {
			data[key] = values[0]
		} else {
			data[key] = values
		}
	}
	b, err := json.Marshal(data)
	if err != nil {
		return &BindError{Message: "form binding error: " + err.Error()}
	}
	if err := json.Unmarshal(b, v); err != nil {
		return &BindError{Message: "form binding error: " + err.Error()}
	}
	return nil
}

// BindValid decodes JSON and validates using the provided function.
func (c *Ctx) BindValid(v any, validate func() error) error {
	if err := c.Bind(v); err != nil {
		return err
	}
	return validate()
}

// BindError represents a binding error.
type BindError struct {
	Message string
}

func (e *BindError) Error() string {
	return e.Message
}

// RequestID returns a unique request identifier.
func (c *Ctx) RequestID() string {
	if c.requestID == "" {
		if id := c.Request.Header.Get("X-Request-ID"); id != "" {
			c.requestID = id
		} else {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			c.requestID = hex.EncodeToString(b)
		}
	}
	return c.requestID
}

// ClientIP returns the client address. Configure SetTrustedProxies before
// relying on forwarding headers for authorization or rate limiting.
func (c *Ctx) ClientIP() string {
	if c.Request == nil {
		return ""
	}
	if c.trustedProxies != nil {
		return c.clientIPWithTrustedProxies()
	}
	if xff := c.Request.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.Index(xff, ","); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	if xri := c.Request.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}
	addr := c.Request.RemoteAddr
	if strings.HasPrefix(addr, "[") {
		if i := strings.LastIndex(addr, "]"); i > 0 {
			return addr[1:i]
		}
	}
	if i := strings.LastIndex(addr, ":"); i > 0 {
		return addr[:i]
	}
	return addr
}

func (c *Ctx) clientIPWithTrustedProxies() string {
	peer := c.Request.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	ip, err := netip.ParseAddr(peer)
	if err != nil || !c.isTrustedProxy(ip) {
		return peer
	}
	forwarded := c.Request.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		if ip, err := netip.ParseAddr(strings.TrimSpace(c.Request.Header.Get("X-Real-IP"))); err == nil && ip.Zone() == "" {
			return ip.Unmap().String()
		}
		return peer
	}
	// Start at the socket peer and walk back through only the trusted hops.
	for i := len(forwarded) - 1; i >= 0; i-- {
		value := forwarded[i]
		for {
			comma := strings.LastIndexByte(value, ',')
			ip, err = netip.ParseAddr(strings.TrimSpace(value[comma+1:]))
			if err != nil || ip.Zone() != "" {
				return peer
			}
			peer = ip.Unmap().String()
			if !c.isTrustedProxy(ip) {
				return peer
			}
			if comma < 0 {
				break
			}
			value = value[:comma]
		}
	}
	return peer
}

func (c *Ctx) isTrustedProxy(ip netip.Addr) bool {
	ip = ip.WithZone("")
	for _, proxy := range c.trustedProxies {
		if proxy.Contains(ip) || proxy.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

// Bearer extracts the Bearer token from Authorization header.
func (c *Ctx) Bearer() string {
	auth := c.Request.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return auth[7:]
	}
	return ""
}

// IsJSON returns true if Content-Type is application/json.
func (c *Ctx) IsJSON() bool {
	return strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json")
}

// IsAJAX returns true if X-Requested-With is XMLHttpRequest.
func (c *Ctx) IsAJAX() bool {
	return c.Request.Header.Get("X-Requested-With") == "XMLHttpRequest"
}

// Method returns the request method.
func (c *Ctx) Method() string {
	return c.Request.Method
}

// Path returns the request path.
func (c *Ctx) Path() string {
	return c.Request.URL.Path
}

// Set stores a value in the request context.
func (c *Ctx) Set(key string, value any) {
	if c.store == nil {
		c.store = make(map[string]any)
	}
	c.store[key] = value
}

// Get retrieves a value from the request context.
func (c *Ctx) Get(key string) any {
	if c.store == nil {
		return nil
	}
	return c.store[key]
}

// GetString retrieves a string value from the request context.
func (c *Ctx) GetString(key string) string {
	if v, ok := c.Get(key).(string); ok {
		return v
	}
	return ""
}

// GetInt retrieves an int value from the request context.
func (c *Ctx) GetInt(key string) int {
	if v, ok := c.Get(key).(int); ok {
		return v
	}
	return 0
}

// GetBool retrieves a bool value from the request context.
func (c *Ctx) GetBool(key string) bool {
	if v, ok := c.Get(key).(bool); ok {
		return v
	}
	return false
}

// GetFloat64 retrieves a float64 value from the request context.
func (c *Ctx) GetFloat64(key string) float64 {
	if v, ok := c.Get(key).(float64); ok {
		return v
	}
	return 0
}

// Cookie returns a cookie value by name.
func (c *Ctx) Cookie(name string) string {
	cookie, err := c.Request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// SetCookie sets a response cookie.
func (c *Ctx) SetCookie(cookie *http.Cookie) {
	http.SetCookie(c.Writer, cookie)
}

// FormValue returns a form value by name.
func (c *Ctx) FormValue(name string) string {
	return c.Request.FormValue(name)
}

// File returns a file from multipart form.
func (c *Ctx) File(name string) (*multipart.FileHeader, error) {
	_, fh, err := c.Request.FormFile(name)
	return fh, err
}

// Header sets a response header.
func (c *Ctx) Header(key, value string) *Ctx {
	c.Writer.Header().Set(key, value)
	return c
}

// GetHeader returns a request header value.
func (c *Ctx) GetHeader(key string) string {
	return c.Request.Header.Get(key)
}

// Written returns true if the response has been written.
func (c *Ctx) Written() bool {
	return c.written
}

// HTML writes an HTML response.
func (c *Ctx) HTML(code int, html string) error {
	if !c.written {
		c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	_, err := c.Writer.Write([]byte(html))
	return err
}

// Blob writes a binary response with the given content type.
func (c *Ctx) Blob(code int, contentType string, data []byte) error {
	if !c.written {
		c.Writer.Header().Set("Content-Type", contentType)
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	_, err := c.Writer.Write(data)
	return err
}

// Stream writes data from a reader to the response.
func (c *Ctx) Stream(code int, contentType string, r io.Reader) error {
	if !c.written {
		c.Writer.Header().Set("Content-Type", contentType)
		c.Writer.WriteHeader(code)
		c.written = true
		c.statusCode = code
	}
	if r == nil {
		return nil
	}
	_, err := io.Copy(c.Writer, r)
	return err
}

// QueryParams returns all query parameters.
func (c *Ctx) QueryParams() url.Values {
	if c.Request.URL == nil {
		return url.Values{}
	}
	return c.Request.URL.Query()
}

// SetParam sets a path parameter (used internally by router).
func (c *Ctx) SetParam(key, value string) {
	c.params[key] = value
}

// NewCtx creates a minimal Ctx backed by the given ResponseWriter and Request.
// It is used internally by middleware that needs an isolated context to write
// a response without touching an existing Ctx that may be in use on another goroutine.
func NewCtx(w http.ResponseWriter, r *http.Request) *Ctx {
	return &Ctx{
		Writer:  w,
		Request: r,
		params:  make(map[string]string),
		store:   make(map[string]any),
	}
}

// Clone copies the request context onto w and r. Changes to parameters and
// store entries are isolated, but stored values themselves are shared.
func (c *Ctx) Clone(w http.ResponseWriter, r *http.Request) *Ctx {
	clone := *c
	clone.Writer = w
	clone.Request = r
	clone.params = maps.Clone(c.params)
	clone.store = maps.Clone(c.store)
	return &clone
}

// ResetWritten clears response tracking. It does not undo any writes to Writer.
func (c *Ctx) ResetWritten() {
	c.written = false
	c.statusCode = 0
}

// Reset clears the context for reuse.
func (c *Ctx) Reset(w http.ResponseWriter, r *http.Request) {
	c.Writer = w
	c.Request = r
	c.written = false
	c.statusCode = 0
	c.requestID = ""
	c.trustedProxies = nil
	// Clear params map
	for k := range c.params {
		delete(c.params, k)
	}
	// Clear store map
	for k := range c.store {
		delete(c.store, k)
	}
	// Ensure maps are initialized
	if c.params == nil {
		c.params = make(map[string]string)
	}
	if c.store == nil {
		c.store = make(map[string]any)
	}
}
