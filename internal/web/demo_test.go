package web

import (
	"context"
	"crypto/sha256"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
)

const readOnlyNotice = "Данные доступны только для просмотра."

type demoTestStore struct {
	sessionCalls int
	userCalls    int
	userID       uuid.UUID
	hash         [sha256.Size]byte
	err          error
}

func (s *demoTestStore) FindUser(_ context.Context, hash [sha256.Size]byte) (uuid.UUID, error) {
	if s.userID == uuid.Nil || s.hash != hash {
		return uuid.Nil, demosession.ErrSessionNotFound
	}
	return s.userID, nil
}

func (s *demoTestStore) CreateSessionForUser(ctx context.Context, userID uuid.UUID, hash [sha256.Size]byte, expiresAt time.Time) error {
	s.sessionCalls++
	if s.err != nil {
		return s.err
	}
	s.userID = userID
	s.hash = hash
	return nil
}

func (s *demoTestStore) CreateUser(ctx context.Context, hash [sha256.Size]byte, expiresAt time.Time) (uuid.UUID, error) {
	s.userCalls++
	return uuid.New(), nil
}

func TestDemoSwitchDisabled(t *testing.T) {
	store := &demoTestStore{}
	for _, tt := range []struct {
		name string
		opts Options
	}{
		{"demo mode off", Options{DemoMode: false, DemoStore: store}},
		{"missing store", Options{DemoMode: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			opts.UIKit = true
			opts.MatrixReader = demoMatrices{}
			router := routerFor(newTestHandlerWith(t, opts))
			for _, path := range []string{"/", "/matrices", "/ui-kit"} {
				page := get(t, router, path)
				require.Equal(t, http.StatusOK, page.Code)
				require.NotContains(t, page.Body.String(), "Смотреть как")
				require.NotContains(t, page.Body.String(), "/demo/switch/")
				require.NotContains(t, page.Body.String(), readOnlyNotice)
			}
			path := "/demo/switch/" + demoseed.UserID("demo-dev").String()
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))

			require.Equal(t, http.StatusNotFound, rec.Code)
			require.Empty(t, rec.Header().Values("Set-Cookie"))
			require.Zero(t, store.sessionCalls)
			require.Zero(t, store.userCalls)
		})
	}
}

type demoReports struct {
	AssessmentStore
	period assessment.Period
}

func (s *demoReports) DemoOverview(_ context.Context, owner uuid.UUID, period assessment.Period) (assessment.Overview, error) {
	s.period = period
	switch owner {
	case demoseed.UserID("demo-dev"):
		return assessment.Overview{Tracks: []assessment.TrackSummary{{
			ID: demoseed.TrackID("demo-dev", "backend"), Name: "Backend-разработчик",
			CurrentLevel: "Самостоятельный", TargetLevel: "Продвинутый",
			HasReport: true, Answered: 13, Total: 20,
		}}}, nil
	case demoseed.UserID("demo-manager"):
		return assessment.Overview{Team: []assessment.TeamMember{{Name: "Сотрудник QA", ActiveTracks: 1}}}, nil
	default:
		return assessment.Overview{}, assessment.ErrNotFound
	}
}

func (s *demoReports) Get(_ context.Context, owner, track uuid.UUID, period assessment.Period) (assessment.Report, error) {
	if owner != demoseed.UserID("demo-dev") || track != demoseed.TrackID("demo-dev", "backend") || period != s.period {
		return assessment.Report{}, assessment.ErrNotFound
	}
	score := 1
	return assessment.Report{
		Track: assessment.Track{ID: track}, MaxLevel: 1, Answered: 1, Total: 1,
		Levels: []assessment.Level{{Score: score, Name: "Начальный"}},
		Items: []assessment.Item{{
			Answer:    assessment.Answer{RequirementID: uuid.New(), Score: &score, Comment: "Пример из проекта"},
			GroupName: "Данные", SkillName: "SQL", Criterion: "Пишет запросы",
		}},
	}, nil
}

type demoMatrices struct{}

func (m demoMatrices) ListMatrices(ctx context.Context, _ catalog.ListParams) (catalog.MatrixPage, error) {
	matrix, err := m.GetMatrix(ctx, matrixseed.MatrixID("backend"))
	return catalog.MatrixPage{Items: []catalog.MatrixSummary{matrix.MatrixSummary}}, err
}

func (demoMatrices) GetMatrix(_ context.Context, id uuid.UUID) (catalog.MatrixDetail, error) {
	return catalog.MatrixDetail{MatrixSummary: catalog.MatrixSummary{
		ID: id, Name: "Backend", Levels: []catalog.LevelSummary{{ID: uuid.New(), Name: "Начальный"}},
	}}, nil
}

func demoTestRouter(t *testing.T, store *demoTestStore, reports *demoReports) http.Handler {
	t.Helper()
	return routerFor(newTestHandlerWith(t, Options{
		DemoMode:        true,
		DemoStore:       store,
		UIKit:           true,
		MatrixReader:    demoMatrices{},
		HomeMiddleware:  demosession.Middleware(store, slog.Default(), false),
		AssessmentStore: reports,
	}))
}

func TestDemoPublicPagesWithoutSession(t *testing.T) {
	store := &demoTestStore{}
	router := demoTestRouter(t, store, &demoReports{})
	for _, path := range []string{"/", "/matrices", "/ui-kit"} {
		rec := get(t, router, path)
		require.Equal(t, http.StatusOK, rec.Code, path)
		require.Empty(t, rec.Header().Values("Set-Cookie"))
		body := rec.Body.String()
		require.Contains(t, body, "Смотреть как")
		require.NotContains(t, body, readOnlyNotice)
		require.NotContains(t, body, `aria-pressed="true"`)
		require.Equal(t, 2, strings.Count(body, `aria-pressed="false"`))
		dev := strings.Index(body, `method="post" action="/demo/switch/`+demoseed.UserID("demo-dev").String()+`"`)
		manager := strings.Index(body, `method="post" action="/demo/switch/`+demoseed.UserID("demo-manager").String()+`"`)
		require.NotEqual(t, -1, dev)
		require.Greater(t, manager, dev)
		if path == "/" {
			require.Contains(t, body, "Выберите роль")
		}
		if path == "/matrices" {
			require.Contains(t, body, "/reports/new/"+matrixseed.MatrixID("backend").String())
		}
	}
	require.Zero(t, store.userCalls)
	require.Zero(t, store.sessionCalls)
}

func TestDemoSwitchSuccess(t *testing.T) {
	store := &demoTestStore{}
	reports := &demoReports{}
	router := demoTestRouter(t, store, reports)
	var reportPath string

	// Первый запрос идёт без cookie, второй — с сессией программиста.
	var previous *http.Cookie
	for i, role := range []struct{ key, label string }{
		{"demo-dev", "Программист"},
		{"demo-manager", "Руководитель"},
	} {
		userID := demoseed.UserID(role.key)
		req := httptest.NewRequest(http.MethodPost, "/demo/switch/"+userID.String(), nil)
		if previous != nil {
			req.AddCookie(previous)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, http.StatusSeeOther, rec.Code, role.key)
		require.Equal(t, "/", rec.Header().Get("Location"))
		require.Equal(t, i+1, store.sessionCalls)
		require.Equal(t, userID, store.userID)
		require.Zero(t, store.userCalls)

		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)
		cookie := cookies[0]
		require.Equal(t, "screener_demo", cookie.Name)
		require.NotEmpty(t, cookie.Value)
		require.Equal(t, "/", cookie.Path)
		require.True(t, cookie.HttpOnly)
		if previous != nil {
			require.NotEqual(t, previous.Value, cookie.Value)
		}

		// Проверяем роль на каждой странице с той же cookie, включая страницы отчётов.
		visit := func(path string, status int) string {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(cookie)
			page := httptest.NewRecorder()
			router.ServeHTTP(page, req)
			require.Equal(t, status, page.Code, path)
			require.Empty(t, page.Header().Values("Set-Cookie"), path)
			body := page.Body.String()
			if status != http.StatusNotFound {
				require.Equal(t, 1, strings.Count(body, readOnlyNotice), path)
				require.Equal(t, 1, strings.Count(body, `aria-pressed="true"`), path)
				require.Contains(t, body, `aria-pressed="true">`+role.label+`</button>`, path)
			}
			return body
		}
		body := visit("/", http.StatusOK)
		library := visit("/matrices", http.StatusOK)
		require.Contains(t, library, "Backend")
		require.NotContains(t, library, "/reports/new/")
		visit("/ui-kit", http.StatusOK)
		visit("/matrices?after_id=bad", http.StatusBadRequest)
		start := visit("/reports/new/"+matrixseed.MatrixID("backend").String(), http.StatusOK)
		require.Contains(t, start, "В деморежиме нельзя создать новый отчёт.")
		require.NotContains(t, start, `name="current_level_id"`)
		require.NotContains(t, start, "Открыть отчёт")
		if role.key == "demo-dev" {
			require.Contains(t, body, "Backend-разработчик")
			require.Contains(t, body, "Самостоятельный")
			require.Contains(t, body, "Продвинутый")
			require.Contains(t, body, "13 из 20")
			require.NotContains(t, body, "Моя команда")
			reportPath = "/reports/" + demoseed.TrackID("demo-dev", "backend").String() + "?" + reportQuery(reports.period)
			require.Contains(t, html.UnescapeString(body), `href="`+reportPath+`"`)
			report := visit(reportPath, http.StatusOK)
			require.Contains(t, report, `value="1" selected>Начальный`)
			require.Contains(t, report, "Пример из проекта")
			require.Regexp(t, `<select [^>]*name="score"[^>]* disabled`, report)
			require.Regexp(t, `<textarea [^>]*name="comment"[^>]* readonly`, report)
			require.NotContains(t, report, "hx-post=")
			require.NotContains(t, report, "Сохранить")
			require.NotContains(t, report, "Сохраняем…")
		} else {
			require.Contains(t, body, "Моя команда")
			require.Contains(t, body, "Сотрудник QA")
			require.NotContains(t, body, "Backend-разработчик")
			require.NotContains(t, body, "/reports/")
			visit(reportPath, http.StatusNotFound)
		}
		require.Zero(t, store.userCalls)
		require.Equal(t, i+1, store.sessionCalls)
		previous = cookie
	}
}

func TestDemoSwitchRejected(t *testing.T) {
	devID := demoseed.UserID("demo-dev").String()
	for _, tt := range []struct {
		name       string
		method     string
		id         string
		crossSite  bool
		wantStatus int
	}{
		{"invalid UUID", http.MethodPost, "invalid", false, http.StatusNotFound},
		{"other seed user", http.MethodPost, demoseed.UserID("demo-qa").String(), false, http.StatusNotFound},
		{"unknown user", http.MethodPost, uuid.NewString(), false, http.StatusNotFound},
		{"GET", http.MethodGet, devID, false, http.StatusMethodNotAllowed},
		{"cross-site POST", http.MethodPost, devID, true, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &demoTestStore{}
			router := routerFor(newTestHandlerWith(t, Options{DemoMode: true, DemoStore: store}))
			req := httptest.NewRequest(tt.method, "/demo/switch/"+tt.id, nil)
			if tt.crossSite {
				req.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			require.Empty(t, rec.Header().Values("Set-Cookie"))
			require.Zero(t, store.sessionCalls)
			require.Zero(t, store.userCalls)
		})
	}
}

func TestDemoSwitchStoreError(t *testing.T) {
	for _, tt := range []struct {
		name       string
		err        error
		wantStatus int
	}{
		{"seed user missing", demosession.ErrDemoUserNotFound, http.StatusNotFound},
		{"database error", errors.New("database unavailable"), http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &demoTestStore{err: tt.err}
			router := routerFor(newTestHandlerWith(t, Options{DemoMode: true, DemoStore: store}))
			path := "/demo/switch/" + demoseed.UserID("demo-manager").String()
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))

			require.Equal(t, tt.wantStatus, rec.Code)
			require.NotContains(t, rec.Body.String(), tt.err.Error())
			require.Empty(t, rec.Header().Values("Set-Cookie"))
			require.Equal(t, 1, store.sessionCalls)
			require.Zero(t, store.userCalls)
		})
	}
}
