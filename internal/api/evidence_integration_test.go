package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
)

type evidenceWorld struct {
	owner, stranger      uuid.UUID
	factType             uuid.UUID
	sqlSkill, cacheSkill uuid.UUID
	sqlReq               uuid.UUID
	track                uuid.UUID
}

func evidenceDatabase(t *testing.T) (*pgxpool.Pool, evidenceWorld) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	if container != nil {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			assert.NoError(t, container.Terminate(ctx))
		})
	}
	require.NoError(t, err)
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer db.Close()
	migrations, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	require.NoError(t, err)
	_, err = migrations.Up(ctx)
	require.NoError(t, err)

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	w := evidenceWorld{owner: uuid.New(), stranger: uuid.New(), factType: uuid.New(),
		sqlSkill: uuid.New(), cacheSkill: uuid.New(), sqlReq: uuid.New(), track: uuid.New()}
	matrix, version, level, group, msSQL, category := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, query, args...)
		require.NoError(t, err, query)
	}
	exec(`INSERT INTO users (id, display_name) VALUES ($1, 'Owner'), ($2, 'Stranger')`, w.owner, w.stranger)
	exec(`INSERT INTO fact_types (id, key, name) VALUES ($1, 'code-review', 'Code Review')`, w.factType)
	exec(`INSERT INTO skill_categories (id, key, name) VALUES ($1, 'databases', 'Databases')`, category)
	exec(`INSERT INTO skills (id, key, name, category_id, scope, active) VALUES
		($1, 'sql', 'SQL', $3, 'system', true), ($2, 'caching', 'Caching', $3, 'system', true)`, w.sqlSkill, w.cacheSkill, category)
	exec(`INSERT INTO matrices (id, name, scope, visibility) VALUES ($1, 'Backend', 'system', 'public')`, matrix)
	exec(`INSERT INTO matrix_versions (id, matrix_id, version_no, status, published_at) VALUES ($1, $2, 1, 'published', now())`, version, matrix)
	exec(`INSERT INTO levels (id, matrix_version_id, key, name, position) VALUES ($1, $2, 'e1', 'E1', 1)`, level, version)
	exec(`INSERT INTO competency_groups (id, matrix_version_id, logical_id, name, position) VALUES ($1, $2, gen_random_uuid(), 'Data', 1)`, group, version)
	exec(`INSERT INTO matrix_skills (id, matrix_version_id, skill_id, group_id, position) VALUES ($1, $2, $3, $4, 1)`, msSQL, version, w.sqlSkill, group)
	exec(`INSERT INTO level_requirements (id, matrix_version_id, logical_id, matrix_skill_id, level_id, description)
		VALUES ($1, $2, gen_random_uuid(), $3, $4, 'Пишет запрос с соединением таблиц')`, w.sqlReq, version, msSQL, level)
	exec(`INSERT INTO user_matrices (id, user_id, matrix_version_id, current_level_id, target_level_id) VALUES ($1, $2, $3, $4, $4)`,
		w.track, w.owner, version, level)
	return pool, w
}

// insertSuggestion stands in for the batch import of #65.
func insertSuggestion(t *testing.T, pool *pgxpool.Pool, w evidenceWorld, title string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	require.NoError(t, pool.QueryRow(context.Background(), `
		INSERT INTO evidence (user_id, created_by, title, fact_type_id, period_from, period_to, source, external_id, status)
		VALUES ($1, $1, $2, $3, '2026-10-01', '2026-12-31', 'ai_import', $4, 'suggested') RETURNING id`,
		w.owner, title, w.factType, "ai_import:"+title).Scan(&id))
	_, err := pool.Exec(context.Background(), `
		INSERT INTO evidence_match (evidence_id, skill_id, confidence, reason, proposed_by) VALUES ($1, $2, 0.9, 'агент', $3)`,
		id, w.cacheSkill, w.owner)
	require.NoError(t, err)
	return id
}

func TestEvidenceAPI(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	pool, w := evidenceDatabase(t)

	type userKey struct{}
	router := chi.NewRouter()
	RegisterEvidenceRoutes(router, evidence.NewRepository(pool), slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(ctx context.Context) (uuid.UUID, bool) { id, ok := ctx.Value(userKey{}).(uuid.UUID); return id, ok })

	call := func(t *testing.T, who uuid.UUID, method, path string, body any, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		switch b := body.(type) {
		case nil:
		case string:
			buf.WriteString(b)
		default:
			require.NoError(t, json.NewEncoder(&buf).Encode(b))
		}
		req := httptest.NewRequest(method, path, &buf)
		if who != uuid.Nil {
			req = req.WithContext(context.WithValue(req.Context(), userKey{}, who))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, wantStatus, rec.Code, rec.Body.String())
		if wantStatus >= 400 {
			assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
		}
		return rec
	}
	decode := func(t *testing.T, rec *httptest.ResponseRecorder) gen.OwnerEvidence {
		t.Helper()
		var ev gen.OwnerEvidence
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &ev))
		return ev
	}
	problemCode := func(t *testing.T, rec *httptest.ResponseRecorder) string {
		t.Helper()
		var p gen.Problem
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
		return p.Code
	}
	newFact := func(title string, extra map[string]any) map[string]any {
		body := map[string]any{
			"title": title, "description": "Подробности", "fact_type_id": w.factType, "period": "2026-Q4",
			"source": "github", "source_url": "https://example.com/pr/1", "external_id": "github:org/repo:pr:" + title,
			"links": []map[string]any{{"skill_id": w.sqlSkill, "requirement_id": w.sqlReq, "user_matrix_id": w.track, "reason": "SQL в PR"}},
		}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	const base = "/api/v1/evidence"

	t.Run("no session is 401", func(t *testing.T) {
		rec := call(t, uuid.Nil, http.MethodGet, base, nil, http.StatusUnauthorized)
		assert.Equal(t, "unauthenticated", problemCode(t, rec))
	})

	var created gen.OwnerEvidence
	t.Run("create returns 201 with Location, a repeat returns the same fact with 200", func(t *testing.T) {
		rec := call(t, w.owner, http.MethodPost, base, newFact("roundtrip", nil), http.StatusCreated)
		created = decode(t, rec)
		assert.Equal(t, base+"/"+created.Id.String(), rec.Header().Get("Location"))
		assert.Equal(t, gen.EvidenceStatus("accepted"), created.Status)
		assert.Equal(t, "roundtrip", created.Title)
		assert.Equal(t, "Подробности", *created.Description)
		assert.Equal(t, w.factType, created.FactTypeId)
		assert.Equal(t, "Code Review", created.FactTypeName)
		assert.Equal(t, "2026-Q4", *created.Period)
		assert.Equal(t, "2026-10-01", created.PeriodFrom.String())
		assert.Equal(t, "2026-12-31", created.PeriodTo.String())
		assert.Equal(t, gen.EvidenceSource("github"), created.Source)
		assert.Equal(t, "https://example.com/pr/1", *created.SourceUrl)
		assert.Equal(t, "github:org/repo:pr:roundtrip", *created.ExternalId)
		require.Len(t, created.Matches, 1)
		assert.Nil(t, created.Matches[0].Confidence)
		require.NotNil(t, created.Matches[0].SkillName)
		assert.Equal(t, "SQL", *created.Matches[0].SkillName)
		require.Len(t, created.Skills, 1)
		assert.Equal(t, "SQL", created.Skills[0].SkillName)
		require.Len(t, created.Requirements, 1)
		assert.Equal(t, "SQL", created.Requirements[0].SkillName)
		assert.Equal(t, "Пишет запрос с соединением таблиц", created.Requirements[0].CriterionText)

		again := decode(t, call(t, w.owner, http.MethodPost, base, newFact("roundtrip", nil), http.StatusOK))
		assert.Equal(t, created.Id, again.Id)
	})

	t.Run("bad input", func(t *testing.T) {
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPost, base, newFact("no-links", map[string]any{"links": []any{}}), http.StatusUnprocessableEntity)))
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPost, base, newFact("bad-prefix", map[string]any{"external_id": "jira:BILL-1"}), http.StatusUnprocessableEntity)))
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPost, base, newFact("no-period", map[string]any{"period": ""}), http.StatusUnprocessableEntity)))
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPost, base, newFact("js-url", map[string]any{"source_url": "javascript:alert(1)"}), http.StatusUnprocessableEntity)))
		assert.Equal(t, "bad_request", problemCode(t, call(t, w.owner, http.MethodPost, base, newFact("unknown", map[string]any{"owner": "me"}), http.StatusBadRequest)))
		assert.Equal(t, "bad_request", problemCode(t, call(t, w.owner, http.MethodPost, base, "{not json", http.StatusBadRequest)))
		assert.Equal(t, "bad_request", problemCode(t, call(t, w.owner, http.MethodGet, base+"/not-a-uuid", nil, http.StatusBadRequest)))
	})

	t.Run("another user's fact is 404 for read, edit and delete", func(t *testing.T) {
		path := base + "/" + created.Id.String()
		assert.Equal(t, "not_found", problemCode(t, call(t, w.stranger, http.MethodGet, path, nil, http.StatusNotFound)))
		call(t, w.stranger, http.MethodPatch, path, map[string]any{"title": "hacked"}, http.StatusNotFound)
		call(t, w.stranger, http.MethodDelete, path, nil, http.StatusNotFound)
		call(t, w.stranger, http.MethodPost, path+"/withdraw", nil, http.StatusNotFound)
	})

	t.Run("patch is a merge patch", func(t *testing.T) {
		path := base + "/" + created.Id.String()
		ev := decode(t, call(t, w.owner, http.MethodPatch, path, map[string]any{"title": "renamed", "description": nil, "period_to": "2026-11-30"}, http.StatusOK))
		assert.Equal(t, gen.EvidenceStatus("edited"), ev.Status)
		assert.Equal(t, "renamed", ev.Title)
		assert.Nil(t, ev.Description, "null clears the field")
		assert.Equal(t, "https://example.com/pr/1", *ev.SourceUrl, "an absent field stays")
		assert.Equal(t, "2026-10-01", ev.PeriodFrom.String(), "the other boundary stays")
		assert.Equal(t, "2026-11-30", ev.PeriodTo.String())
		assert.Nil(t, ev.Period, "the period is no longer a whole quarter")

		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPatch, path, map[string]any{"source": "jira"}, http.StatusUnprocessableEntity)))
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPatch, path, map[string]any{"title": nil}, http.StatusUnprocessableEntity)))
		for _, field := range []string{"fact_type_id", "period", "period_from", "period_to"} {
			// The error must name the null field, not a generic "nothing to change".
			var p gen.Problem
			rec := call(t, w.owner, http.MethodPatch, path, map[string]any{field: nil}, http.StatusUnprocessableEntity)
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
			require.NotNil(t, p.Errors, field)
			assert.Equal(t, field, (*p.Errors)[0].Field)
		}
		assert.Equal(t, "validation_failed", problemCode(t, call(t, w.owner, http.MethodPatch, path, map[string]any{"source_url": "ftp://example.com"}, http.StatusUnprocessableEntity)))
	})

	t.Run("a suggestion is accepted into links, then cannot be deleted", func(t *testing.T) {
		id := insertSuggestion(t, pool, w, "accept-me")
		path := base + "/" + id.String()
		ev := decode(t, call(t, w.owner, http.MethodPost, path+"/accept", nil, http.StatusOK))
		assert.Equal(t, gen.EvidenceStatus("accepted"), ev.Status)
		require.Len(t, ev.Skills, 1)
		assert.InDelta(t, 0.9, *ev.Matches[0].Confidence, 1e-6, "the agent's proposal stays")

		assert.Equal(t, "conflict", problemCode(t, call(t, w.owner, http.MethodDelete, path, nil, http.StatusConflict)))
		assert.Equal(t, "conflict", problemCode(t, call(t, w.owner, http.MethodPost, path+"/accept", nil, http.StatusConflict)))
	})

	t.Run("an untouched suggestion is deleted", func(t *testing.T) {
		path := base + "/" + insertSuggestion(t, pool, w, "junk").String()
		rec := call(t, w.owner, http.MethodDelete, path, nil, http.StatusNoContent)
		assert.Empty(t, rec.Body.String())
		call(t, w.owner, http.MethodGet, path, nil, http.StatusNotFound)
	})

	t.Run("reject is final, withdraw takes back an accepted fact", func(t *testing.T) {
		path := base + "/" + insertSuggestion(t, pool, w, "reject-me").String()
		ev := decode(t, call(t, w.owner, http.MethodPost, path+"/reject", map[string]string{"reason": "не моё"}, http.StatusOK))
		assert.Equal(t, gen.EvidenceStatus("rejected"), ev.Status)
		call(t, w.owner, http.MethodPost, path+"/withdraw", nil, http.StatusConflict)
		call(t, w.owner, http.MethodPost, path+"/links", map[string]any{"links": []map[string]any{{"skill_id": w.sqlSkill, "reason": "r"}}}, http.StatusConflict)

		accepted := decode(t, call(t, w.owner, http.MethodPost, base, newFact("withdraw-me", nil), http.StatusCreated))
		ev = decode(t, call(t, w.owner, http.MethodPost, base+"/"+accepted.Id.String()+"/withdraw", nil, http.StatusOK))
		assert.Equal(t, gen.EvidenceStatus("rejected"), ev.Status)
	})

	t.Run("links are added to an accepted fact", func(t *testing.T) {
		path := base + "/" + created.Id.String() + "/links"
		ev := decode(t, call(t, w.owner, http.MethodPost, path, map[string]any{"links": []map[string]any{{"skill_id": w.cacheSkill, "reason": "кэш"}}}, http.StatusOK))
		assert.Len(t, ev.Skills, 2)
		call(t, w.owner, http.MethodPost, path, map[string]any{"links": []map[string]any{{"skill_id": w.cacheSkill, "reason": "r", "confidence": 0.5}}}, http.StatusBadRequest)
	})

	t.Run("list filters by skill and status and pages with a cursor", func(t *testing.T) {
		var page gen.OwnerEvidencePage
		list := func(t *testing.T, query url.Values, wantStatus int) *httptest.ResponseRecorder {
			t.Helper()
			return call(t, w.owner, http.MethodGet, base+"?"+query.Encode(), nil, wantStatus)
		}

		pending := insertSuggestion(t, pool, w, "pending")
		require.NoError(t, json.Unmarshal(list(t, url.Values{"status": {"suggested"}}, http.StatusOK).Body.Bytes(), &page))
		require.Len(t, page.Items, 1)
		assert.Equal(t, pending, page.Items[0].Id)

		page = gen.OwnerEvidencePage{}
		require.NoError(t, json.Unmarshal(list(t, url.Values{"skill_id": {w.cacheSkill.String()}, "status": {"accepted,edited"}}, http.StatusOK).Body.Bytes(), &page))
		for _, item := range page.Items {
			assert.Contains(t, []gen.EvidenceStatus{"accepted", "edited"}, item.Status)
			linked := false
			for _, s := range item.Skills {
				linked = linked || s.SkillId == w.cacheSkill
			}
			assert.True(t, linked, "only facts linked to the skill")
		}

		var all gen.OwnerEvidencePage
		require.NoError(t, json.Unmarshal(list(t, url.Values{}, http.StatusOK).Body.Bytes(), &all))
		seen := map[uuid.UUID]bool{}
		query := url.Values{"limit": {"2"}}
		for {
			var p gen.OwnerEvidencePage
			require.NoError(t, json.Unmarshal(list(t, query, http.StatusOK).Body.Bytes(), &p))
			for _, item := range p.Items {
				assert.False(t, seen[item.Id], "no item twice")
				seen[item.Id] = true
			}
			if p.NextCursor == nil {
				break
			}
			query.Set("cursor", *p.NextCursor)

			// The cursor is bound to its filters.
			other := url.Values{"limit": {"2"}, "status": {"accepted"}, "cursor": {*p.NextCursor}}
			assert.Equal(t, "invalid_cursor", problemCode(t, list(t, other, http.StatusUnprocessableEntity)))
		}
		assert.Len(t, seen, len(all.Items))

		assert.Equal(t, "validation_failed", problemCode(t, list(t, url.Values{"status": {"bogus"}}, http.StatusUnprocessableEntity)))
		assert.Equal(t, "validation_failed", problemCode(t, list(t, url.Values{"limit": {"0"}}, http.StatusUnprocessableEntity)))
		assert.Equal(t, "bad_request", problemCode(t, list(t, url.Values{"skill_id": {"x"}}, http.StatusBadRequest)))
	})
}
