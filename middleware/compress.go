package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/gomarten/marten"
)

// CompressConfig configures compression middleware.
type CompressConfig struct {
	Level        int
	MinSize      int
	ContentTypes []string
}

// DefaultCompressConfig returns sensible defaults.
func DefaultCompressConfig() CompressConfig {
	return CompressConfig{
		Level:   gzip.DefaultCompression,
		MinSize: 1024,
		ContentTypes: []string{
			"text/plain",
			"text/html",
			"text/css",
			"text/javascript",
			"application/json",
			"application/javascript",
			"application/xml",
		},
	}
}

// Compress returns a gzip compression middleware.
func Compress(cfg CompressConfig) marten.Middleware {
	if cfg.MinSize == 0 {
		cfg.MinSize = 1024
	}
	if cfg.Level == 0 || cfg.Level < gzip.HuffmanOnly || cfg.Level > gzip.BestCompression {
		cfg.Level = gzip.DefaultCompression
	}
	pool := &sync.Pool{New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, cfg.Level)
		return w
	}}

	return func(next marten.Handler) marten.Handler {
		return func(c *marten.Ctx) error {
			c.Writer.Header().Add("Vary", "Accept-Encoding")
			if c.Method() == http.MethodHead || !acceptsGzip(c.Request.Header.Values("Accept-Encoding")) {
				return next(c)
			}

			original := c.Writer
			w := &gzipResponseWriter{ResponseWriter: original, cfg: cfg, pool: pool}
			c.Writer = w
			defer func() {
				c.Writer = original
				if w.gzip != nil {
					w.gzip.Reset(io.Discard)
					pool.Put(w.gzip)
				}
			}()

			handlerErr := next(c)
			writeErr := w.finish()
			if handlerErr != nil {
				return handlerErr
			}
			return writeErr
		}
	}
}

// An explicit gzip quality takes precedence over the wildcard.
func acceptsGzip(values []string) bool {
	var explicit, allowed, wildcard bool
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			coding, parameters, _ := strings.Cut(item, ";")
			coding = strings.ToLower(strings.TrimSpace(coding))
			if coding != "gzip" && coding != "*" {
				continue
			}
			quality := 1.0
			for _, parameter := range strings.Split(parameters, ";") {
				key, val, ok := strings.Cut(parameter, "=")
				if ok && strings.EqualFold(strings.TrimSpace(key), "q") {
					q, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
					if err != nil || !(q >= 0 && q <= 1) {
						quality = 0
					} else {
						quality = q
					}
					break
				}
			}
			if coding == "gzip" {
				explicit = true
				allowed = allowed || quality > 0
			} else {
				wildcard = wildcard || quality > 0
			}
		}
	}
	if explicit {
		return allowed
	}
	return wildcard
}

type gzipResponseWriter struct {
	http.ResponseWriter
	cfg       CompressConfig
	pool      *sync.Pool
	gzip      *gzip.Writer
	status    int
	committed bool
	buf       []byte
}

func (w *gzipResponseWriter) shouldCompress() bool {
	header := w.Header()
	if w.status < 200 || w.status == http.StatusNoContent || w.status == http.StatusResetContent ||
		w.status == http.StatusNotModified || w.status == http.StatusPartialContent ||
		header.Get("Content-Encoding") != "" || header.Get("Content-Range") != "" {
		return false
	}

	contentType, _, _ := strings.Cut(header.Get("Content-Type"), ";")
	for _, allowed := range w.cfg.ContentTypes {
		if contentType != "" && strings.HasPrefix(contentType, allowed) {
			return true
		}
	}
	return false
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	// The body size determines the encoding, so defer the final status until
	// we know which headers the client should receive.
	w.status = code
	if code == http.StatusSwitchingProtocols {
		w.commit(false)
	}
}

func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.committed {
		compress := w.shouldCompress()
		if compress && len(w.buf)+len(b) < w.cfg.MinSize {
			w.buf = append(w.buf, b...)
			return len(b), nil
		}
		w.commit(compress)
		if err := w.flushBuffer(); err != nil {
			return 0, err
		}
	}
	return w.bodyWriter().Write(b)
}

func (w *gzipResponseWriter) commit(compress bool) {
	if w.committed {
		return
	}
	if compress {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Del("Content-Length")
		w.gzip = w.pool.Get().(*gzip.Writer)
		w.gzip.Reset(w.ResponseWriter)
	}
	w.committed = true
	w.ResponseWriter.WriteHeader(w.status)
}

func (w *gzipResponseWriter) bodyWriter() io.Writer {
	if w.gzip != nil {
		return w.gzip
	}
	return w.ResponseWriter
}

func (w *gzipResponseWriter) flushBuffer() error {
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.bodyWriter().Write(w.buf)
	w.buf = nil
	return err
}

func (w *gzipResponseWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	// Flushing commits the response. A body below the threshold stays plain.
	w.commit(false)
	_ = w.flushBuffer()
	if w.gzip != nil {
		_ = w.gzip.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *gzipResponseWriter) finish() error {
	if w.status == 0 {
		return nil
	}
	w.commit(false)
	if err := w.flushBuffer(); err != nil {
		return err
	}
	if w.gzip != nil {
		return w.gzip.Close()
	}
	return nil
}
