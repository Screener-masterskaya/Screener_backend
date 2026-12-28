package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

var (
	skillID    = uuid.MustParse("0193a1f0-6f4e-7c2a-9b31-2e6d0b8f4c13")
	categoryID = uuid.MustParse("0193a1e0-1b3d-7f10-8a22-4c5d6e7f8a9b")
	factTypeID = uuid.MustParse("0193a200-2c4e-7a21-9b33-5d6e7f8a9b0c")
	createdAt  = time.Date(2026, 9, 12, 8, 3, 55, 0, time.UTC)
)

type dictionaryStub struct {
	api.DictionaryService // Тесты чтения подменяют только операции чтения.
	listSkillsFn          func(context.Context, model.ListSkillsParams) (model.SkillPage, error)
	listCategoriesFn      func(context.Context, model.ListSkillCategoriesParams) (model.SkillCategoryPage, error)
	listFactTypesFn       func(context.Context, model.ListFactTypesParams) (model.FactTypePage, error)
}

func (s dictionaryStub) ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
	if s.listSkillsFn != nil {
		return s.listSkillsFn(ctx, params)
	}
	return model.SkillPage{}, nil
}

func (s dictionaryStub) ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	if s.listCategoriesFn != nil {
		return s.listCategoriesFn(ctx, params)
	}
	return model.SkillCategoryPage{}, nil
}

func (s dictionaryStub) ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error) {
	if s.listFactTypesFn != nil {
		return s.listFactTypesFn(ctx, params)
	}
	return model.FactTypePage{}, nil
}

func newTestRouter(t *testing.T, service api.DictionaryService) http.Handler {
	t.Helper()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := chi.NewRouter()
	router.Use(httpmw.RequestID)
	api.New(service, nil, log).Register(router, nil, "")
	return router
}

func get(t *testing.T, router http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) gen.Problem {
	t.Helper()

	var problem gen.Problem
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&problem))
	return problem
}

func TestListSkillsDefaults(t *testing.T) {
	var got model.ListSkillsParams
	stub := dictionaryStub{
		listSkillsFn: func(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
			got = params
			return model.SkillPage{Items: []model.Skill{{
				ID:          skillID,
				Key:         "system-design",
				Name:        "System Design",
				Description: "Проектирование сервисов",
				CategoryID:  categoryID,
				Scope:       model.ScopeSystem,
				Active:      true,
				CreatedAt:   createdAt,
				UpdatedAt:   createdAt,
			}}}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.NotEmpty(t, rec.Header().Get(httpmw.HeaderRequestID))

	require.Equal(t, model.DefaultListLimit, got.Limit)
	require.NotNil(t, got.Filter.Active)
	assert.True(t, *got.Filter.Active)
	assert.Empty(t, got.Filter.Scope)
	assert.Empty(t, got.Filter.Search)
	assert.Nil(t, got.Filter.CategoryID)
	assert.Nil(t, got.After)

	var body gen.SkillList
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	require.Len(t, body.Items, 1)
	assert.Equal(t, skillID, body.Items[0].Id)
	assert.Equal(t, "system", string(body.Items[0].Scope))
	require.NotNil(t, body.Items[0].Description)
	assert.Equal(t, "Проектирование сервисов", *body.Items[0].Description)
	assert.Nil(t, body.Items[0].OwnerUserId)
	assert.Nil(t, body.Items[0].OwnerOrganizationId)
	assert.True(t, createdAt.Equal(body.Items[0].CreatedAt))
	assert.Nil(t, body.NextCursor)
}

func TestListSkillsFilters(t *testing.T) {
	var got model.ListSkillsParams
	stub := dictionaryStub{
		listSkillsFn: func(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
			got = params
			return model.SkillPage{}, nil
		},
	}

	query := url.Values{}
	query.Set("category", categoryID.String())
	query.Set("scope", "system")
	query.Set("active", "any")
	query.Set("search", "  PostgreSQL  ")
	query.Set("limit", "10")

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills?"+query.Encode())

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, 10, got.Limit)
	require.NotNil(t, got.Filter.CategoryID)
	assert.Equal(t, categoryID, *got.Filter.CategoryID)
	assert.Equal(t, model.ScopeSystem, got.Filter.Scope)
	assert.Nil(t, got.Filter.Active)
	assert.Equal(t, "PostgreSQL", got.Filter.Search)
}

func TestListSkillsInactiveFilter(t *testing.T) {
	var got model.ListSkillsParams
	stub := dictionaryStub{
		listSkillsFn: func(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
			got = params
			return model.SkillPage{}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills?active=false")

	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, got.Filter.Active)
	assert.False(t, *got.Filter.Active)
}

func TestListSkillsLimitIsClamped(t *testing.T) {
	var got model.ListSkillsParams
	stub := dictionaryStub{
		listSkillsFn: func(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
			got = params
			return model.SkillPage{}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills?limit=500")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, model.MaxListLimit, got.Limit)
}

func TestListSkillsRejectsZeroLimit(t *testing.T) {
	called := false
	stub := dictionaryStub{
		listSkillsFn: func(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
			called = true
			return model.SkillPage{}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills?limit=0")

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

	problem := decodeProblem(t, rec)
	assert.Equal(t, "/problems/validation-failed", problem.Type)
	assert.Equal(t, "validation_failed", problem.Code)
	assert.Equal(t, http.StatusUnprocessableEntity, problem.Status)
	assert.Equal(t, rec.Header().Get(httpmw.HeaderRequestID), problem.RequestId)
	require.NotNil(t, problem.Errors)
	require.Len(t, *problem.Errors, 1)
	assert.Equal(t, "limit", (*problem.Errors)[0].Field)
	assert.False(t, called)
}

func TestListSkillsRejectsMalformedLimit(t *testing.T) {
	rec := get(t, newTestRouter(t, dictionaryStub{}), "/api/v1/skills?limit=abc")

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

	problem := decodeProblem(t, rec)
	assert.Equal(t, "bad_request", problem.Code)
	require.NotNil(t, problem.Errors)
	require.Len(t, *problem.Errors, 1)
	assert.Equal(t, "limit", (*problem.Errors)[0].Field)
}

func TestListSkillsRejectsUnknownScope(t *testing.T) {
	rec := get(t, newTestRouter(t, dictionaryStub{}), "/api/v1/skills?scope=global")

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	problem := decodeProblem(t, rec)
	assert.Equal(t, "validation_failed", problem.Code)
	require.NotNil(t, problem.Errors)
	assert.Equal(t, "scope", (*problem.Errors)[0].Field)
}

func TestListEndpointsRejectInvalidSearch(t *testing.T) {
	tests := []struct {
		name   string
		target string
	}{
		{"skills NUL", "/api/v1/skills?search=%00"},
		{"skills invalid UTF-8", "/api/v1/skills?search=%FF"},
		{"categories NUL", "/api/v1/skill-categories?search=%00"},
		{"fact types invalid UTF-8", "/api/v1/fact-types?search=%FF"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, newTestRouter(t, dictionaryStub{}), tc.target)

			require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			problem := decodeProblem(t, rec)
			assert.Equal(t, "validation_failed", problem.Code)
			require.NotNil(t, problem.Errors)
			require.Len(t, *problem.Errors, 1)
			assert.Equal(t, "search", (*problem.Errors)[0].Field)
		})
	}
}

func TestCursorWithNULKeyIsRejected(t *testing.T) {
	stub := dictionaryStub{
		listCategoriesFn: func(context.Context, model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
			return model.SkillCategoryPage{
				Items: []model.SkillCategory{{ID: categoryID, Key: "databases", Name: "Базы данных"}},
				NextCursor: &model.SkillCategoryCursor{
					Key: "databases",
					ID:  categoryID,
				},
			}, nil
		},
	}
	router := newTestRouter(t, stub)

	first := get(t, router, "/api/v1/skill-categories?limit=1")
	require.Equal(t, http.StatusOK, first.Code)

	var body gen.SkillCategoryList
	require.NoError(t, json.NewDecoder(first.Body).Decode(&body))
	require.NotNil(t, body.NextCursor)

	tampered := cursorWithKey(t, *body.NextCursor, "databases\x00tail")
	second := get(t, router, "/api/v1/skill-categories?limit=1&cursor="+url.QueryEscape(tampered))

	require.Equal(t, http.StatusUnprocessableEntity, second.Code)
	problem := decodeProblem(t, second)
	assert.Equal(t, "invalid_cursor", problem.Code)
}

func cursorWithKey(t *testing.T, cursor, key string) string {
	t.Helper()

	data, err := base64.RawURLEncoding.DecodeString(cursor)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(data, &payload))
	payload["k"] = key

	data, err = json.Marshal(payload)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(data)
}

func TestListSkillsRejectsMalformedCategory(t *testing.T) {
	rec := get(t, newTestRouter(t, dictionaryStub{}), "/api/v1/skills?category=not-a-uuid")

	require.Equal(t, http.StatusBadRequest, rec.Code)
	problem := decodeProblem(t, rec)
	assert.Equal(t, "bad_request", problem.Code)
	require.NotNil(t, problem.Errors)
	assert.Equal(t, "category", (*problem.Errors)[0].Field)
}

func TestListSkillsRejectsInvalidCursor(t *testing.T) {
	rec := get(t, newTestRouter(t, dictionaryStub{}), "/api/v1/skills?cursor=not-a-cursor")

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	problem := decodeProblem(t, rec)
	assert.Equal(t, "/problems/invalid-cursor", problem.Type)
	assert.Equal(t, "invalid_cursor", problem.Code)
}

func TestListSkillsCursorIsBoundToFilters(t *testing.T) {
	calls := 0
	stub := dictionaryStub{
		listSkillsFn: func(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
			calls++
			return model.SkillPage{
				Items:      []model.Skill{{ID: skillID, CreatedAt: createdAt}},
				NextCursor: &model.SkillCursor{CreatedAt: createdAt, ID: skillID},
			}, nil
		},
	}
	router := newTestRouter(t, stub)

	first := get(t, router, "/api/v1/skills?limit=1")
	require.Equal(t, http.StatusOK, first.Code)
	var firstBody gen.SkillList
	require.NoError(t, json.NewDecoder(first.Body).Decode(&firstBody))
	require.NotNil(t, firstBody.NextCursor)

	second := get(t, router, "/api/v1/skills?limit=1&search=other&cursor="+url.QueryEscape(*firstBody.NextCursor))
	require.Equal(t, http.StatusUnprocessableEntity, second.Code)
	assert.Equal(t, 1, calls)

	problem := decodeProblem(t, second)
	assert.Equal(t, "invalid_cursor", problem.Code)
}

func TestListSkillsCursorIsBoundToActiveFilter(t *testing.T) {
	stub := dictionaryStub{
		listSkillsFn: func(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
			return model.SkillPage{
				Items:      []model.Skill{{ID: skillID, CreatedAt: createdAt}},
				NextCursor: &model.SkillCursor{CreatedAt: createdAt, ID: skillID},
			}, nil
		},
	}
	router := newTestRouter(t, stub)

	first := get(t, router, "/api/v1/skills?limit=1")
	require.Equal(t, http.StatusOK, first.Code)
	var body gen.SkillList
	require.NoError(t, json.NewDecoder(first.Body).Decode(&body))
	require.NotNil(t, body.NextCursor)

	second := get(t, router, "/api/v1/skills?limit=1&active=false&cursor="+url.QueryEscape(*body.NextCursor))
	require.Equal(t, http.StatusUnprocessableEntity, second.Code)
	assert.Equal(t, "invalid_cursor", decodeProblem(t, second).Code)
}

func TestListSkillsPaginatesWithCursor(t *testing.T) {
	var got model.ListSkillsParams
	stub := dictionaryStub{
		listSkillsFn: func(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
			got = params
			return model.SkillPage{
				Items:      []model.Skill{{ID: skillID, CreatedAt: createdAt}},
				NextCursor: &model.SkillCursor{CreatedAt: createdAt, ID: skillID},
			}, nil
		},
	}
	router := newTestRouter(t, stub)

	first := get(t, router, "/api/v1/skills?limit=1")
	require.Equal(t, http.StatusOK, first.Code)
	var body gen.SkillList
	require.NoError(t, json.NewDecoder(first.Body).Decode(&body))
	require.NotNil(t, body.NextCursor)

	second := get(t, router, "/api/v1/skills?limit=1&cursor="+url.QueryEscape(*body.NextCursor))
	require.Equal(t, http.StatusOK, second.Code)
	require.NotNil(t, got.After)
	assert.Equal(t, skillID, got.After.ID)
	assert.True(t, createdAt.Equal(got.After.CreatedAt))
}

func TestListSkillsServiceErrorIsInternal(t *testing.T) {
	stub := dictionaryStub{
		listSkillsFn: func(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
			return model.SkillPage{}, errors.New("database is down")
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skills")

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

	problem := decodeProblem(t, rec)
	assert.Equal(t, "internal", problem.Code)
	assert.Equal(t, "/problems/internal", problem.Type)
	assert.Nil(t, problem.Detail)
	assert.Equal(t, rec.Header().Get(httpmw.HeaderRequestID), problem.RequestId)
	assert.NotContains(t, rec.Body.String(), "database is down")
}

func TestListSkillCategories(t *testing.T) {
	var got model.ListSkillCategoriesParams
	stub := dictionaryStub{
		listCategoriesFn: func(_ context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
			got = params
			return model.SkillCategoryPage{
				Items: []model.SkillCategory{{ID: categoryID, Key: "databases", Name: "Базы данных"}},
				NextCursor: &model.SkillCategoryCursor{
					Key: "databases",
					ID:  categoryID,
				},
			}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/skill-categories?limit=5&search=%20data%20")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, 5, got.Limit)
	assert.Equal(t, "data", got.Filter.Search)

	var body gen.SkillCategoryList
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	require.Len(t, body.Items, 1)
	assert.Equal(t, "databases", body.Items[0].Key)
	require.NotNil(t, body.NextCursor)
}

func TestListFactTypes(t *testing.T) {
	var got model.ListFactTypesParams
	stub := dictionaryStub{
		listFactTypesFn: func(_ context.Context, params model.ListFactTypesParams) (model.FactTypePage, error) {
			got = params
			return model.FactTypePage{
				Items: []model.FactType{{ID: factTypeID, Key: "code-review", Name: "Code Review"}},
			}, nil
		},
	}

	rec := get(t, newTestRouter(t, stub), "/api/v1/fact-types")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, model.DefaultListLimit, got.Limit)

	var body gen.FactTypeList
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	require.Len(t, body.Items, 1)
	assert.Equal(t, "code-review", body.Items[0].Key)
	assert.Nil(t, body.NextCursor)
}

func TestRequestIDIsReusedInProblem(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/skills?limit=0", nil)
	req.Header.Set(httpmw.HeaderRequestID, "test-request-123")
	rec := httptest.NewRecorder()

	newTestRouter(t, dictionaryStub{}).ServeHTTP(rec, req)

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, "test-request-123", rec.Header().Get(httpmw.HeaderRequestID))
	problem := decodeProblem(t, rec)
	assert.Equal(t, "test-request-123", problem.RequestId)
}
