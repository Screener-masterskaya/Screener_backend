package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

const (
	matricesPath = "/api/v1/matrices"
	matrixID     = "e7f2438f-f0da-519a-a6ae-5e8d5c4439a0"
	versionID    = "0193b1d0-6f4e-7c2a-9b31-123456789ab1"
	levelID      = "0193b1d0-6f4e-7c2a-9b31-123456789ab2"
	groupID      = "0193b1d0-6f4e-7c2a-9b31-123456789ab3"
	requestID    = "test-request_40"
)

type readerStub struct {
	list func(context.Context, catalog.ListParams) (catalog.MatrixPage, error)
	get  func(context.Context, uuid.UUID) (catalog.MatrixDetail, error)
}

func (s readerStub) ListMatrices(ctx context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
	return s.list(ctx, params)
}

func (s readerStub) GetMatrix(ctx context.Context, id uuid.UUID) (catalog.MatrixDetail, error) {
	return s.get(ctx, id)
}

func testRouter(reader catalog.Reader) http.Handler {
	router := chi.NewRouter()
	router.Use(httpmw.RequestID)
	api.New(nil, reader, nil).Register(router, nil, "")
	return router
}

func getMatrixResponse(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	res := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	req.Header.Set(httpmw.HeaderRequestID, requestID)
	handler.ServeHTTP(res, req)
	require.Equal(t, requestID, res.Header().Get(httpmw.HeaderRequestID))
	return res
}

func TestListMatrices(t *testing.T) {
	router := testRouter(readerStub{list: func(ctx context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
		require.Equal(t, requestID, httpmw.RequestIDFromContext(ctx))
		require.Equal(t, catalog.ListParams{Limit: 50}, params)
		return catalog.MatrixPage{Items: []catalog.MatrixSummary{{
			ID: uuid.MustParse(matrixID), Name: "Backend", Description: new("Backend skills"), RequirementsCount: 60,
			Levels: []catalog.LevelSummary{{ID: uuid.MustParse(levelID), Key: "e1", Name: "Entry"}},
		}}}, nil
	}})

	res := getMatrixResponse(t, router, matricesPath)
	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, "application/json; charset=utf-8", res.Header().Get("Content-Type"))
	require.JSONEq(t, `{"items":[{"id":"`+matrixID+`","name":"Backend","description":"Backend skills"}],"next_cursor":null}`, res.Body.String())
}

func TestGetMatrix(t *testing.T) {
	router := testRouter(readerStub{get: func(ctx context.Context, id uuid.UUID) (catalog.MatrixDetail, error) {
		require.Equal(t, requestID, httpmw.RequestIDFromContext(ctx))
		require.Equal(t, uuid.MustParse(matrixID), id)
		return catalog.MatrixDetail{
			MatrixSummary: catalog.MatrixSummary{
				ID: id, Name: "Backend", RequirementsCount: 60,
				Levels: []catalog.LevelSummary{{ID: uuid.MustParse(levelID), Key: "e1", Name: "Entry", Description: new("Entry level"), Order: 1}},
			},
			MatrixVersionID: uuid.MustParse(versionID),
			Groups:          []catalog.GroupSummary{{ID: uuid.MustParse(groupID), Name: "Development", Weight: 0.5, Order: 1}},
		}, nil
	}})

	res := getMatrixResponse(t, router, matricesPath+"/"+matrixID)
	require.Equal(t, http.StatusOK, res.Code)
	require.Equal(t, "application/json; charset=utf-8", res.Header().Get("Content-Type"))
	require.JSONEq(t, fmt.Sprintf(`{
		"id": %q, "name": "Backend", "description": null, "matrix_version_id": %q,
		"levels": [{"id": %q, "key": "e1", "name": "Entry"}],
		"groups": [{"id": %q, "name": "Development"}], "requirements_count": 60
	}`, matrixID, versionID, levelID, groupID), res.Body.String())
}

func TestEmptyCollections(t *testing.T) {
	router := testRouter(readerStub{
		list: func(_ context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
			require.Equal(t, catalog.ListParams{Limit: 200}, params)
			return catalog.MatrixPage{}, nil
		},
		get: func(_ context.Context, id uuid.UUID) (catalog.MatrixDetail, error) {
			return catalog.MatrixDetail{
				MatrixSummary:   catalog.MatrixSummary{ID: id, Name: "Backend"},
				MatrixVersionID: uuid.MustParse(versionID),
			}, nil
		},
	})

	page := getMatrixResponse(t, router, matricesPath+"?limit=9223372036854775807")
	require.Equal(t, http.StatusOK, page.Code)
	require.JSONEq(t, `{"items":[],"next_cursor":null}`, page.Body.String())
	detail := getMatrixResponse(t, router, matricesPath+"/"+matrixID)
	require.Equal(t, http.StatusOK, detail.Code)
	require.JSONEq(t, fmt.Sprintf(`{
		"id": %q, "name": "Backend", "description": null, "matrix_version_id": %q,
		"levels": [], "groups": [], "requirements_count": 0
	}`, matrixID, versionID), detail.Body.String())
}

func TestListMatricesPagination(t *testing.T) {
	id := uuid.MustParse(matrixID)
	next := catalog.Position{MatrixID: id, CreatedAt: time.Date(2026, 12, 9, 8, 0, 0, 123456000, time.UTC)}
	var calls []catalog.ListParams
	router := testRouter(readerStub{list: func(_ context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
		calls = append(calls, params)
		if len(calls) == 1 {
			return catalog.MatrixPage{Items: []catalog.MatrixSummary{{ID: id, Name: "Backend"}}, Next: &next}, nil
		}
		return catalog.MatrixPage{}, nil
	}})

	first := getMatrixResponse(t, router, matricesPath+"?limit=1")
	require.Equal(t, http.StatusOK, first.Code)
	var payload struct {
		NextCursor string `json:"next_cursor"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &payload))
	require.NotEmpty(t, payload.NextCursor)
	require.JSONEq(t, fmt.Sprintf(`{"items":[{"id":%q,"name":"Backend","description":null}],"next_cursor":%q}`,
		matrixID, payload.NextCursor), first.Body.String())

	last := getMatrixResponse(t, router, matricesPath+"?limit=1&cursor="+payload.NextCursor)
	require.Equal(t, http.StatusOK, last.Code)
	require.JSONEq(t, `{"items":[],"next_cursor":null}`, last.Body.String())
	require.Equal(t, []catalog.ListParams{{Limit: 1}, {Limit: 1, After: &next}}, calls)
}

func TestInvalidMatrixRequests(t *testing.T) {
	router := testRouter(readerStub{})
	for _, tc := range []struct {
		name, suffix string
		status       int
		code         string
	}{
		{"non-integer limit", "?limit=1.5", http.StatusBadRequest, "bad_request"},
		{"empty limit", "?limit=", http.StatusBadRequest, "bad_request"},
		{"overflowing limit", "?limit=9223372036854775808", http.StatusBadRequest, "bad_request"},
		{"repeated limit", "?limit=1&limit=2", http.StatusBadRequest, "bad_request"},
		{"zero limit", "?limit=0", http.StatusUnprocessableEntity, "validation_failed"},
		{"negative limit", "?limit=-1", http.StatusUnprocessableEntity, "validation_failed"},
		{"invalid cursor", "?cursor=invalid!", http.StatusUnprocessableEntity, "invalid_cursor"},
		{"empty cursor", "?cursor=", http.StatusUnprocessableEntity, "invalid_cursor"},
		{"repeated cursor", "?cursor=a&cursor=b", http.StatusBadRequest, "bad_request"},
		{"invalid query escaping", "?cursor=%zz", http.StatusBadRequest, "bad_request"},
		{"invalid UUID", "/not-a-uuid", http.StatusBadRequest, "bad_request"},
		{"compact UUID", "/" + strings.ReplaceAll(matrixID, "-", ""), http.StatusBadRequest, "bad_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := getMatrixResponse(t, router, matricesPath+tc.suffix)
			requireProblem(t, res, tc.status, tc.code, matricesPath+strings.Split(tc.suffix, "?")[0])
		})
	}

	res := getMatrixResponse(t, router, matricesPath+"?limit=0")
	require.JSONEq(t, `{
		"type":"/problems/validation-failed", "title":"Request validation failed", "status":422,
		"code":"validation_failed", "detail":null, "request_id":"test-request_40", "instance":"/api/v1/matrices",
		"errors":[{"field":"limit","code":"invalid_value","message":"limit must be between 1 and 200"}]
	}`, res.Body.String())
}

func TestMatrixNotFound(t *testing.T) {
	router := testRouter(readerStub{get: func(context.Context, uuid.UUID) (catalog.MatrixDetail, error) {
		return catalog.MatrixDetail{}, fmt.Errorf("sensitive reader detail: %w", catalog.ErrMatrixNotFound)
	}})
	path := matricesPath + "/" + matrixID
	res := getMatrixResponse(t, router, path)
	requireProblem(t, res, http.StatusNotFound, "not_found", path)
	require.NotContains(t, res.Body.String(), "sensitive reader detail")
}

func TestReaderErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"unexpected failure", errors.New("sensitive reader detail"), http.StatusInternalServerError, "internal"},
		{"invalid SQL", &pgconn.PgError{Code: pgerrcode.UndefinedTable, Message: "sensitive reader detail"}, http.StatusInternalServerError, "internal"},
		{"database unavailable", &pgconn.PgError{Code: pgerrcode.CannotConnectNow, Message: "sensitive reader detail"}, http.StatusServiceUnavailable, "unavailable"},
		{"dependency timeout", context.DeadlineExceeded, http.StatusServiceUnavailable, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := fmt.Errorf("sensitive reader detail: %w", tc.err)
			router := testRouter(readerStub{
				list: func(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
					return catalog.MatrixPage{Items: []catalog.MatrixSummary{{Name: "partial result"}}}, failure
				},
				get: func(context.Context, uuid.UUID) (catalog.MatrixDetail, error) {
					return catalog.MatrixDetail{MatrixSummary: catalog.MatrixSummary{Name: "partial result"}}, failure
				},
			})
			for _, path := range []string{matricesPath, matricesPath + "/" + matrixID} {
				res := getMatrixResponse(t, router, path)
				requireProblem(t, res, tc.status, tc.code, path)
				require.NotContains(t, res.Body.String(), "sensitive reader detail")
				require.NotContains(t, res.Body.String(), "partial result")
				require.Contains(t, res.Body.String(), `"detail":null`)
			}
		})
	}
}

func TestInvalidReaderCursor(t *testing.T) {
	router := testRouter(readerStub{list: func(context.Context, catalog.ListParams) (catalog.MatrixPage, error) {
		return catalog.MatrixPage{Next: &catalog.Position{}}, nil
	}})
	res := getMatrixResponse(t, router, matricesPath)
	requireProblem(t, res, http.StatusInternalServerError, "internal", matricesPath)
}

func TestRequestContextAndGeneratedRequestID(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	checkContext := func(got context.Context) {
		require.Equal(t, ctx.Done(), got.Done())
		require.ErrorIs(t, got.Err(), context.Canceled)
	}
	router := testRouter(readerStub{
		list: func(got context.Context, _ catalog.ListParams) (catalog.MatrixPage, error) {
			checkContext(got)
			return catalog.MatrixPage{}, got.Err()
		},
		get: func(got context.Context, _ uuid.UUID) (catalog.MatrixDetail, error) {
			checkContext(got)
			return catalog.MatrixDetail{}, got.Err()
		},
	})
	for _, path := range []string{matricesPath, matricesPath + "/" + matrixID} {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		req.Header.Set(httpmw.HeaderRequestID, "invalid ID")
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Regexp(t, `^[A-Za-z0-9_-]{1,64}$`, res.Header().Get(httpmw.HeaderRequestID))
		requireProblem(t, res, http.StatusInternalServerError, "internal", path)
	}
}

func requireProblem(t *testing.T, res *httptest.ResponseRecorder, status int, code, path string) {
	t.Helper()
	require.Equal(t, status, res.Code, res.Body.String())
	require.Equal(t, "application/problem+json", res.Header().Get("Content-Type"))
	var body struct {
		Type      string `json:"type"`
		Title     string `json:"title"`
		Status    int    `json:"status"`
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
		Instance  string `json:"instance"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &body))
	require.Equal(t, "/problems/"+strings.ReplaceAll(code, "_", "-"), body.Type)
	require.NotEmpty(t, body.Title)
	require.Equal(t, status, body.Status)
	require.Equal(t, code, body.Code)
	require.NotEmpty(t, body.RequestID)
	require.Equal(t, res.Header().Get(httpmw.HeaderRequestID), body.RequestID)
	require.Equal(t, path, body.Instance)
}
