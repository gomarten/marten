package middleware

import (
	"errors"
	"io"
	"net/http"

	"github.com/gomarten/marten"
)

const (
	KB int64 = 1024
	MB int64 = 1024 * KB
	GB int64 = 1024 * MB
)

// BodyLimit caps bytes read from the request body. An oversized known
// Content-Length or a body-limit error returned by the handler becomes a 413.
func BodyLimit(maxSize int64) marten.Middleware {
	return func(next marten.Handler) marten.Handler {
		return func(c *marten.Ctx) error {
			if c.Request.ContentLength > maxSize {
				return bodyTooLarge(c)
			}
			if c.Request.Body != nil {
				c.Request.Body = limitedBody{http.MaxBytesReader(c.Writer, c.Request.Body, maxSize)}
			}

			err := next(c)
			var limit *http.MaxBytesError
			if errors.As(err, &limit) && !c.Written() {
				return bodyTooLarge(c)
			}
			return err
		}
	}
}

func bodyTooLarge(c *marten.Ctx) error {
	return c.JSON(http.StatusRequestEntityTooLarge, marten.E("request body too large"))
}

type limitedBody struct{ io.ReadCloser }

func (r limitedBody) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if limit, exceeded := err.(*http.MaxBytesError); exceeded {
		// A decoder may accept a complete value delivered with a read error.
		// Once this read exceeds the limit, return the error on its own.
		return 0, bodyLimitError{limit}
	}
	return n, err
}

type bodyLimitError struct{ limit *http.MaxBytesError }

func (e bodyLimitError) Error() string { return "request body too large" }

func (e bodyLimitError) Unwrap() error { return e.limit }
