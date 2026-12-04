package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestHandlerWith(t *testing.T, opts Options) *Handler {
	t.Helper()

	h, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), opts)
	require.NoError(t, err)
	return h
}

func newTestHandler(t *testing.T) *Handler {
	t.Helper()
	return newTestHandlerWith(t, Options{UIKit: true})
}

func routerFor(h *Handler) http.Handler {
	r := chi.NewRouter()
	h.Routes(r)
	return r
}

func newTestRouter(t *testing.T) http.Handler {
	t.Helper()
	return routerFor(newTestHandler(t))
}

func get(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestPages(t *testing.T) {
	tests := []struct {
		path      string
		title     string
		activeNav string
	}{
		{path: "/", title: "Главная · Screener", activeNav: `href="/" class="nav-link nav-link-active"`},
		{path: "/ui-kit", title: "Компоненты · Screener", activeNav: `href="/ui-kit" class="nav-link nav-link-active"`},
	}

	router := newTestRouter(t)

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := get(t, router, tt.path)
			body := rec.Body.String()

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.Equal(t, contentSecurityPolicy, rec.Header().Get("Content-Security-Policy"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))

			// Every page is wrapped in the shared layout.
			assert.True(t, strings.HasPrefix(body, "<!doctype html>"))
			assert.Contains(t, body, "<title>"+tt.title+"</title>")
			assert.Contains(t, body, `<link rel="stylesheet" href="/static/app.css">`)
			assert.Contains(t, body, `<script src="/static/htmx.min.js" defer></script>`)
			assert.Contains(t, body, tt.activeNav)
			assert.Equal(t, 1, strings.Count(body, `aria-current="page"`))

			// A missing dict key must render as empty, not as "<no value>".
			assert.NotContains(t, body, "no value")
		})
	}
}

func TestUIKitDisabled(t *testing.T) {
	router := routerFor(newTestHandlerWith(t, Options{UIKit: false}))

	for _, path := range []string{"/ui-kit", "/ui-kit/demo"} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, http.StatusNotFound, get(t, router, path).Code)
		})
	}

	t.Run("menu has no showcase link", func(t *testing.T) {
		rec := get(t, router, "/")

		require.Equal(t, http.StatusOK, rec.Code)
		assert.NotContains(t, rec.Body.String(), `href="/ui-kit"`)
		assert.Contains(t, rec.Body.String(), `href="/" class="nav-link nav-link-active"`)
	})
}

func TestUIKitShowsAllComponents(t *testing.T) {
	body := get(t, newTestRouter(t), "/ui-kit").Body.String()

	for _, marker := range []string{
		`class="btn btn-primary"`,
		`class="badge badge-success"`,
		`class="badge badge-neutral"`, // default tone
		`class="table"`,
		`class="card`,
		`aria-invalid="true"`,
		`id="skill-key-error"`,
		`role="alert"`,
		`role="status"`,
		`class="htmx-indicator"`,
		`hx-get="/ui-kit/demo"`,
	} {
		assert.Contains(t, body, marker)
	}
}

func TestUIKitDemoReturnsFragment(t *testing.T) {
	rec := get(t, newTestRouter(t), "/ui-kit/demo")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Body.String(), "Фрагмент загружен")
	assert.NotContains(t, rec.Body.String(), "<html", "HTMX fragment must not include the layout")
}

func TestUIKitDemoStopsWhenClientLeaves(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/ui-kit/demo", nil)

	start := time.Now()
	newTestRouter(t).ServeHTTP(rec, req)

	assert.Less(t, time.Since(start), demoDelay)
	assert.Empty(t, rec.Body.String())
}

func TestStaticFiles(t *testing.T) {
	tests := []struct {
		path        string
		contentType string
	}{
		{path: "/static/app.css", contentType: "text/css; charset=utf-8"},
		{path: "/static/htmx.min.js", contentType: "text/javascript; charset=utf-8"},
	}

	router := newTestRouter(t)

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := get(t, router, tt.path)

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tt.contentType, rec.Header().Get("Content-Type"))
			assert.NotEmpty(t, rec.Body.Bytes())
		})
	}
}

func TestStaticFilesHideDirectoryListing(t *testing.T) {
	router := newTestRouter(t)

	for _, path := range []string{"/static/", "/static/missing.css"} {
		t.Run(path, func(t *testing.T) {
			assert.Equal(t, http.StatusNotFound, get(t, router, path).Code)
		})
	}
}

func TestRenderErrorShowsErrorPage(t *testing.T) {
	h := newTestHandler(t)

	// A page whose template fails while executing: page.Data is nil.
	broken, err := h.pages["home"].Clone()
	require.NoError(t, err)
	_, err = broken.New("content").Parse(`<p>half of the page</p>{{.Data.Missing.Field}}`)
	require.NoError(t, err)
	h.pages["broken"] = broken

	rec := httptest.NewRecorder()
	h.render(rec, httptest.NewRequest(http.MethodGet, "/broken", nil), http.StatusOK, "broken", "Broken", nil)

	body := rec.Body.String()
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, body, `role="alert"`)
	assert.NotContains(t, body, "half of the page", "partial output must not reach the client")
}

func TestRenderFallsBackToPlainTextWithoutErrorPage(t *testing.T) {
	h := newTestHandler(t)
	delete(h.pages, "error")

	rec := httptest.NewRecorder()
	h.render(rec, httptest.NewRequest(http.MethodGet, "/", nil), http.StatusOK, "missing", "Missing", nil)

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/plain")
}

func TestDict(t *testing.T) {
	m, err := dict("Text", "draft", "Tone", "neutral")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"Text": "draft", "Tone": "neutral"}, m)

	_, err = dict("Text")
	require.Error(t, err)

	_, err = dict(1, "draft")
	require.Error(t, err)
}

func TestComponentsEscapeInput(t *testing.T) {
	h := newTestHandler(t)

	var sb strings.Builder
	err := h.pages["home"].ExecuteTemplate(&sb, "badge", map[string]any{"Text": `<script>alert(1)</script>`})
	require.NoError(t, err)

	assert.NotContains(t, sb.String(), "<script>")
	assert.Contains(t, sb.String(), "&lt;script&gt;")
}
