package tests

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gomarten/marten"
	"github.com/gomarten/marten/middleware"
)

func TestMiddlewareIsScopedToMethod(t *testing.T) {
	app := marten.New()
	handler := func(c *marten.Ctx) error { return c.NoContent() }
	mark := func(value string) marten.Middleware {
		return func(next marten.Handler) marten.Handler {
			return func(c *marten.Ctx) error {
				c.Header("X-Handler", value)
				return next(c)
			}
		}
	}
	app.GET("/notes/:id", handler, mark("read"))
	app.POST("/notes/:id", handler, mark("write"))

	for method, want := range map[string]string{"GET": "read", "POST": "write"} {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(method, "/notes/42", nil))
		if got := rec.Header().Get("X-Handler"); got != want {
			t.Errorf("%s middleware header = %q, want %q", method, got, want)
		}
	}
}

func TestSlashModesPreserveTheirRoutingContract(t *testing.T) {
	app := marten.New()
	app.GET("/notes", func(c *marten.Ctx) error { return c.Text(http.StatusOK, "plain") })
	app.GET("/notes/", func(c *marten.Ctx) error { return c.Text(http.StatusOK, "slash") })
	app.SetTrailingSlash(marten.TrailingSlashStrict)
	for path, want := range map[string]string{"/notes": "plain", "/notes/": "slash"} {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Body.String(); got != want {
			t.Errorf("GET %s = %q, want %q", path, got, want)
		}
	}
	app.SetTrailingSlash(marten.TrailingSlashRedirect)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/notes/?tag=one%20two&tag=three", nil))
	if got := rec.Header().Get("Location"); rec.Code != http.StatusMovedPermanently || got != "/notes?tag=one%20two&tag=three" {
		t.Fatalf("redirect = %d %q", rec.Code, got)
	}
}

func TestGzipHeadersAndBodyOverHTTP(t *testing.T) {
	app := marten.New()
	cfg := middleware.DefaultCompressConfig()
	cfg.MinSize = 16
	app.Use(middleware.Compress(cfg))
	body := strings.Repeat("Marten response. ", 32)
	app.GET("/", func(c *marten.Ctx) error { return c.Text(http.StatusOK, body) })
	server := httptest.NewServer(app)
	defer server.Close()

	for _, tc := range []struct {
		accept string
		want   string
	}{
		{"gzip", "gzip"},
		{"gzip;q=0, *;q=1", ""},
		{"br, GZip;q=0.5", "gzip"},
	} {
		t.Run(tc.accept, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept-Encoding", tc.accept)
			res, err := server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if got := res.Header.Get("Content-Encoding"); got != tc.want {
				t.Fatalf("Content-Encoding = %q, want %q", got, tc.want)
			}
			var reader io.Reader = res.Body
			if tc.want == "gzip" {
				gz, err := gzip.NewReader(reader)
				if err != nil {
					t.Fatal(err)
				}
				defer gz.Close()
				reader = gz
			}
			got, err := io.ReadAll(reader)
			if err != nil || string(got) != body {
				t.Fatalf("response body = %q, error = %v", got, err)
			}
		})
	}
}

func TestTimeoutCanRespondWhileHandlerFinishes(t *testing.T) {
	app := marten.New()
	app.Use(middleware.Timeout(50 * time.Millisecond))
	release := make(chan struct{})
	finished := make(chan struct{})
	started := make(chan struct{})
	app.GET("/notes/:id", func(c *marten.Ctx) error {
		defer close(finished)
		close(started)
		<-release
		return c.Text(http.StatusOK, c.Param("id"))
	})

	rec := httptest.NewRecorder()
	response := make(chan struct{})
	go func() {
		app.ServeHTTP(rec, httptest.NewRequest("GET", "/notes/42", nil))
		close(response)
	}()
	defer func() {
		close(release)
		<-finished
	}()
	<-started
	select {
	case <-response:
		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("status = %d, want 504", rec.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("response waited for the handler to finish")
	}
}

func TestTimeoutKeepsCommittedStatus(t *testing.T) {
	app := marten.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.Use(middleware.Timeout(time.Second))
	app.GET("/", func(c *marten.Ctx) error {
		if err := c.Text(http.StatusAccepted, "started"); err != nil {
			return err
		}
		cancel()
		return c.Text(http.StatusOK, "finished")
	})
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	if rec.Code != http.StatusAccepted || rec.Body.String() != "started" {
		t.Fatalf("response = %d %q, want 202 started", rec.Code, rec.Body.String())
	}
}

func TestBodyLimitHandlesBindErrors(t *testing.T) {
	app := marten.New()
	app.Use(middleware.BodyLimit(16))
	app.POST("/", func(c *marten.Ctx) error {
		var value map[string]string
		if err := c.Bind(&value); err != nil {
			return err
		}
		return c.NoContent()
	})
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"name":"Ada"}`, http.StatusNoContent},
		{`{"name":"longer than the limit"}`, http.StatusRequestEntityTooLarge},
	} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		req.ContentLength = -1
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("status for %q = %d, want %d", tc.body, rec.Code, tc.want)
		}
	}
}

func TestTrustedProxyConfiguration(t *testing.T) {
	app := marten.New()
	if err := app.SetTrustedProxies("192.0.2.0/24"); err != nil {
		t.Fatal(err)
	}
	app.GET("/", func(c *marten.Ctx) error { return c.Text(http.StatusOK, c.ClientIP()) })

	for _, tc := range []struct {
		peer string
		want string
	}{
		{"192.0.2.42:80", "198.51.100.10"},
		{"198.51.100.20:80", "198.51.100.20"},
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.peer
		req.Header.Add("X-Forwarded-For", "198.51.100.10")
		req.Header.Add("X-Forwarded-For", "192.0.2.10")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		if got := rec.Body.String(); got != tc.want {
			t.Errorf("client with peer %s = %q, want %q", tc.peer, got, tc.want)
		}
	}
}

func TestStaticListingUsesTheMountedURL(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "blue & gold.txt"), []byte("colors"), 0600); err != nil {
		t.Fatal(err)
	}
	app := marten.New()
	app.Use(middleware.StaticWithConfig(middleware.StaticConfig{Root: root, Prefix: "/assets", Browse: true}))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest("GET", "/assets/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/assets/blue%20&amp;%20gold.txt"`) {
		t.Fatalf("directory listing = %d %s", rec.Code, rec.Body.String())
	}
}
