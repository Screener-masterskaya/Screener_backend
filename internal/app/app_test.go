package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/health"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// okPinger stands in for a reachable database.
type okPinger struct{}

func (okPinger) Ping(context.Context) error { return nil }

type matrixReaderStub struct{}

func (matrixReaderStub) ListMatrices(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
	return catalog.MatrixPage{Items: []catalog.MatrixSummary{{Name: "Catalog matrix"}}}, nil
}

func (matrixReaderStub) GetMatrix(context.Context, uuid.UUID) (catalog.MatrixDetail, error) {
	return catalog.MatrixDetail{}, catalog.ErrMatrixNotFound
}

func testRouter(t *testing.T) http.Handler {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	webHandler, err := web.New(logger, web.Options{UIKit: true})
	require.NoError(t, err)

	return newRouter(logger, health.New(logger, time.Second), webHandler, nil, nil, nil, nil, "", nil, nil)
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

// emptyDictionaryService отдаёт пустые страницы: тест проверяет только маршрутизацию.
type emptyDictionaryService struct{ api.DictionaryService }

func (emptyDictionaryService) ListSkills(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
	return model.SkillPage{Items: []model.Skill{}}, nil
}

func (emptyDictionaryService) ListSkillCategories(context.Context, model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	return model.SkillCategoryPage{Items: []model.SkillCategory{}}, nil
}

func (emptyDictionaryService) ListFactTypes(context.Context, model.ListFactTypesParams) (model.FactTypePage, error) {
	return model.FactTypePage{Items: []model.FactType{}}, nil
}

func TestNewAppServesDictionaryAPI(t *testing.T) {
	t.Chdir("../..") // OpenAPI загружается относительно каталога запуска приложения.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	const token = "test-dictionary-token"
	cfg := &config.Config{
		AppEnv:               "production",
		HTTPServer:           config.HTTPServer{Address: ":8080"},
		DictionaryWriteToken: token,
	}
	application, err := NewApp(cfg, logger, okPinger{}, nil, emptyDictionaryService{}, nil, nil, nil, nil, nil)
	require.NoError(t, err)
	handler := application.server.Handler

	for _, path := range []string{"/api/v1/skills", "/api/v1/skill-categories", "/api/v1/fact-types"} {
		t.Run(path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
		})
	}

	for _, tt := range []struct {
		method string
		path   string
		body   string
		status int
	}{
		{http.MethodPost, "/api/v1/skills", `{}`, http.StatusUnprocessableEntity},
		{http.MethodPatch, "/api/v1/skills/0193a1f0-6f4e-7c2a-9b31-2e6d0b8f4c13", `{"key":null}`, http.StatusBadRequest},
	} {
		t.Run(tt.method, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req.Header.Set("X-Dictionary-Token", token)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		})
	}
}

func TestNewAppDictionaryWriteAuthorization(t *testing.T) {
	t.Chdir("../..")
	const token = "test-dictionary-token"
	const wrongToken = "wrong-dictionary-token"
	for _, mode := range []struct {
		name  string
		token string
		code  string
	}{
		{"disabled", "", "dictionary_write_disabled"},
		{"enabled", token, "dictionary_token_invalid"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			cfg := &config.Config{DictionaryWriteToken: mode.token}
			application, err := NewApp(cfg, logger, okPinger{}, nil, emptyDictionaryService{}, nil, nil, nil, nil, nil)
			require.NoError(t, err)
			handler := application.server.Handler

			// Invalid paths and bodies must reach authorization before validation.
			for _, route := range []struct{ method, path string }{
				{http.MethodPost, "/api/v1/skills"},
				{http.MethodPatch, "/api/v1/skills/invalid-uuid"},
				{http.MethodPost, "/api/v1/skill-categories"},
				{http.MethodPatch, "/api/v1/skill-categories/invalid-uuid"},
			} {
				t.Run(route.method+" "+route.path, func(t *testing.T) {
					for _, request := range []struct {
						name, query string
						headers     []string
					}{
						{name: "missing"},
						{name: "wrong", headers: []string{wrongToken}},
						{name: "query_only", query: "?X-Dictionary-Token=" + token},
						{name: "duplicate", headers: []string{token, wrongToken}},
					} {
						t.Run(request.name, func(t *testing.T) {
							req := httptest.NewRequest(route.method, route.path+request.query, strings.NewReader("{"))
							for _, value := range request.headers {
								req.Header.Add("X-Dictionary-Token", value)
							}
							rec := httptest.NewRecorder()
							handler.ServeHTTP(rec, req)
							require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
							require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
							var problem gen.Problem
							require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
							require.Equal(t, mode.code, problem.Code)
							require.NotEmpty(t, problem.RequestId)
							require.NotNil(t, problem.Instance)
							require.Equal(t, route.path, *problem.Instance)
							require.NotContains(t, rec.Body.String(), token)
							require.NotContains(t, rec.Body.String(), wrongToken)
							require.NotContains(t, rec.Header(), "X-Dictionary-Token")
							require.Empty(t, rec.Header().Get("Location"))
						})
					}
				})
			}

			for _, resource := range []string{"skills", "skill-categories", "fact-types"} {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/"+resource, nil))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			}
			require.Contains(t, logs.String(), "http request")
			require.NotContains(t, logs.String(), token)
			require.NotContains(t, logs.String(), wrongToken)
		})
	}
}

func TestNewAppRequiresDictionaryWriteSchema(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("api", 0o700))
	require.NoError(t, os.WriteFile(dictionaryOpenAPIPath, []byte(`openapi: 3.0.3
info:
  title: Dictionary API
  version: 1.0.0
paths:
  /api/v1/skills:
    post:
      tags: [dictionaries]
      responses:
        '201':
          description: Created
`), 0o600))

	cfg := &config.Config{
		AppEnv:     "development",
		HTTPServer: config.HTTPServer{Address: ":8080"},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, err := NewApp(cfg, log, okPinger{}, nil, emptyDictionaryService{}, nil, nil, nil, nil, nil)
	require.ErrorContains(t, err, "dictionary OpenAPI schema missing for POST /api/v1/skills")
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
			application, err := NewApp(&config.Config{AppEnv: tt.appEnv}, logger, okPinger{}, nil, nil, nil, nil, nil, nil, nil)
			require.NoError(t, err)

			rec := httptest.NewRecorder()
			application.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui-kit", nil))

			assert.Equal(t, tt.wantCode, rec.Code)
		})
	}
}

func TestNewAppEnablesMatrixLibrary(t *testing.T) {
	t.Chdir("../..") // Инициализация словаря читает api/openapi.yaml из корня.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	application, err := NewApp(&config.Config{AppEnv: envProduction}, logger, okPinger{}, nil, emptyDictionaryService{}, matrixReaderStub{}, nil, nil, nil, nil)
	require.NoError(t, err)

	home := httptest.NewRecorder()
	application.server.Handler.ServeHTTP(home, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, home.Code)
	assert.Contains(t, home.Body.String(), `href="/matrices">Открыть библиотеку</a>`)

	library := httptest.NewRecorder()
	application.server.Handler.ServeHTTP(library, httptest.NewRequest(http.MethodGet, "/matrices", nil))
	require.Equal(t, http.StatusOK, library.Code)
	assert.Equal(t, "text/html; charset=utf-8", library.Header().Get("Content-Type"))
	assert.Contains(t, library.Body.String(), "Catalog matrix")

	for _, path := range []string{"/api/v1/skills", "/api/v1/matrices"} {
		rec := httptest.NewRecorder()
		application.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	}
	detail := httptest.NewRecorder()
	application.server.Handler.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/v1/matrices/"+uuid.NewString(), nil))
	assert.Equal(t, http.StatusNotFound, detail.Code)
	assert.Equal(t, "application/problem+json", detail.Header().Get("Content-Type"))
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
	application, err := NewApp(cfg, logger, okPinger{}, nil, nil, nil, nil, nil, nil, nil)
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
