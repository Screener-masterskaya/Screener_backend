package integration_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
)

func cardRouter(t *testing.T, read manager.ReadCard) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Use(httpmw.RequestID)
	h := api.New(nil, nil, slog.Default())
	h.ReadCard = read
	h.Register(r, nil, "")
	pages, err := web.New(slog.Default(), web.Options{ReadCard: read})
	require.NoError(t, err)
	pages.Routes(r)
	return r
}

func TestTeamMemberAccess(t *testing.T) {
	ctx := t.Context()
	tx, err := testPool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)

	// Session-local fixture for the users columns from #49.
	_, err = tx.Exec(ctx, `CREATE TEMP TABLE users (
        id uuid PRIMARY KEY, display_name text NOT NULL, role text NOT NULL, manager_id uuid
    ) ON COMMIT DROP`)
	require.NoError(t, err)
	boss, other, employee, stranger := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = tx.Exec(ctx, `INSERT INTO users VALUES
      ($1,'Boss','manager',NULL), ($2,'Other','manager',NULL),
      ($3,'Own employee','employee',$1), ($4,'Private name','employee',$2)`, boss, other, employee, stranger)
	require.NoError(t, err)
	type sessionKey struct{}
	track := uuid.New()
	router := cardRouter(t, manager.NewReader(tx, func(ctx context.Context) (uuid.UUID, bool) {
		id, ok := ctx.Value(sessionKey{}).(uuid.UUID)
		return id, ok
	}, func(_ context.Context, owner, trackID uuid.UUID, period assessment.Period) (assessment.Report, error) {
		require.Equal(t, employee, owner)
		wantPeriod, err := assessment.ParsePeriod("2026-Q4", "", "")
		require.NoError(t, err)
		require.Equal(t, wantPeriod, period)
		if trackID != track {
			return assessment.Report{}, assessment.ErrNotFound
		}
		return assessment.Report{ID: uuid.New(), MaxLevel: 8}, nil
	}))
	spec, err := openapi3.NewLoader().LoadFromFile("../../../api/openapi.yaml")
	require.NoError(t, err)
	op := spec.Paths.Find("/api/v1/manager/team/{user_id}").Get
	for _, tc := range []struct {
		name             string
		viewer, employee uuid.UUID
		status           int
		code             string
	}{
		{"own", boss, employee, 200, ""},
		{"foreign", boss, stranger, 404, "not_found"},
		{"unknown", boss, uuid.New(), 404, "not_found"},
		{"employee", employee, stranger, 403, "forbidden"},
		{"missing session", uuid.Nil, employee, 401, "session_required"},
		{"unknown viewer", uuid.New(), employee, 401, "session_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, prefix := range []string{"/api/v1", ""} {
				path := prefix + "/manager/team/" + tc.employee.String() + "?manager_id=" + other.String()
				if tc.status != http.StatusOK {
					path += "&track_id=" + track.String() + "&period=2026-Q4"
				}
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if tc.viewer != uuid.Nil {
					req = req.WithContext(context.WithValue(req.Context(), sessionKey{}, tc.viewer))
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
				require.NotContains(t, rec.Body.String(), "Private name")
				if tc.status != 200 {
					require.NotContains(t, rec.Body.String(), "Own employee")
				}
				if prefix == "" {
					if tc.status == 200 {
						require.Contains(t, rec.Body.String(), "Own employee")
						require.Contains(t, rec.Body.String(), "Матрица не выбрана")
					}
					continue
				}
				media := "application/json"
				if tc.status != 200 {
					media = "application/problem+json"
				}
				require.Contains(t, rec.Header().Get("Content-Type"), media)
				var body map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				schema := op.Responses.Value(strconv.Itoa(tc.status)).Value.Content.Get(media).Schema.Value
				require.NoError(t, schema.VisitJSON(body))
				if tc.status == 200 {
					require.Equal(t, employee.String(), body["user_id"])
					require.Equal(t, "Own employee", body["display_name"])
					require.Equal(t, false, body["has_track"])
					require.Nil(t, body["gaps"])
				} else {
					require.Equal(t, tc.code, body["code"])
				}
			}
		})
	}

	for _, tc := range []struct {
		query  string
		status int
	}{
		{"?track_id=" + track.String(), http.StatusBadRequest},
		{"?period=2026-Q4", http.StatusBadRequest},
		{"?track_id=" + track.String() + "&period=2026-Q4&period_from=2026-10-01&period_to=2026-12-31", http.StatusBadRequest},
		{"?track_id=" + track.String() + "&period_from=2026-12-31&period_to=2026-10-01", http.StatusBadRequest},
		{"?track_id=" + uuid.NewString() + "&period=2026-Q4", http.StatusNotFound},
		{"?track_id=" + track.String() + "&period=2026-Q4", http.StatusOK},
		{"?track_id=" + track.String() + "&period_from=2026-10-01&period_to=2026-12-31", http.StatusOK},
	} {
		path := "/api/v1/manager/team/" + employee.String() + tc.query
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req = req.WithContext(context.WithValue(req.Context(), sessionKey{}, boss))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, tc.status, rec.Code, rec.Body.String())
		if tc.status == http.StatusOK {
			require.Contains(t, rec.Body.String(), `"profile":{"groups":[],"max_level":8}`)
			var body map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			schema := op.Responses.Value("200").Value.Content.Get("application/json").Schema.Value
			require.NoError(t, schema.VisitJSON(body))
		}
	}
}

func TestTeamMemberPresentation(t *testing.T) {
	id := uuid.New()
	card := manager.Card{UserID: id, DisplayName: "<Alex>", HasTrack: true}
	router := cardRouter(t, func(_ context.Context, employee uuid.UUID, _ manager.Selection) (manager.Card, error) {
		require.Equal(t, id, employee)
		return card, nil
	})
	path := "/manager/team/" + id.String()
	require.Equal(t, 400, get(t, router, "/api/v1/manager/team/bad").Code)
	require.Contains(t, get(t, router, path).Body.String(), "Отчёт ещё не создан")
	card.HasReport = true
	require.Contains(t, get(t, router, path).Body.String(), "Трек и период не указаны")
	card.Gaps = []manager.SkillGap{}
	require.Contains(t, get(t, router, path).Body.String(), "Разрывов по навыкам нет")
	require.Contains(t, get(t, router, "/api/v1"+path).Body.String(), `"gaps":[]`)
	level := uuid.New()
	fractional := uuid.New()
	card.Gaps = manager.SkillGaps(assessment.Report{
		Track:  assessment.Track{TargetLevelID: level},
		Levels: []assessment.Level{{ID: level, Score: 3}},
		Items: []assessment.Item{
			{SkillID: uuid.New(), SkillName: "SQL", LevelID: level, Answer: assessment.Answer{Score: new(0)}},
			{SkillID: uuid.New(), SkillName: "<Go>", LevelID: level},
			{SkillID: fractional, SkillName: "HTTP", LevelID: level, Answer: assessment.Answer{Score: new(2)}},
			{SkillID: fractional, SkillName: "HTTP", LevelID: level, Answer: assessment.Answer{Score: new(2)}},
			{SkillID: fractional, SkillName: "HTTP", LevelID: level, Answer: assessment.Answer{Score: new(3)}},
		},
	})
	rec := get(t, router, path)
	require.Equal(t, 200, rec.Code)
	for _, s := range []string{"&lt;Alex&gt;", "SQL", "<td>0.0</td>", "<td>3.0</td>", "&lt;Go&gt;", "<td>Нет оценки</td>", "<td>—</td>", "HTTP", "<td>2.3</td>", "<td>0.7</td>"} {
		require.Contains(t, rec.Body.String(), s)
	}
	for _, s := range []string{"<form", "<input", "<button", "<select", "<textarea", "contenteditable", "hx-post", "hx-patch"} {
		require.NotContains(t, rec.Body.String(), s)
	}
	rec = get(t, router, "/api/v1"+path)
	require.Equal(t, 200, rec.Code)
	var body struct {
		Gaps []map[string]any `json:"gaps"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Gaps, 3)
	require.Equal(t, 0.0, body.Gaps[0]["current"])
	require.Equal(t, 3.0, body.Gaps[0]["delta"])
	require.Nil(t, body.Gaps[1]["current"])
	require.Nil(t, body.Gaps[1]["delta"])
	current := float64(7) / 3
	require.Equal(t, current, body.Gaps[2]["current"])
	require.Equal(t, 3-current, body.Gaps[2]["delta"])

	for _, prefix := range []string{"", "/api/v1"} {
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(method, prefix+path, nil))
			require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		}
	}
}
