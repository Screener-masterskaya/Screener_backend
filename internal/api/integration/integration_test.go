package integration_test

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/repository"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

var (
	testPool     *pgxpool.Pool
	writeSchemas api.DictionaryWriteSchemas
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) (exitCode int) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var err error
	writeSchemas, err = api.LoadDictionaryWriteSchemas("../../../api/openapi.yaml")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("dictionary_api"),
		tcpostgres.WithUsername("dictionary"),
		tcpostgres.WithPassword("test-password"),
		tcpostgres.BasicWaitStrategies(),
	)
	if container != nil {
		defer func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			if err := container.Terminate(cleanupCtx); err != nil {
				fmt.Fprintln(os.Stderr, "remove test container:", err)
				exitCode = 1
			}
		}()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "start test postgres:", err)
		return 1
	}

	databaseURL, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, "get test database URL:", err)
		return 1
	}
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open migration connection:", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "close migration connection:", err)
			exitCode = 1
		}
	}()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../../migrations"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "prepare test migrations:", err)
		return 1
	}
	if _, err := provider.Up(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "apply test migrations:", err)
		return 1
	}

	testPool, err = pgxpool.New(ctx, databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open test pool:", err)
		return 1
	}
	defer testPool.Close()

	return m.Run()
}

var (
	catBackend = uuid.MustParse("0193b000-0000-7000-8000-000000000101")
	catData    = uuid.MustParse("0193b000-0000-7000-8000-000000000102")
	catQuality = uuid.MustParse("0193b000-0000-7000-8000-000000000103")

	skillPostgres     = uuid.MustParse("0193b000-0000-7000-8000-000000000001")
	skillSystemDesign = uuid.MustParse("0193b000-0000-7000-8000-000000000002")
	skillCodeReview   = uuid.MustParse("0193b000-0000-7000-8000-000000000003")
	skillJQuery       = uuid.MustParse("0193b000-0000-7000-8000-000000000004")
	skillPersonal     = uuid.MustParse("0193b000-0000-7000-8000-000000000005")
	skillOrg          = uuid.MustParse("0193b000-0000-7000-8000-000000000006")

	userID = uuid.MustParse("0193b000-0000-7000-8000-000000000301")
	orgID  = uuid.MustParse("0193b000-0000-7000-8000-000000000302")
)

func prepareIntegration(t *testing.T) {
	t.Helper()

	_, err := testPool.Exec(t.Context(), `
		TRUNCATE evidence_signals, skills, skill_categories, fact_types, users, organizations CASCADE`)
	require.NoError(t, err)

	_, err = testPool.Exec(t.Context(), `
		INSERT INTO skill_categories (id, key, name) VALUES
			($1, 'backend', 'Бэкенд'),
			($2, 'databases', 'Базы данных'),
			($3, 'quality', 'Качество')`,
		catBackend, catData, catQuality,
	)
	require.NoError(t, err)

	_, err = testPool.Exec(t.Context(), `
		INSERT INTO fact_types (key, name) VALUES
			('code-review', 'Code Review'),
			('migration', 'Migration'),
			('architecture-decision', 'Architecture Decision')`)
	require.NoError(t, err)

	_, err = testPool.Exec(t.Context(),
		"INSERT INTO users (id, display_name) VALUES ($1, 'Тестовый пользователь')", userID)
	require.NoError(t, err)
	_, err = testPool.Exec(t.Context(),
		"INSERT INTO organizations (id, name) VALUES ($1, 'Тестовая организация')", orgID)
	require.NoError(t, err)

	skills := []struct {
		id          uuid.UUID
		key         string
		name        string
		description string
		categoryID  uuid.UUID
		scope       string
		ownerUser   *uuid.UUID
		ownerOrg    *uuid.UUID
		active      bool
		createdAt   time.Time
	}{
		{skillPostgres, "postgresql", "PostgreSQL", "Работа с PostgreSQL", catData, "system", nil, nil, true, time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)},
		{skillSystemDesign, "system-design", "System Design", "", catBackend, "system", nil, nil, true, time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)},
		{skillCodeReview, "code-review", "Code Review", "Ревью кода", catQuality, "system", nil, nil, true, time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)},
		{skillJQuery, "jquery", "jQuery", "", catQuality, "system", nil, nil, false, time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)},
		{skillPersonal, "personal-skill", "Personal Skill", "", catBackend, "personal", &userID, nil, true, time.Date(2026, 1, 1, 13, 0, 0, 0, time.UTC)},
		{skillOrg, "org-skill", "Org Skill", "", catBackend, "organization", nil, &orgID, true, time.Date(2026, 1, 1, 14, 0, 0, 0, time.UTC)},
	}
	for _, skill := range skills {
		_, err := testPool.Exec(t.Context(), `
			INSERT INTO skills
				(id, key, name, description, category_id, scope, owner_user_id, owner_organization_id, active, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)`,
			skill.id, skill.key, skill.name, skill.description, skill.categoryID, skill.scope,
			skill.ownerUser, skill.ownerOrg, skill.active, skill.createdAt,
		)
		require.NoError(t, err)
	}
}

const dictionaryWriteToken = "integration-dictionary-token"

func newRouter(t *testing.T) http.Handler {
	t.Helper()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := chi.NewRouter()
	router.Use(httpmw.RequestID)
	api.New(service.New(repository.New(testPool)), nil, log).Register(router, writeSchemas, dictionaryWriteToken)
	return router
}

func get(t *testing.T, router http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func decodeSkills(t *testing.T, rec *httptest.ResponseRecorder) gen.SkillList {
	t.Helper()

	var page gen.SkillList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	return page
}

func skillKeys(items []gen.Skill) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}

func TestDictionaryWrites(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)
	write := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Dictionary-Token", dictionaryWriteToken)
		req.Header.Set("Content-Type", "application/json")
		if method == http.MethodPatch {
			req.Header.Set("Content-Type", "application/merge-patch+json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		require.NotContains(t, rec.Body.String(), dictionaryWriteToken)
		require.NotContains(t, fmt.Sprint(rec.Header()), dictionaryWriteToken)
		return rec
	}

	categoryResponse := write(http.MethodPost, "/api/v1/skill-categories",
		`{"key":"security","name":"Security"}`, http.StatusCreated)
	categoryPath := categoryResponse.Header().Get("Location")
	var category gen.SkillCategory
	require.NoError(t, json.Unmarshal(categoryResponse.Body.Bytes(), &category))
	require.Equal(t, "/api/v1/skill-categories/"+category.Id.String(), categoryPath)
	rename := write(http.MethodPatch, categoryPath, `{"name":"Application security"}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(rename.Body.Bytes(), &category))
	require.Equal(t, "Application security", category.Name)
	require.Equal(t, "security", category.Key)

	createSkill := fmt.Sprintf(`{"key":"app-security","name":"App Security","category_id":%q,"scope":"system","description":"Review"}`, category.Id.String())
	skillResponse := write(http.MethodPost, "/api/v1/skills", createSkill, http.StatusCreated)
	skillPath := skillResponse.Header().Get("Location")
	var skill gen.Skill
	require.NoError(t, json.Unmarshal(skillResponse.Body.Bytes(), &skill))
	require.Equal(t, "/api/v1/skills/"+skill.Id.String(), skillPath)
	require.True(t, skill.Active)
	for _, scope := range []struct {
		name         gen.SkillScope
		ownerID      uuid.UUID
		userID       *uuid.UUID
		organization *uuid.UUID
	}{
		{gen.SkillScopePersonal, userID, &userID, nil},
		{gen.SkillScopeOrganization, orgID, nil, &orgID},
	} {
		body := fmt.Sprintf(`{"key":"app-security","name":"App Security","category_id":%q,"scope":%q,"owner_id":%q}`,
			category.Id.String(), scope.name, scope.ownerID.String())
		response := write(http.MethodPost, "/api/v1/skills", body, http.StatusCreated)
		var owned gen.Skill
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &owned))
		require.Equal(t, scope.name, owned.Scope)
		require.Equal(t, scope.userID, owned.OwnerUserId)
		require.Equal(t, scope.organization, owned.OwnerOrganizationId)
	}

	for _, mutation := range []struct{ path, body string }{
		{skillPath, `{"key":"app-security"}`},
		{categoryPath, `{"key":null,"name":"Other"}`},
	} {
		badRequest := write(http.MethodPatch, mutation.path, mutation.body, http.StatusBadRequest)
		require.Equal(t, "application/problem+json", badRequest.Header().Get("Content-Type"))
	}
	invalidBody := write(http.MethodPatch, skillPath, `{"active":null}`, http.StatusUnprocessableEntity)
	var invalidBodyProblem gen.Problem
	require.NoError(t, json.Unmarshal(invalidBody.Body.Bytes(), &invalidBodyProblem))
	require.NotNil(t, invalidBodyProblem.Errors)
	require.Len(t, *invalidBodyProblem.Errors, 1)
	require.Equal(t, "active", (*invalidBodyProblem.Errors)[0].Field)
	write(http.MethodPatch, skillPath, "{\"description\":\"\xff\"}", http.StatusBadRequest)
	write(http.MethodPatch, skillPath, `{"owner_id":null}`, http.StatusUnprocessableEntity)
	write(http.MethodPatch, skillPath, `{"description":"`+strings.Repeat("x", 1<<20)+`"}`, http.StatusRequestEntityTooLarge)
	write(http.MethodPost, "/api/v1/skills", createSkill, http.StatusConflict)
	patch := httptest.NewRequest(http.MethodPatch, skillPath, strings.NewReader(`{"name":"Application Security","active":false}`))
	patch.Header.Set("X-Dictionary-Token", dictionaryWriteToken)
	patch.Header.Set("Content-Type", "text/plain")
	patchResponse := httptest.NewRecorder()
	router.ServeHTTP(patchResponse, patch)
	require.Equal(t, http.StatusOK, patchResponse.Code, patchResponse.Body.String())
	searchPath := "/api/v1/skills?search=app-security"
	require.Empty(t, decodeSkills(t, get(t, router, searchPath)).Items)
	inactive := decodeSkills(t, get(t, router, searchPath+"&active=false")).Items
	require.Len(t, inactive, 1)
	require.NotNil(t, inactive[0].Description)
	require.Equal(t, "Review", *inactive[0].Description)

	write(http.MethodPatch, skillPath, `{"description":null,"active":true}`, http.StatusOK)
	active := decodeSkills(t, get(t, router, searchPath)).Items
	require.Len(t, active, 1)
	require.Equal(t, skill.Id, active[0].Id)
	require.Equal(t, "Application Security", active[0].Name)
	require.Nil(t, active[0].Description)
}

func TestSkillsDefaultHidesInactiveAndNonSystem(t *testing.T) {
	prepareIntegration(t)

	rec := get(t, newRouter(t), "/api/v1/skills")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))

	page := decodeSkills(t, rec)
	assert.Equal(t, []string{"postgresql", "system-design", "code-review"}, skillKeys(page.Items))
	assert.Nil(t, page.NextCursor)
	for _, item := range page.Items {
		assert.Equal(t, "system", string(item.Scope))
		assert.True(t, item.Active)
	}
}

func TestSkillsActiveFilter(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	inactive := decodeSkills(t, get(t, router, "/api/v1/skills?active=false"))
	assert.Equal(t, []string{"jquery"}, skillKeys(inactive.Items))

	all := decodeSkills(t, get(t, router, "/api/v1/skills?active=any"))
	assert.Equal(t, []string{"postgresql", "system-design", "code-review", "jquery"}, skillKeys(all.Items))
	assert.False(t, all.Items[3].Active)

	active := decodeSkills(t, get(t, router, "/api/v1/skills?active=true"))
	assert.Equal(t, []string{"postgresql", "system-design", "code-review"}, skillKeys(active.Items))
}

func TestSkillsScopeFilterKeepsMVPSystemOnly(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	for _, scope := range []string{"organization", "personal"} {
		t.Run(scope, func(t *testing.T) {
			rec := get(t, router, "/api/v1/skills?scope="+scope)
			require.Equal(t, http.StatusOK, rec.Code)
			page := decodeSkills(t, rec)
			assert.Empty(t, page.Items)
			assert.Nil(t, page.NextCursor)
		})
	}

	system := decodeSkills(t, get(t, router, "/api/v1/skills?scope=system"))
	assert.Equal(t, []string{"postgresql", "system-design", "code-review"}, skillKeys(system.Items))
}

func TestSkillsCategoryAndSearchFilters(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	tests := []struct {
		name   string
		query  string
		expect []string
	}{
		{"category", "?category=" + catData.String(), []string{"postgresql"}},
		{"search by name", "?search=postgres", []string{"postgresql"}},
		{"search by key", "?search=code-review", []string{"code-review"}},
		{"search case insensitive", "?search=SYSTEM", []string{"system-design"}},
		{"search trimmed", "?search=%20%20design%20%20", []string{"system-design"}},
		{"search literal percent", "?search=%25", []string{}},
		{"search no match", "?search=absent", []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, router, "/api/v1/skills"+tc.query)
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tc.expect, skillKeys(decodeSkills(t, rec).Items))
		})
	}
}

func TestSkillsPagination(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	var (
		seen   []string
		cursor string
	)
	for pageNumber := 0; pageNumber < 10; pageNumber++ {
		target := "/api/v1/skills?limit=1"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}

		rec := get(t, router, target)
		require.Equal(t, http.StatusOK, rec.Code)

		page := decodeSkills(t, rec)
		require.Len(t, page.Items, 1)
		seen = append(seen, page.Items[0].Key)

		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}

	assert.Equal(t, []string{"postgresql", "system-design", "code-review"}, seen)
}

func TestSkillsCursorIsBoundToFilters(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	first := decodeSkills(t, get(t, router, "/api/v1/skills?limit=1"))
	require.NotNil(t, first.NextCursor)

	rec := get(t, router, "/api/v1/skills?limit=1&search=postgres&cursor="+url.QueryEscape(*first.NextCursor))
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	var problem gen.Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
	assert.Equal(t, "invalid_cursor", problem.Code)
}

func TestSkillCategoriesAndPagination(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	all := get(t, router, "/api/v1/skill-categories")
	require.Equal(t, http.StatusOK, all.Code)
	var page gen.SkillCategoryList
	require.NoError(t, json.Unmarshal(all.Body.Bytes(), &page))
	keys := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		keys = append(keys, item.Key)
	}
	assert.Equal(t, []string{"backend", "databases", "quality"}, keys)

	search := get(t, router, "/api/v1/skill-categories?search=data")
	require.Equal(t, http.StatusOK, search.Code)
	var searched gen.SkillCategoryList
	require.NoError(t, json.Unmarshal(search.Body.Bytes(), &searched))
	require.Len(t, searched.Items, 1)
	assert.Equal(t, "databases", searched.Items[0].Key)

	var (
		paged  []string
		cursor string
	)
	for i := 0; i < 10; i++ {
		target := "/api/v1/skill-categories?limit=1"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}
		rec := get(t, router, target)
		require.Equal(t, http.StatusOK, rec.Code)

		var body gen.SkillCategoryList
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Len(t, body.Items, 1)
		paged = append(paged, body.Items[0].Key)

		if body.NextCursor == nil {
			break
		}
		cursor = *body.NextCursor
	}
	assert.Equal(t, []string{"backend", "databases", "quality"}, paged)
}

func TestFactTypesAndPagination(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	rec := get(t, router, "/api/v1/fact-types")
	require.Equal(t, http.StatusOK, rec.Code)

	var page gen.FactTypeList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	keys := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		keys = append(keys, item.Key)
	}
	assert.Equal(t, []string{"architecture-decision", "code-review", "migration"}, keys)

	search := get(t, router, "/api/v1/fact-types?search=review")
	require.Equal(t, http.StatusOK, search.Code)
	var searched gen.FactTypeList
	require.NoError(t, json.Unmarshal(search.Body.Bytes(), &searched))
	require.Len(t, searched.Items, 1)
	assert.Equal(t, "code-review", searched.Items[0].Key)
}

func TestDictionaryProblemResponses(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	tests := []struct {
		name       string
		target     string
		status     int
		code       string
		problemURI string
	}{
		{"zero limit", "/api/v1/skills?limit=0", http.StatusUnprocessableEntity, "validation_failed", "/problems/validation-failed"},
		{"malformed limit", "/api/v1/skills?limit=abc", http.StatusBadRequest, "bad_request", "/problems/bad-request"},
		{"malformed cursor", "/api/v1/skills?cursor=not-a-cursor", http.StatusUnprocessableEntity, "invalid_cursor", "/problems/invalid-cursor"},
		{"malformed category", "/api/v1/skills?category=not-a-uuid", http.StatusBadRequest, "bad_request", "/problems/bad-request"},
		{"NUL search skills", "/api/v1/skills?search=%00", http.StatusUnprocessableEntity, "validation_failed", "/problems/validation-failed"},
		{"invalid UTF-8 search skills", "/api/v1/skills?search=%FF", http.StatusUnprocessableEntity, "validation_failed", "/problems/validation-failed"},
		{"NUL search categories", "/api/v1/skill-categories?search=%00", http.StatusUnprocessableEntity, "validation_failed", "/problems/validation-failed"},
		{"invalid UTF-8 search fact types", "/api/v1/fact-types?search=%FF", http.StatusUnprocessableEntity, "validation_failed", "/problems/validation-failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := get(t, router, tc.target)
			require.Equal(t, tc.status, rec.Code)
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

			var problem gen.Problem
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
			assert.Equal(t, tc.code, problem.Code)
			assert.Equal(t, tc.problemURI, problem.Type)
			assert.Equal(t, tc.status, problem.Status)
			assert.Equal(t, rec.Header().Get(httpmw.HeaderRequestID), problem.RequestId)
			assert.NotEmpty(t, problem.RequestId)
		})
	}
}

func TestCursorWithNULKeyIsRejected(t *testing.T) {
	prepareIntegration(t)
	router := newRouter(t)

	first := get(t, router, "/api/v1/skill-categories?limit=1")
	require.Equal(t, http.StatusOK, first.Code)

	var page gen.SkillCategoryList
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &page))
	require.NotNil(t, page.NextCursor)

	cursor := cursorWithNULKey(t, *page.NextCursor)
	second := get(t, router, "/api/v1/skill-categories?limit=1&cursor="+url.QueryEscape(cursor))

	require.Equal(t, http.StatusUnprocessableEntity, second.Code)
	var problem gen.Problem
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &problem))
	assert.Equal(t, "invalid_cursor", problem.Code)
}

func cursorWithNULKey(t *testing.T, cursor string) string {
	t.Helper()

	data, err := base64.RawURLEncoding.DecodeString(cursor)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(data, &payload))
	payload["k"] = "databases\x00tail"

	data, err = json.Marshal(payload)
	require.NoError(t, err)
	return base64.RawURLEncoding.EncodeToString(data)
}

func TestSkillsResponseShape(t *testing.T) {
	prepareIntegration(t)

	rec := get(t, newRouter(t), "/api/v1/skills?search=system-design")
	require.Equal(t, http.StatusOK, rec.Code)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	require.Contains(t, raw, "next_cursor")
	assert.Nil(t, raw["next_cursor"])

	items, ok := raw["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	item, ok := items[0].(map[string]any)
	require.True(t, ok)

	assert.Contains(t, item, "description")
	assert.Nil(t, item["description"])
	assert.Contains(t, item, "owner_user_id")
	assert.Nil(t, item["owner_user_id"])
	assert.Contains(t, item, "owner_organization_id")
	assert.Nil(t, item["owner_organization_id"])
	assert.Equal(t, "system", item["scope"])

	created, ok := item["created_at"].(string)
	require.True(t, ok)
	assert.Equal(t, "2026-01-01T11:00:00Z", created)
}
