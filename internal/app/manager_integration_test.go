package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	dictionaryseed "github.com/Screener-masterskaya/Screener_backend/internal/dictionary/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	matrixpostgres "github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog/postgres"
	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
)

func TestManagerCardMatchesEmployeeProfile(t *testing.T) {
	ctx := t.Context()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24", tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		require.NoError(t, container.Terminate(cleanupCtx))
	})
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
	defer pool.Close()

	require.NoError(t, dictionaryseed.Apply(ctx, dictionaryseed.PostgresStore{Pool: pool}))
	_, err = matrixseed.Apply(ctx, matrixseed.PostgresStore{Pool: pool})
	require.NoError(t, err)
	require.NoError(t, demoseed.Apply(ctx, demoseed.PostgresStore{Pool: pool}))

	boss, employee := demoseed.UserID("demo-manager"), demoseed.UserID("demo-dev")
	qa, intern := demoseed.UserID("demo-qa"), demoseed.UserID("demo-intern")
	foreign := uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO users (id,display_name) VALUES ($1,'Other-team private name')", foreign)
	require.NoError(t, err)
	// QA has a track with no report and is outside the selector offered by #50.
	session := func(owner uuid.UUID, salt byte) *http.Cookie {
		t.Helper()
		var token [32]byte
		token[0] = salt
		hash := sha256.Sum256(token[:])
		_, err := pool.Exec(ctx, "INSERT INTO demo_sessions (token_hash,user_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')", hash[:], owner)
		require.NoError(t, err)
		return &http.Cookie{Name: "screener_demo", Value: base64.RawURLEncoding.EncodeToString(token[:])}
	}
	qaCookie := session(qa, 3)
	assessmentStore := assessment.NewRepository(pool)
	readCard := manager.NewReader(pool, demosession.UserID, assessmentStore.GetForProfile)
	app, err := NewApp(&config.Config{DemoMode: true}, slog.New(slog.NewTextHandler(io.Discard, nil)), pool, nil, nil, matrixpostgres.New(pool), demosession.NewPostgresStore(pool), assessmentStore, nil, readCard)
	require.NoError(t, err)
	switchRole := func(previous *http.Cookie, userID uuid.UUID) *http.Cookie {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/demo/switch/"+userID.String(), nil)
		if previous != nil {
			req.AddCookie(previous)
		}
		rec := httptest.NewRecorder()
		app.server.Handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusSeeOther, rec.Code, rec.Body.String())
		require.Equal(t, "/", rec.Header().Get("Location"))
		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		return cookies[0]
	}
	employeeCookie := switchRole(nil, employee)
	bossCookie := switchRole(employeeCookie, boss)
	get := func(cookie *http.Cookie, path string, status int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		app.server.Handler.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		return rec.Body.String()
	}
	for _, tc := range []struct {
		name       string
		employee   uuid.UUID
		cookie     *http.Cookie
		track      uuid.UUID
		period     string
		wantReport bool
	}{
		{"saved", employee, employeeCookie, demoseed.TrackID("demo-dev", "backend"), "period=2026-Q4", true},
		{"different period", employee, employeeCookie, demoseed.TrackID("demo-dev", "backend"), "period_from=2026-07-01&period_to=2026-09-30", false},
		{"no report", qa, qaCookie, demoseed.TrackID("demo-qa", "qa"), "period=2026-Q4", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "?track_id=" + tc.track.String() + "&" + tc.period
			self := get(tc.cookie, "/api/v1/me/profile"+query, 200)
			body := get(bossCookie, "/api/v1/manager/team/"+tc.employee.String()+query, 200)
			var card struct {
				Profile json.RawMessage
				Gaps    *[]struct {
					Current, Delta *float64
					Target         int
				}
				HasReport bool `json:"has_report"`
			}
			require.NoError(t, json.Unmarshal([]byte(body), &card))
			require.Equal(t, tc.wantReport, card.HasReport)
			require.JSONEq(t, self, string(card.Profile))
			html := get(bossCookie, "/manager/team/"+tc.employee.String()+query, 200)
			require.Contains(t, html, `data-profile-field="profile"`)
			require.Equal(t, 1, strings.Count(html, `src="/static/profile.js"`))
			require.Contains(t, html, `data-profile-plot`)
			require.Contains(t, html, `action="/demo/switch/`+employee.String()+`"`)
			_, main, found := strings.Cut(html, "<main")
			require.True(t, found)
			for _, element := range []string{"<form", "<input", "<button", "<select", "<textarea", "contenteditable", "hx-post", "hx-patch"} {
				require.NotContains(t, main, element)
			}
			if !tc.wantReport {
				require.Nil(t, card.Gaps)
				require.Contains(t, html, "Отчёт ещё не создан")
				return
			}
			require.NotNil(t, card.Gaps)
			require.Len(t, *card.Gaps, 15)
			scored := 0
			for _, gap := range *card.Gaps {
				require.Equal(t, 3, gap.Target)
				if gap.Current != nil {
					require.NotNil(t, gap.Delta)
					require.Positive(t, *gap.Delta)
					scored++
				} else {
					require.Nil(t, gap.Delta)
				}
			}
			require.Equal(t, 9, scored)
			require.Contains(t, html, "Разрывы по навыкам")
		})
	}
	selfHTML := get(employeeCookie, "/reports/"+demoseed.TrackID("demo-dev", "backend").String()+"/profile?period=2026-Q4", 200)
	require.Contains(t, selfHTML, `data-profile-plot`)
	require.Equal(t, 1, strings.Count(selfHTML, `src="/static/profile.js"`))

	require.Contains(t, get(bossCookie, "/manager/team/"+intern.String(), 200), "Матрица не выбрана")
	switchedBack := switchRole(bossCookie, employee)
	for _, prefix := range []string{"", "/api/v1"} {
		get(switchedBack, prefix+"/manager/team/"+employee.String(), 403)
		get(employeeCookie, prefix+"/manager/team/"+employee.String(), 403)
		get(nil, prefix+"/manager/team/"+employee.String(), 403)
		require.NotContains(t, get(bossCookie, prefix+"/manager/team/"+foreign.String(), 404), "Other-team")
		get(bossCookie, prefix+"/manager/team/"+uuid.NewString(), 404)
		get(bossCookie, prefix+"/manager/team/"+employee.String()+"?period=2026-Q4&track_id="+demoseed.TrackID("demo-qa", "qa").String(), 404)
	}
}
