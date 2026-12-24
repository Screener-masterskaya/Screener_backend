package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	dictionaryseed "github.com/Screener-masterskaya/Screener_backend/internal/dictionary/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	matrixpostgres "github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog/postgres"
	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
)

func newReportPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24", tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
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
	return pool
}

func newReportBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{Jar: jar, Timeout: 10 * time.Second}
}

func requestReport(t *testing.T, client *http.Client, method, endpoint string, input any, status int) []byte {
	t.Helper()
	var body bytes.Buffer
	var contentType string
	switch v := input.(type) {
	case nil:
	case url.Values:
		contentType = "application/x-www-form-urlencoded"
		body.WriteString(v.Encode())
	default:
		contentType = "application/json"
		require.NoError(t, json.NewEncoder(&body).Encode(v))
	}
	req, err := http.NewRequestWithContext(t.Context(), method, endpoint, &body)
	require.NoError(t, err)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, status, resp.StatusCode, "%s %s: %s", method, req.URL.Path, data)
	if status == http.StatusForbidden && strings.HasPrefix(req.URL.Path, "/api/") {
		require.Equal(t, "application/problem+json", resp.Header.Get("Content-Type"))
	}
	return data
}

func requireDemoWriteForbidden(t *testing.T, client *http.Client, method, endpoint string, input any) {
	t.Helper()
	body := requestReport(t, client, method, endpoint, input, http.StatusForbidden)
	var problem gen.Problem
	require.NoError(t, json.Unmarshal(body, &problem))
	require.Equal(t, http.StatusForbidden, problem.Status)
	require.Equal(t, "demo_read_only", problem.Code)
}

func TestDemoBrowserReportOwnership(t *testing.T) {
	ctx := t.Context()
	pool := newReportPool(t)

	var version, level uuid.UUID
	err := pool.QueryRow(ctx, `WITH m AS (
 INSERT INTO matrices(name,scope,visibility) VALUES ('Demo','system','public') RETURNING id
 ), v AS (
 INSERT INTO matrix_versions(matrix_id,version_no,status,published_at)
 SELECT id,1,'published',now() FROM m RETURNING id
 )
 INSERT INTO levels(matrix_version_id,key,name,position)
 SELECT id,'e1','E1',1 FROM v RETURNING matrix_version_id,id`).Scan(&version, &level)
	require.NoError(t, err)
	app, err := NewApp(&config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), pool, nil, nil, nil, demosession.NewPostgresStore(pool), assessment.NewRepository(pool), evidence.NewRepository(pool), nil)
	require.NoError(t, err)
	server := httptest.NewServer(app.server.Handler)
	defer server.Close()
	tracks := server.URL + "/api/v1/me/user-matrices"
	owner, other := newReportBrowser(t), newReportBrowser(t)
	requestReport(t, owner, http.MethodGet, server.URL+"/", nil, 200)
	var track assessment.Track
	require.NoError(t, json.Unmarshal(requestReport(t, owner, http.MethodPost, tracks, map[string]uuid.UUID{
		"matrix_version_id": version, "current_level_id": level, "target_level_id": level,
	}, 201), &track))
	path := tracks + "/" + track.ID.String() + "/self-assessment?period=2026-Q4"
	patch := map[string]any{"items": []assessment.Answer{}}
	saved := requestReport(t, owner, http.MethodPatch, path, patch, 200)

	profilePath := server.URL + "/api/v1/me/profile?track_id=" + track.ID.String() + "&period=2026-Q4"
	require.JSONEq(t, `{"max_level":1,"groups":[]}`, string(requestReport(t, owner, http.MethodGet, profilePath, nil, 200)))
	requestReport(t, other, http.MethodGet, profilePath, nil, 404)

	require.JSONEq(t, "[]", string(requestReport(t, other, http.MethodGet, tracks, nil, 200)))
	requestReport(t, other, http.MethodGet, path, nil, 404)
	requestReport(t, other, http.MethodPatch, path, patch, 404)
	require.JSONEq(t, string(saved), string(requestReport(t, owner, http.MethodGet, path, nil, 200)))

	// The evidence API is mounted under the same demo session.
	evidenceURL := server.URL + "/api/v1/evidence"
	require.JSONEq(t, `{"items":[],"next_cursor":null}`, string(requestReport(t, owner, http.MethodGet, evidenceURL, nil, 200)))
	requestReport(t, other, http.MethodGet, evidenceURL+"/"+uuid.NewString(), nil, 404)

	// Clearing the jar starts a new session. The original owner and report survive.
	owner.Jar, err = cookiejar.New(nil)
	require.NoError(t, err)
	require.JSONEq(t, "[]", string(requestReport(t, owner, http.MethodGet, tracks, nil, 200)))
	requestReport(t, owner, http.MethodGet, path, nil, 404)
	var owners, reports int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_demo AND email IS NULL AND password_hash IS NULL").Scan(&owners))
	require.Equal(t, 3, owners)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assessments a JOIN user_matrices m ON m.id=a.user_matrix_id JOIN users u ON u.id=m.user_id WHERE a.created_by=u.id AND m.id=$1`, track.ID).Scan(&reports))
	require.Equal(t, 1, reports)
}

func TestDemoSeedReportsReadOnly(t *testing.T) {
	ctx := t.Context()
	pool := newReportPool(t)
	require.NoError(t, dictionaryseed.Apply(ctx, dictionaryseed.PostgresStore{Pool: pool}))
	_, err := matrixseed.Apply(ctx, matrixseed.PostgresStore{Pool: pool})
	require.NoError(t, err)
	require.NoError(t, demoseed.Apply(ctx, demoseed.PostgresStore{Pool: pool}))

	reader := matrixpostgres.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	reports := assessment.NewRepository(pool)
	readCard := manager.NewReader(pool, demosession.UserID, reports.GetForProfile)
	app, err := NewApp(&config.Config{DemoMode: true}, log, pool, nil, nil, reader,
		demosession.NewPostgresStore(pool), reports, evidence.NewRepository(pool), readCard)
	require.NoError(t, err)
	server := httptest.NewServer(app.server.Handler)
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)

	// Each visitor selects a role through the real switch endpoint with a fresh cookie jar.
	visitAs := func(t *testing.T, key string) *http.Client {
		t.Helper()
		client := newReportBrowser(t)
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		requestReport(t, client, http.MethodPost, server.URL+"/demo/switch/"+demoseed.UserID(key).String(), nil, http.StatusSeeOther)
		cookies := client.Jar.Cookies(serverURL)
		require.Len(t, cookies, 1)
		require.Equal(t, "screener_demo", cookies[0].Name)
		return client
	}
	t.Run("evidence", func(t *testing.T) {
		testDemoEvidenceReadOnly(t, pool, server.URL+"/api/v1/evidence", visitAs)
	})

	observer := visitAs(t, "demo-dev")
	tracks := server.URL + "/api/v1/me/user-matrices"
	trackID := demoseed.TrackID("demo-dev", "backend")
	// Use the seeded period even if the current quarter changes during the test.
	var period assessment.Period
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT period_from, period_to FROM assessments
		WHERE user_matrix_id = $1 AND type = 'self' AND status = 'draft'`, trackID).Scan(&period.From, &period.To))
	query := "?period_from=" + period.From.Format(time.DateOnly) + "&period_to=" + period.To.Format(time.DateOnly)
	path := tracks + "/" + trackID.String() + "/self-assessment" + query
	before := requestReport(t, observer, http.MethodGet, path, nil, http.StatusOK)
	var report assessment.Report
	require.NoError(t, json.Unmarshal(before, &report))
	require.Equal(t, "draft", report.Status)
	require.NotEmpty(t, report.Items)

	// Both the API and the form submit a different score and comment for the same answer.
	item := report.Items[0]
	score := 0
	if item.Score != nil && *item.Score == 0 {
		score = 1
	}
	change := assessment.Answer{RequirementID: item.RequirementID, Score: &score, Comment: "Изменено посетителем"}
	patch := map[string][]assessment.Answer{"items": {change}}
	saveURL := server.URL + "/reports/" + trackID.String() + "/items/" + item.RequirementID.String() + query
	saveForm := url.Values{"score": {strconv.Itoa(score)}, "comment": {change.Comment}}

	qa, err := reader.GetMatrix(ctx, matrixseed.MatrixID("qa"))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(qa.Levels), 2)
	create := map[string]uuid.UUID{
		"matrix_version_id": qa.MatrixVersionID,
		"current_level_id":  qa.Levels[0].ID,
		"target_level_id":   qa.Levels[1].ID,
	}
	createURL := server.URL + "/reports/new/" + qa.ID.String()
	createForm := url.Values{
		"current_level_id": {qa.Levels[0].ID.String()},
		"target_level_id":  {qa.Levels[1].ID.String()},
		"period":           {"2026-Q4"},
	}

	for _, role := range []string{"demo-dev", "demo-manager"} {
		t.Run(role, func(t *testing.T) {
			client := visitAs(t, role)
			originalTracks := requestReport(t, client, http.MethodGet, tracks, nil, http.StatusOK)
			if role == "demo-dev" {
				require.NotEqual(t, observer.Jar.Cookies(serverURL)[0].Value, client.Jar.Cookies(serverURL)[0].Value)
				shared := requestReport(t, client, http.MethodGet, path, nil, http.StatusOK)
				require.JSONEq(t, string(before), string(shared))
			} else {
				requestReport(t, client, http.MethodGet, path, nil, http.StatusNotFound)
			}
			requireDemoWriteForbidden(t, client, http.MethodPost, tracks, create)
			requireDemoWriteForbidden(t, client, http.MethodPatch, path, patch)

			requestReport(t, client, http.MethodPost, createURL, createForm, http.StatusForbidden)
			requestReport(t, client, http.MethodPost, saveURL, saveForm, http.StatusForbidden)
			afterTracks := requestReport(t, client, http.MethodGet, tracks, nil, http.StatusOK)
			require.JSONEq(t, string(originalTracks), string(afterTracks))

			// Read through the other session without reapplying the seed.
			after := requestReport(t, observer, http.MethodGet, path, nil, http.StatusOK)
			require.JSONEq(t, string(before), string(after))
		})
	}

	t.Run("regular visitor can create an editable report", func(t *testing.T) {
		guest := newReportBrowser(t)
		start := requestReport(t, guest, http.MethodGet, createURL, nil, http.StatusOK)
		require.Contains(t, string(start), `name="current_level_id"`)
		// Follow the redirect from the same form that was forbidden for both seed users.
		page := string(requestReport(t, guest, http.MethodPost, createURL, createForm, http.StatusOK))
		require.Contains(t, page, "Сохранить")
		require.Contains(t, page, "hx-post=")
		require.NotRegexp(t, `<select [^>]* disabled`, page)
		require.NotRegexp(t, `<textarea [^>]* readonly`, page)
	})
	t.Run("manager team", func(t *testing.T) {
		testManagerTeam(t, pool, server.URL, visitAs)
	})
}

func testDemoEvidenceReadOnly(t *testing.T, pool *pgxpool.Pool, base string, visitAs func(*testing.T, string) *http.Client) {
	var factTypeID, skillID uuid.UUID
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT id FROM fact_types WHERE key = 'code-review'`).Scan(&factTypeID))
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT id FROM skills WHERE key = 'code-review' AND scope = 'system'`).Scan(&skillID))
	links := []map[string]any{{"skill_id": skillID, "reason": "Проверка запрета записи"}}
	createEvidence := map[string]any{
		"title": "Проверка создания факта", "fact_type_id": factTypeID,
		"period": "2026-Q4", "source": "manual", "links": links,
	}

	t.Run("regular visitor can create and read evidence", func(t *testing.T) {
		guest := newReportBrowser(t)
		body := requestReport(t, guest, http.MethodPost, base, createEvidence, http.StatusCreated)
		var created gen.OwnerEvidence
		require.NoError(t, json.Unmarshal(body, &created))
		require.NotEqual(t, uuid.Nil, created.Id)
		require.Equal(t, createEvidence["title"], created.Title)
		require.Len(t, created.Skills, 1)
		require.Equal(t, skillID, created.Skills[0].SkillId)
		saved := requestReport(t, guest, http.MethodGet, base+"/"+created.Id.String(), nil, http.StatusOK)
		require.JSONEq(t, string(body), string(saved))
	})

	for _, role := range []string{"demo-dev", "demo-manager"} {
		t.Run(role, func(t *testing.T) {
			client := visitAs(t, role)
			// Give each role its own facts in the states required by the write operations.
			seedFact := func(status evidence.Status) string {
				t.Helper()
				var id uuid.UUID
				require.NoError(t, pool.QueryRow(t.Context(), `
					INSERT INTO evidence (user_id, created_by, title, fact_type_id, period_from, period_to, source, status)
					VALUES ($1, $1, $2, $3, '2026-10-01', '2026-12-31', 'ai_import', $4) RETURNING id`,
					demoseed.UserID(role), role+" "+string(status), factTypeID, status).Scan(&id))
				return base + "/" + id.String()
			}
			suggested := seedFact(evidence.StatusSuggested)
			accepted := seedFact(evidence.StatusAccepted)
			before := requestReport(t, client, http.MethodGet, base, nil, http.StatusOK)
			var page gen.OwnerEvidencePage
			require.NoError(t, json.Unmarshal(before, &page))
			for _, endpoint := range []string{suggested, accepted} {
				body := requestReport(t, client, http.MethodGet, endpoint, nil, http.StatusOK)
				var fact gen.OwnerEvidence
				require.NoError(t, json.Unmarshal(body, &fact))
				require.Equal(t, endpoint, base+"/"+fact.Id.String())
				require.Contains(t, page.Items, fact)
			}

			for _, op := range []struct {
				name, method, endpoint string
				input                  any
			}{
				{"create", http.MethodPost, base, createEvidence},
				{"edit", http.MethodPatch, accepted, map[string]string{"title": "Изменённый факт"}},
				{"delete", http.MethodDelete, suggested, nil},
				{"accept", http.MethodPost, suggested + "/accept", nil},
				{"reject", http.MethodPost, suggested + "/reject", map[string]string{"reason": "Отклонить"}},
				{"withdraw", http.MethodPost, accepted + "/withdraw", map[string]string{"reason": "Отозвать"}},
				{"add links", http.MethodPost, accepted + "/links", map[string]any{"links": links}},
			} {
				t.Run(op.name, func(t *testing.T) {
					requireDemoWriteForbidden(t, client, op.method, op.endpoint, op.input)
				})
			}

			// A second visitor selecting the same role must see the original facts and links.
			after := requestReport(t, visitAs(t, role), http.MethodGet, base, nil, http.StatusOK)
			require.JSONEq(t, string(before), string(after))
		})
	}
}
