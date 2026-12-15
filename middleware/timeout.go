package middleware

import (
	"context"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/gomarten/marten"
)

// Timeout returns a middleware that gives a handler up to d to respond.
func Timeout(d time.Duration) marten.Middleware {
	return TimeoutWithConfig(TimeoutConfig{Timeout: d})
}

// TimeoutConfig configures the timeout middleware.
type TimeoutConfig struct {
	Timeout time.Duration
	// OnTimeout writes the timeout response when no final status has been sent.
	// The default is a 504 JSON response.
	OnTimeout func(c *marten.Ctx) error
}

// TimeoutWithConfig cancels the handler context at the deadline. If the
// handler has already started its response, its status stays on the wire.
// Handlers should observe cancellation to stop their own work promptly.
func TimeoutWithConfig(cfg TimeoutConfig) marten.Middleware {
	if cfg.OnTimeout == nil {
		cfg.OnTimeout = func(c *marten.Ctx) error {
			return c.JSON(http.StatusGatewayTimeout, marten.E("request timeout"))
		}
	}

	return func(next marten.Handler) marten.Handler {
		return func(c *marten.Ctx) error {
			ctx, cancel := context.WithTimeout(c.Context(), cfg.Timeout)
			defer cancel()

			original := c.Writer
			w := &timeoutWriter{
				writer: original, header: original.Header().Clone(), ctx: ctx,
				committed: c.Written(), status: c.StatusCode(),
			}
			// The application can reuse its pooled context once the response ends,
			// even if a handler ignores cancellation and continues running.
			worker := c.Clone(w, c.Request.Clone(ctx))
			done := make(chan error, 1)
			go func() {
				var err error
				defer func() {
					if recover() != nil {
						err = worker.JSON(http.StatusInternalServerError, marten.E("internal error"))
					}
					done <- err
				}()
				err = next(worker)
			}()

			select {
			case err := <-done:
				if ctx.Err() == nil {
					header := original.Header()
					clear(header)
					maps.Copy(header, w.header)
					*c = *worker
					c.Writer = original
					return err
				}
			case <-ctx.Done():
			}

			if status := w.detach(); status != 0 {
				// Record the status for outer middleware without writing it again.
				c.Writer = w
				c.Status(status)
				c.Writer = original
				return nil
			}
			c.Request = c.Request.WithContext(ctx)
			return cfg.OnTimeout(c)
		}
	}
}

type timeoutWriter struct {
	mu        sync.Mutex
	writer    http.ResponseWriter
	header    http.Header
	ctx       context.Context
	committed bool
	status    int
}

func (w *timeoutWriter) Header() http.Header { return w.header }

func (w *timeoutWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.writer != nil && w.ctx.Err() == nil {
		w.writeHeader(code)
	}
}

func (w *timeoutWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.writer == nil || w.ctx.Err() != nil {
		return 0, http.ErrHandlerTimeout
	}
	if !w.committed {
		w.copyHeaders()
		w.committed = true
		w.status = http.StatusOK
	}
	return w.writer.Write(p)
}

func (w *timeoutWriter) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.writer == nil || w.ctx.Err() != nil {
		return http.ErrHandlerTimeout
	}
	if !w.committed {
		w.writeHeader(http.StatusOK)
	}
	return http.NewResponseController(w.writer).Flush()
}

func (w *timeoutWriter) Flush() { _ = w.FlushError() }

func (w *timeoutWriter) writeHeader(code int) {
	if w.committed {
		return
	}
	w.copyHeaders()
	w.writer.WriteHeader(code)
	if code >= 200 || code == http.StatusSwitchingProtocols {
		w.committed = true
		w.status = code
	}
}

func (w *timeoutWriter) copyHeaders() {
	header := w.writer.Header()
	clear(header)
	maps.Copy(header, w.header.Clone())
}

// Once detached, the worker can no longer reach the server's response writer.
func (w *timeoutWriter) detach() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writer = nil
	return w.status
}
