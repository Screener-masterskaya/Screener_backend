package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

type reportTestStore struct {
	AssessmentStore
	report    assessment.Report
	readiness assessment.ReadinessReport
	attached  uuid.UUID
	detached  uuid.UUID
	submitted bool
	submitErr error
	available []evidence.Evidence
}

func (s *reportTestStore) List(context.Context, uuid.UUID, evidence.Filter) (evidence.Page, error) {
	return evidence.Page{Items: s.available}, nil
}

func (s *reportTestStore) AttachEvidence(_ context.Context, _, _ uuid.UUID, _ assessment.Period, _, evID uuid.UUID) (assessment.Report, error) {
	s.attached = evID
	return s.report, nil
}

func (s *reportTestStore) DetachEvidence(_ context.Context, _, _ uuid.UUID, _ assessment.Period, _, evID uuid.UUID) (assessment.Report, error) {
	s.detached = evID
	return s.report, nil
}

func (s *reportTestStore) Submit(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error) {
	if s.submitErr != nil {
		return assessment.Report{}, s.submitErr
	}
	s.submitted = true
	s.report.Status = "submitted"
	return s.report, nil
}

func (s *reportTestStore) Get(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error) {
	return s.report, nil
}

func (s *reportTestStore) GetReadiness(context.Context, uuid.UUID, uuid.UUID, assessment.Period, *int) (assessment.ReadinessReport, error) {
	return s.readiness, nil
}

func (s *reportTestStore) Save(_ context.Context, _, _ uuid.UUID, _ assessment.Period, answers []assessment.Answer) (assessment.Report, error) {
	if answers[0].Score == nil || *answers[0].Score > s.report.MaxLevel {
		return assessment.Report{}, assessment.ErrInvalidItems
	}
	s.report.Items[0].Answer = answers[0]
	s.report.Answered = 1
	return s.report, nil
}

type reportTestSession struct {
	demosession.Store
}

func (reportTestSession) CreateUser(context.Context, [sha256.Size]byte, time.Time) (uuid.UUID, error) {
	return uuid.New(), nil
}

func TestReportScaleAndAutosave(t *testing.T) {
	track, requirement := uuid.New(), uuid.New()
	zero := 0
	store := &reportTestStore{report: assessment.Report{
		Track: assessment.Track{ID: track}, Total: 1, MaxLevel: 8,
		Items: []assessment.Item{{Answer: assessment.Answer{RequirementID: requirement, Score: &zero}, GroupName: "Данные", Criterion: "Требование"}},
	}}
	for i := 1; i <= 8; i++ {
		store.report.Levels = append(store.report.Levels, assessment.Level{Score: i, Name: "Уровень " + string(rune('0'+i))})
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	h, err := New(log, Options{
		MatrixReader:    struct{ catalog.Reader }{},
		HomeMiddleware:  demosession.Middleware(reportTestSession{}, log, false),
		AssessmentStore: store,
	})
	require.NoError(t, err)
	r := chi.NewRouter()
	h.Routes(r)
	pageURL := "/reports/" + track.String() + "?period=2026-Q4"
	itemURL := "/reports/" + track.String() + "/items/" + requirement.String() + "?period=2026-Q4"
	get := func() string {
		t.Helper()
		res := httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, pageURL, nil))
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		return res.Body.String()
	}
	page := get()
	require.Contains(t, page, "Данные")
	require.Contains(t, page, `value="0" selected>Не владею`)
	require.Contains(t, page, `value="8">Уровень 8`)
	require.NotContains(t, page, `value="9"`)
	profileURL := "/reports/" + track.String() + "/profile?period_from=2026-10-01&period_to=2026-12-31"
	require.Contains(t, page, strings.ReplaceAll(profileURL, "&", "&amp;"))
	resProfile := httptest.NewRecorder()
	r.ServeHTTP(resProfile, httptest.NewRequest(http.MethodGet, profileURL, nil))
	require.Equal(t, http.StatusOK, resProfile.Code, resProfile.Body.String())
	require.Contains(t, resProfile.Body.String(), `data-profile-url="/api/v1/me/profile?track_id=`+
		track.String()+`&amp;period_from=2026-10-01&amp;period_to=2026-12-31"`)
	require.Contains(t, resProfile.Body.String(), "Заполните отчёт")

	save := func(score string) *httptest.ResponseRecorder {
		form := url.Values{"score": {score}, "comment": {"Проверено"}}
		req := httptest.NewRequest(http.MethodPost, itemURL, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		return res
	}
	res := save("8")
	require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	require.Contains(t, res.Body.String(), `hx-swap-oob="true"`)
	require.Contains(t, res.Body.String(), "Заполнено 1 из 1")
	require.Equal(t, http.StatusUnprocessableEntity, save("9").Code)
	page = get()
	require.Contains(t, page, `value="8" selected>Уровень 8`)
	require.Contains(t, page, "Проверено")
}

func TestGapsDisplaysReadinessPolicyExamples(t *testing.T) {
	var examples []struct {
		Name           string            `json:"name"`
		Source         string            `json:"source"`
		DisplayPercent string            `json:"display_percent"`
		Groups         []readiness.Group `json:"groups"`
	}
	data, err := os.ReadFile("../readiness/testdata/policy_examples.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &examples))
	policy, err := readiness.NewWeighted(readiness.DefaultThreshold)
	require.NoError(t, err)

	store := &reportTestStore{}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	h, err := New(log, Options{
		MatrixReader:    struct{ catalog.Reader }{},
		HomeMiddleware:  demosession.Middleware(reportTestSession{}, log, false),
		AssessmentStore: store,
	})
	require.NoError(t, err)
	r := chi.NewRouter()
	h.Routes(r)
	pageURL := "/reports/" + uuid.New().String() + "/gaps?period=2026-Q4"

	var count int
	for _, example := range examples {
		if example.DisplayPercent == "" {
			continue
		}
		count++
		t.Run(example.Name, func(t *testing.T) {
			t.Log(example.Source)
			result, err := policy.Evaluate(readiness.Input{Groups: example.Groups})
			require.NoError(t, err)
			store.readiness = assessment.ReadinessReport{Percent: result.Percent, Status: result.Status}
			res := httptest.NewRecorder()
			r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, pageURL, nil))
			require.Equal(t, http.StatusOK, res.Code, res.Body.String())
			require.Contains(t, res.Body.String(), "Готовность · <strong>"+example.DisplayPercent+"</strong>")
		})
	}
	require.Equal(t, 7, count)
}

func TestReportEvidenceAndSubmitUI(t *testing.T) {
	track, requirement, evID, otherEvID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	one := 1
	rev := 1
	store := &reportTestStore{
		report: assessment.Report{
			Track:    assessment.Track{ID: track},
			Status:   "draft",
			Total:    1,
			Answered: 1,
			MaxLevel: 4,
			Levels:   []assessment.Level{{Score: 1, Name: "E1"}},
			Items: []assessment.Item{{
				Answer:    assessment.Answer{RequirementID: requirement, Score: &one, Status: assessment.ItemScored},
				GroupName: "Данные",
				SkillName: "SQL",
				Criterion: "Пишет join",
				Evidence: []assessment.ItemEvidence{{
					EvidenceID: evID,
					Title:      "PR миграции",
					PeriodFrom: "2026-10-01",
					PeriodTo:   "2026-12-31",
					Source:     "github",
					Status:     "accepted",
				}},
			}},
		},
		available: []evidence.Evidence{
			{
				ID: evID,
				Fields: evidence.Fields{
					Title:      "PR миграции",
					PeriodFrom: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
					PeriodTo:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
				},
				Status: evidence.StatusAccepted,
			},
			{
				ID: otherEvID,
				Fields: evidence.Fields{
					Title:      "Второй факт",
					PeriodFrom: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
					PeriodTo:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
				},
				Status: evidence.StatusAccepted,
			},
		},
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	h, err := New(log, Options{
		MatrixReader:    struct{ catalog.Reader }{},
		HomeMiddleware:  demosession.Middleware(reportTestSession{}, log, false),
		AssessmentStore: store,
		EvidenceLister:  store,
	})
	require.NoError(t, err)
	r := chi.NewRouter()
	h.Routes(r)

	pageURL := "/reports/" + track.String() + "?period=2026-Q4"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, pageURL, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	require.Contains(t, body, "PR миграции")
	require.Contains(t, body, "Второй факт")
	require.NotContains(t, body, `option value="`+evID.String()+`"`)
	require.Contains(t, body, `option value="`+otherEvID.String()+`"`)
	require.Contains(t, body, "Прикрепить")
	require.Contains(t, body, "Открепить")
	require.Contains(t, body, "Отправить отчёт")

	form := url.Values{"evidence_id": {evID.String()}}
	attachReq := httptest.NewRequest(http.MethodPost, "/reports/"+track.String()+"/items/"+requirement.String()+"/evidence?period=2026-Q4", strings.NewReader(form.Encode()))
	attachReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	attachRes := httptest.NewRecorder()
	r.ServeHTTP(attachRes, attachReq)
	require.Equal(t, http.StatusSeeOther, attachRes.Code)
	require.Equal(t, evID, store.attached)

	detachReq := httptest.NewRequest(http.MethodPost, "/reports/"+track.String()+"/items/"+requirement.String()+"/evidence/"+evID.String()+"/detach?period=2026-Q4", nil)
	detachRes := httptest.NewRecorder()
	r.ServeHTTP(detachRes, detachReq)
	require.Equal(t, http.StatusSeeOther, detachRes.Code)
	require.Equal(t, evID, store.detached)

	submitRes := httptest.NewRecorder()
	r.ServeHTTP(submitRes, httptest.NewRequest(http.MethodPost, "/reports/"+track.String()+"/submit?period=2026-Q4", nil))
	require.Equal(t, http.StatusSeeOther, submitRes.Code)
	require.True(t, store.submitted)

	store.report.Items[0].Evidence[0].Revision = &rev
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, pageURL, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body = rec.Body.String()
	require.Contains(t, body, "Отправлен")
	require.Contains(t, body, "PR миграции")
	require.Contains(t, body, "v1")
	require.NotContains(t, body, "Прикрепить")
	require.NotContains(t, body, "Открепить")
	require.NotContains(t, body, "Отправить отчёт")
}

func TestReportWithdrawnEvidenceWarningAndSubmit422(t *testing.T) {
	track, requirement, evID := uuid.New(), uuid.New(), uuid.New()
	one := 1
	store := &reportTestStore{
		submitErr: assessment.ErrEvidenceNotUsable,
		report: assessment.Report{
			Track:    assessment.Track{ID: track},
			Status:   "draft",
			Total:    1,
			Answered: 1,
			MaxLevel: 4,
			Levels:   []assessment.Level{{Score: 1, Name: "E1"}},
			Items: []assessment.Item{{
				Answer:    assessment.Answer{RequirementID: requirement, Score: &one, Status: assessment.ItemScored},
				GroupName: "Данные",
				SkillName: "SQL",
				Criterion: "Пишет join",
				Evidence: []assessment.ItemEvidence{{
					EvidenceID: evID,
					Title:      "Отозванный факт",
					PeriodFrom: "2026-10-01",
					PeriodTo:   "2026-12-31",
					Source:     "github",
					Status:     "rejected",
				}},
			}},
		},
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	h, err := New(log, Options{
		MatrixReader:    struct{ catalog.Reader }{},
		HomeMiddleware:  demosession.Middleware(reportTestSession{}, log, false),
		AssessmentStore: store,
		EvidenceLister:  store,
	})
	require.NoError(t, err)
	r := chi.NewRouter()
	h.Routes(r)

	pageURL := "/reports/" + track.String() + "?period=2026-Q4"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, pageURL, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Отозван - открепите перед отправкой")

	submitRes := httptest.NewRecorder()
	r.ServeHTTP(submitRes, httptest.NewRequest(http.MethodPost, "/reports/"+track.String()+"/submit?period=2026-Q4", nil))
	require.Equal(t, http.StatusUnprocessableEntity, submitRes.Code, submitRes.Body.String())
	require.Contains(t, submitRes.Body.String(), "В черновике есть отозванные факты - открепите их перед отправкой.")
}
