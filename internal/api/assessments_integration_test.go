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
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/profile"
	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

func TestAssessmentRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	if container != nil {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			require.NoError(t, container.Terminate(ctx))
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
	_, err = migrations.DownTo(ctx, 20261208150000)
	require.NoError(t, err)
	_, err = migrations.Up(ctx)
	require.NoError(t, err)

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	var owner, stranger uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Owner') RETURNING id").Scan(&owner))
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Stranger') RETURNING id").Scan(&stranger))
	type userKey struct{}
	router := chi.NewRouter()
	RegisterAssessmentRoutes(router, assessment.NewRepository(pool), slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(ctx context.Context) (uuid.UUID, bool) { id, ok := ctx.Value(userKey{}).(uuid.UUID); return id, ok })
	request := func(t *testing.T, who uuid.UUID, method, path string, input any, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		if input != nil {
			require.NoError(t, json.NewEncoder(&body).Encode(input))
		}
		req := httptest.NewRequest(method, path, &body)
		if who != uuid.Nil {
			req = req.WithContext(context.WithValue(req.Context(), userKey{}, who))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, wantStatus, rec.Code, rec.Body.String())
		return rec
	}
	const tracks = "/api/v1/me/user-matrices"
	request(t, uuid.Nil, http.MethodGet, tracks, nil, http.StatusUnauthorized)
	request(t, stranger, http.MethodGet, tracks, nil, http.StatusOK)
	for _, scale := range []int{5, 8} {
		t.Run(strconv.Itoa(scale)+" levels", func(t *testing.T) {
			track, requirements := assessmentFixture(t, pool, scale)
			var created assessment.Track
			err := json.Unmarshal(request(t, owner, http.MethodPost, tracks, map[string]uuid.UUID{
				"matrix_version_id": track.VersionID, "current_level_id": track.CurrentLevelID,
				"target_level_id": track.TargetLevelID,
			}, http.StatusCreated).Body.Bytes(), &created)
			require.NoError(t, err)
			path := tracks + "/" + created.ID.String() + "/self-assessment"
			first := path + "?period=2026-Q3"
			second := path + "?period_from=2026-10-01&period_to=2026-12-31"
			profilePath := "/api/v1/me/profile?track_id=" + created.ID.String()
			checkProfile := func(period string, current float64) {
				t.Helper()
				start := time.Now()
				rec := request(t, owner, http.MethodGet, profilePath+period, nil, http.StatusOK)
				t.Logf("GET /api/v1/me/profile %s took %s", period, time.Since(start))
				var got profile.Profile
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
				require.Equal(t, scale, got.MaxLevel)
				require.Len(t, got.Groups, 1)
				require.Equal(t, "Engineering", got.Groups[0].Name)
				require.Equal(t, float64(1+scale)/2, got.Groups[0].Target)
				require.Equal(t, current, got.Groups[0].Current)
			}
			const q3 = "&period=2026-Q3"
			request(t, stranger, http.MethodGet, profilePath+q3, nil, http.StatusNotFound)
			checkProfile(q3, 0)
			// Reading the profile must not create a draft.
			var report assessment.Report
			request(t, owner, http.MethodGet, first, nil, http.StatusNotFound)
			input := func(items ...assessment.Answer) map[string][]assessment.Answer {
				return map[string][]assessment.Answer{"items": items}
			}
			zero := 0
			rec := request(t, owner, http.MethodPatch, first, input(
				assessment.Answer{RequirementID: requirements[0], Score: &scale, Comment: "Максимум"},
				assessment.Answer{RequirementID: requirements[1], Score: &zero, Comment: "Ноль"},
			), http.StatusOK)
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
			require.Equal(t, scale, report.MaxLevel)
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &fields))
			require.Equal(t, strconv.Itoa(scale), string(fields["max_level"]))
			require.NotContains(t, fields, "maxLevel")
			require.Len(t, report.Levels, scale)
			require.Equal(t, scale, report.Levels[scale-1].Score)
			require.Equal(t, 2, report.Total)
			require.Equal(t, 2, report.Answered)
			require.NotEmpty(t, report.Items[0].Criterion)
			require.Equal(t, "Engineering", report.Items[0].GroupName)
			original := report

			outOfRange := scale + 1
			request(t, owner, http.MethodPatch, first, input(assessment.Answer{RequirementID: requirements[0], Score: &outOfRange}), http.StatusBadRequest)
			request(t, owner, http.MethodPatch, first, input(
				assessment.Answer{RequirementID: requirements[0], Score: &zero},
				assessment.Answer{RequirementID: uuid.New(), Score: &zero},
			), http.StatusBadRequest)
			request(t, stranger, http.MethodGet, first, nil, http.StatusNotFound)
			request(t, stranger, http.MethodPatch, first, input(assessment.Answer{RequirementID: requirements[0], Score: &zero}), http.StatusNotFound)

			report = assessment.Report{}
			require.NoError(t, json.Unmarshal(request(t, owner, http.MethodPatch, second,
				input(assessment.Answer{RequirementID: requirements[0], Score: &zero}), http.StatusOK).Body.Bytes(), &report))
			require.NotEqual(t, original.ID, report.ID)
			require.Equal(t, 1, report.Answered)
			report = assessment.Report{}
			require.NoError(t, json.Unmarshal(request(t, owner, http.MethodGet, first, nil, http.StatusOK).Body.Bytes(), &report))
			require.Equal(t, original, report)
			const q4 = "&period_from=2026-10-01&period_to=2026-12-31"
			checkProfile(q4, 0)
			// A single nonzero score must not be averaged with an unanswered item.
			request(t, owner, http.MethodPatch, second, input(
				assessment.Answer{RequirementID: requirements[0], Score: &scale},
			), http.StatusOK)
			checkProfile(q4, float64(scale))
			checkProfile(q3, float64(scale)/2)
			request(t, stranger, http.MethodGet, profilePath+q3, nil, http.StatusNotFound)

			readinessPath := "/api/v1/me/readiness?track_id=" + created.ID.String() + q3
			request(t, stranger, http.MethodGet, readinessPath, nil, http.StatusNotFound)
			getReadiness := func() assessment.ReadinessReport {
				t.Helper()
				res := request(t, owner, http.MethodGet, readinessPath, nil, http.StatusOK)
				var got assessment.ReadinessReport
				require.NoError(t, json.Unmarshal(res.Body.Bytes(), &got))
				return got
			}
			got := getReadiness()
			require.NotNil(t, got.Percent)
			require.Zero(t, *got.Percent)
			require.Equal(t, readiness.StatusNotReady, got.Status)
			require.Len(t, got.Gaps, 1)
			require.Equal(t, requirements[1].String(), got.Gaps[0].RequirementID)
			require.Equal(t, &zero, got.Gaps[0].Current)
			require.Equal(t, readiness.GapPartial, got.Gaps[0].Reason)

			_, err = pool.Exec(t.Context(), `UPDATE assessment_items SET score = $3
				WHERE assessment_id = $1 AND requirement_id = $2`, original.ID, requirements[1], outOfRange)
			require.NoError(t, err)
			got = getReadiness()
			require.Len(t, got.Gaps, 1)
			require.Equal(t, requirements[1].String(), got.Gaps[0].RequirementID)
			require.Equal(t, readiness.GapNeedsReview, got.Gaps[0].Reason)
			require.Nil(t, got.Gaps[0].Current)

			na := assessment.Answer{RequirementID: requirements[1], Status: assessment.ItemNotApplicable}
			request(t, owner, http.MethodPatch, first, input(na), http.StatusBadRequest)
			na.NAReason = "Нет такой обязанности"
			request(t, owner, http.MethodPatch, first, input(na), http.StatusOK)
			got = getReadiness()
			require.Nil(t, got.Percent)
			require.Empty(t, got.Gaps)
			require.Equal(t, readiness.StatusNothingToAssess, got.Status)

			_, err = pool.Exec(t.Context(), `UPDATE assessment_items SET criterion_text = 'Previous criterion'
				WHERE assessment_id = $1 AND requirement_id = $2`, original.ID, requirements[1])
			require.NoError(t, err)
			got = getReadiness()
			require.NotNil(t, got.Percent)
			require.Zero(t, *got.Percent)
			require.Len(t, got.Gaps, 1)
			require.Equal(t, requirements[1].String(), got.Gaps[0].RequirementID)
			require.Equal(t, readiness.GapNeedsReview, got.Gaps[0].Reason)
		})
	}
}

func assessmentFixture(t *testing.T, pool *pgxpool.Pool, scale int) (assessment.Track, []uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	var track assessment.Track
	var matrixID, skillID, categoryID, groupID, matrixSkillID uuid.UUID
	key := "review-" + strconv.Itoa(scale)
	query := func(sql string, target *uuid.UUID, args ...any) {
		t.Helper()
		require.NoError(t, pool.QueryRow(ctx, sql, args...).Scan(target))
	}
	query("INSERT INTO matrices (name, scope, visibility) VALUES ($1, 'system', 'public') RETURNING id", &matrixID, key)
	query("INSERT INTO matrix_versions (matrix_id, version_no, status, published_at) VALUES ($1, 1, 'published', now()) RETURNING id",
		&track.VersionID, matrixID)
	for i := 1; i <= scale; i++ {
		var levelID uuid.UUID
		query("INSERT INTO levels (matrix_version_id, key, name, position) VALUES ($1, $2, $2, $3) RETURNING id",
			&levelID, track.VersionID, "e"+strconv.Itoa(i), i)
		if i == 1 {
			track.CurrentLevelID = levelID
		}
		track.TargetLevelID = levelID
	}
	query("INSERT INTO skill_categories (key, name) VALUES ($1, $1) RETURNING id", &categoryID, key)
	query("INSERT INTO skills (key, name, category_id, scope, active) VALUES ($1, $1, $2, 'system', true) RETURNING id",
		&skillID, key, categoryID)
	query("INSERT INTO competency_groups (matrix_version_id, logical_id, name, position) VALUES ($1, uuidv7(), 'Engineering', 1) RETURNING id",
		&groupID, track.VersionID)
	query("INSERT INTO matrix_skills (matrix_version_id, skill_id, group_id, position) VALUES ($1, $2, $3, 1) RETURNING id",
		&matrixSkillID, track.VersionID, skillID, groupID)
	requirements := make([]uuid.UUID, 2)
	for i, level := range []uuid.UUID{track.CurrentLevelID, track.TargetLevelID} {
		query(`INSERT INTO level_requirements (matrix_version_id, logical_id, matrix_skill_id, level_id, description)
			VALUES ($1, uuidv7(), $2, $3, 'Example criterion') RETURNING id`,
			&requirements[i], track.VersionID, matrixSkillID, level)
	}
	return track, requirements
}
