package web

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

type matrixReaderStub func(context.Context, catalog.ListParams) (catalog.MatrixPage, error)

func (f matrixReaderStub) ListMatrices(ctx context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
	return f(ctx, params)
}

func (matrixReaderStub) GetMatrix(context.Context, uuid.UUID) (catalog.MatrixDetail, error) {
	panic("the library page should only call ListMatrices")
}

func TestMatricesRendersCards(t *testing.T) {
	type contextKey struct{}
	description := "Разработка <сервисов>"
	reader := matrixReaderStub(func(ctx context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
		assert.Equal(t, "request value", ctx.Value(contextKey{}))
		assert.Equal(t, catalog.ListParams{Limit: 50}, params)
		return catalog.MatrixPage{Items: []catalog.MatrixSummary{
			{
				Name:              "Backend",
				Description:       &description,
				Levels:            []catalog.LevelSummary{{Key: "E1", Name: "Начальный"}, {Key: "E2", Name: "Самостоятельный"}},
				RequirementsCount: 60,
			},
			{
				Name:              "QA",
				Levels:            []catalog.LevelSummary{{Key: "E3", Name: "Продвинутый"}},
				RequirementsCount: 35,
			},
		}}, nil
	})
	router := routerFor(newTestHandlerWith(t, Options{MatrixReader: reader}))
	request := httptest.NewRequest(http.MethodGet, "/matrices", nil)
	request = request.WithContext(context.WithValue(request.Context(), contextKey{}, "request value"))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, request)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, contentSecurityPolicy, rec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	body := rec.Body.String()
	assert.Contains(t, body, `<title>Библиотека матриц · Screener</title>`)
	assert.Contains(t, body, `href="/matrices" class="nav-link nav-link-active" aria-current="page"`)
	assert.Equal(t, 2, strings.Count(body, "<article "))
	assert.Contains(t, body, ">Backend</h2>")
	assert.Contains(t, body, ">QA</h2>")
	assert.Contains(t, body, "Разработка &lt;сервисов&gt;")
	assert.Equal(t, 1, strings.Count(body, `<p class="mt-1 text-sm text-slate-600">`))
	assert.Contains(t, body, "E1 · Начальный</li>")
	assert.Contains(t, body, "E2 · Самостоятельный</li>")
	assert.Contains(t, body, "E3 · Продвинутый</li>")
	assert.Contains(t, body, `Требований: <span class="badge badge-neutral">60</span>`)
	assert.Contains(t, body, `Требований: <span class="badge badge-neutral">35</span>`)
	assert.Equal(t, 2, strings.Count(body, "disabled>Отчёт пока недоступен</button>"))
	for _, link := range regexp.MustCompile(`<a\s[^>]*href="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		assert.Contains(t, []string{"/", "/matrices"}, link[1])
	}
	assert.Contains(t, get(t, router, "/").Body.String(), `href="/matrices">Открыть библиотеку</a>`)
}

func TestMatricesEmptyLibrary(t *testing.T) {
	reader := matrixReaderStub(func(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
		return catalog.MatrixPage{}, nil
	})
	rec := get(t, routerFor(newTestHandlerWith(t, Options{MatrixReader: reader})), "/matrices")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Пока нет доступных матриц")
	assert.NotContains(t, rec.Body.String(), "<article ")
	assert.NotContains(t, rec.Body.String(), `rel="next"`)
}

func TestMatricesReaderError(t *testing.T) {
	reader := matrixReaderStub(func(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
		return catalog.MatrixPage{}, errors.New("reader failed")
	})
	rec := get(t, routerFor(newTestHandlerWith(t, Options{MatrixReader: reader})), "/matrices")

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), `role="alert"`)
	assert.Contains(t, rec.Body.String(), "Что-то пошло не так")
	assert.NotContains(t, rec.Body.String(), "reader failed")
	assert.NotContains(t, rec.Body.String(), "Пока нет доступных матриц")
}

func TestMatricesPagination(t *testing.T) {
	position := &catalog.Position{
		CreatedAt: time.Date(2026, 12, 7, 9, 0, 0, 123456789, time.UTC),
		MatrixID:  uuid.MustParse("019b0000-0000-7000-8000-000000000001"),
	}
	var calls []catalog.ListParams
	reader := matrixReaderStub(func(_ context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
		calls = append(calls, params)
		if params.After == nil {
			return catalog.MatrixPage{
				Items: []catalog.MatrixSummary{{Name: "Первая матрица"}},
				Next:  position,
			}, nil
		}
		return catalog.MatrixPage{Items: []catalog.MatrixSummary{{Name: "Следующая матрица"}}}, nil
	})
	router := routerFor(newTestHandlerWith(t, Options{MatrixReader: reader}))
	first := get(t, router, "/matrices")
	require.Equal(t, http.StatusOK, first.Code)
	assert.Contains(t, first.Body.String(), "Первая матрица")
	assert.NotContains(t, first.Body.String(), "К началу списка")
	nextLink := regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(first.Body.String())
	require.Len(t, nextLink, 2)

	next := get(t, router, html.UnescapeString(nextLink[1]))
	require.Equal(t, http.StatusOK, next.Code)
	assert.Contains(t, next.Body.String(), "Следующая матрица")
	assert.Contains(t, next.Body.String(), `href="/matrices">К началу списка</a>`)
	assert.NotContains(t, next.Body.String(), "Первая матрица")
	assert.NotContains(t, next.Body.String(), `rel="next"`)
	assert.Equal(t, []catalog.ListParams{{Limit: 50}, {Limit: 50, After: position}}, calls)
}

func TestMatricesRejectsInvalidPosition(t *testing.T) {
	calls := 0
	reader := matrixReaderStub(func(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
		calls++
		return catalog.MatrixPage{}, nil
	})
	router := routerFor(newTestHandlerWith(t, Options{MatrixReader: reader}))
	for _, query := range []string{
		"after_id=019b0000-0000-7000-8000-000000000001",
		"after_created_at=bad&after_id=019b0000-0000-7000-8000-000000000001",
		"after_created_at=2026-12-07T09:00:00Z&after_id=bad",
		"after_created_at=2026-12-07T09:00:00Z&after_id=bad&after_id=019b0000-0000-7000-8000-000000000001",
		"after_id=%xx",
	} {
		t.Run(query, func(t *testing.T) {
			rec := get(t, router, "/matrices?"+query)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), "Неверная ссылка на страницу библиотеки")
		})
	}
	assert.Zero(t, calls)
}

func TestMatricesUnavailableWithoutReader(t *testing.T) {
	router := newTestRouter(t)
	assert.Equal(t, http.StatusNotFound, get(t, router, "/matrices").Code)
	home := get(t, router, "/")
	require.Equal(t, http.StatusOK, home.Code)
	assert.Contains(t, home.Body.String(), "Библиотека матриц")
	assert.NotContains(t, home.Body.String(), `href="/matrices"`)
	assert.Equal(t, http.StatusOK, get(t, router, "/ui-kit").Code)
}
