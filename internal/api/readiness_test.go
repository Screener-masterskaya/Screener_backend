package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

type readinessStoreStub struct {
	AssessmentStore
	get func(context.Context, uuid.UUID, uuid.UUID, assessment.Period, *int) (assessment.ReadinessReport, error)
}

func (s readinessStoreStub) GetReadiness(ctx context.Context, owner, track uuid.UUID, period assessment.Period, passing *int) (assessment.ReadinessReport, error) {
	return s.get(ctx, owner, track, period, passing)
}

func TestReadinessRoute(t *testing.T) {
	owner, track := uuid.New(), uuid.New()
	store := readinessStoreStub{get: func(_ context.Context, gotOwner, gotTrack uuid.UUID, period assessment.Period, passing *int) (assessment.ReadinessReport, error) {
		require.Equal(t, owner, gotOwner)
		require.Equal(t, track, gotTrack)
		require.Equal(t, "2026-10-01", period.From.Format(time.DateOnly))
		require.Equal(t, "2026-12-31", period.To.Format(time.DateOnly))
		require.NotNil(t, passing)
		require.Equal(t, 2, *passing)
		return assessment.ReadinessReport{
			Status: readiness.StatusNothingToAssess, PassingScore: *passing,
			Groups: []assessment.ReadinessGroup{}, Gaps: []assessment.ReadinessGap{},
			CriticalNotApplicable: []assessment.ReadinessNotApplicable{},
		}, nil
	}}
	r := chi.NewRouter()
	RegisterAssessmentRoutes(r, store, slog.Default(), func(context.Context) (uuid.UUID, bool) { return owner, true })
	path := "/api/v1/me/readiness?track_id=" + track.String() + "&period=2026-Q4"
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path+"&passing_score=2", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.JSONEq(t, `{"percent":null,"status":"nothing_to_assess","passing_score":2,"groups":[],"gaps":[],"critical_not_applicable":[]}`, res.Body.String())
	for _, query := range []string{"&passing_score=0", "&passing_score=2&passing_score=3", "&passing_score="} {
		res = httptest.NewRecorder()
		r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path+query, nil))
		require.Equal(t, http.StatusBadRequest, res.Code)
		require.Contains(t, res.Body.String(), "invalid_passing_score")
	}
}
