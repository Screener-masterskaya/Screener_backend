package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/health"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// okPinger stands in for a reachable database.
type okPinger struct{}

func (okPinger) Ping(context.Context) error { return nil }

func testRouter(t *testing.T) http.Handler {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	webHandler, err := web.New(logger, web.Options{UIKit: true})
	require.NoError(t, err)

	return newRouter(logger, health.New(logger, time.Second), webHandler, nil)
}

func TestRouterHealthRoutes(t *testing.T) {
	handler := testRouter(t)

	for _, path := range []string{healthzPath, readyzPath} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			assert.Equal(t, http.StatusOK, rec.Code)
		})
	}
}

func TestRouterServesUI(t *testing.T) {
	handler := testRouter(t)

	tests := []struct {
		path        string
		contentType string
	}{
		{path: "/", contentType: "text/html; charset=utf-8"},
		{path: "/static/app.css", contentType: "text/css; charset=utf-8"},
		// UI routes must not take over the API.
		{path: "/api/v1/", contentType: "application/json; charset=utf-8"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tt.contentType, rec.Header().Get("Content-Type"))
		})
	}
}

func TestRouterAPIv1Root(t *testing.T) {
	handler := testRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, rec.Code, http.StatusOK)

	var body map[string]string
	err := json.NewDecoder(rec.Body).Decode(&body)
	require.NoError(t, err)

	assert.Equal(t, "ok", body["status"])
}

func TestRouterMetricsNotExposedOnAPIPort(t *testing.T) {
	handler := testRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Эндпоинт Prometheus обслуживается только на выделенном сервере
	// METRICS_ADDR и не должен быть доступен через публичный API-роутер.
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestNewAppUIKitDependsOnEnv(t *testing.T) {
	tests := []struct {
		appEnv   string
		wantCode int
	}{
		{appEnv: "development", wantCode: http.StatusOK},
		{appEnv: "staging", wantCode: http.StatusOK},
		{appEnv: envProduction, wantCode: http.StatusNotFound},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	for _, tt := range tests {
		t.Run(tt.appEnv, func(t *testing.T) {
			application, err := NewApp(&config.Config{AppEnv: tt.appEnv}, logger, okPinger{}, nil)
			require.NoError(t, err)

			rec := httptest.NewRecorder()
			application.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui-kit", nil))

			assert.Equal(t, tt.wantCode, rec.Code)
		})
	}
}

func TestAppRunAndGracefulShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	cfg := &config.Config{
		LogLevel:  "info",
		LogFormat: "text",
		HTTPServer: config.HTTPServer{
			Address:         addr,
			ReadTimeout:     2 * time.Second,
			WriteTimeout:    2 * time.Second,
			IdleTimeout:     10 * time.Second,
			ShutdownTimeout: 2 * time.Second,
		},
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	application, err := NewApp(cfg, logger, okPinger{}, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)

	go func() {
		errCh <- application.Run(ctx)
	}()

	// Даём серверу короткое время на старт и проверяем живой эндпоинт.
	client := &http.Client{Timeout: time.Second}
	var resp *http.Response
	var lastErr error
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, lastErr = client.Get("http://" + addr + "/api/v1/")
		if lastErr == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	require.NoError(t, lastErr)

	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	cancel()

	select {
	case runErr := <-errCh:
		require.NoError(t, runErr)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Run to return after context cancellation")
	}

	// Run must mark the service as shutting down, so /readyz reports 503.
	rec := httptest.NewRecorder()
	application.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}
