package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

type profileStoreStub struct {
	AssessmentStore
	get func(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error)
}

func (s profileStoreStub) GetForProfile(ctx context.Context, owner, track uuid.UUID, period assessment.Period) (assessment.Report, error) {
	return s.get(ctx, owner, track, period)
}

func TestProfile(t *testing.T) {
	owner, track, group, level := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	store := profileStoreStub{get: func(_ context.Context, who, id uuid.UUID, period assessment.Period) (assessment.Report, error) {
		require.Equal(t, owner, who)
		require.Equal(t, track, id)
		require.Equal(t, "2026-10-01", period.From.Format("2006-01-02"))
		require.Equal(t, "2026-12-31", period.To.Format("2006-01-02"))
		score := 1
		return assessment.Report{
			MaxLevel: 2,
			Levels:   []assessment.Level{{ID: uuid.New(), Score: 1}, {ID: level, Score: 2}},
			Items: []assessment.Item{
				{GroupID: group, GroupName: "SQL", LevelID: level, Answer: assessment.Answer{Score: &score}},
				{GroupID: group, GroupName: "SQL", LevelID: level},
			},
		}, nil
	}}
	router := chi.NewRouter()
	RegisterAssessmentRoutes(router, store, slog.Default(), func(context.Context) (uuid.UUID, bool) { return owner, true })
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/profile?track_id="+track.String()+"&period=2026-Q4", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
	require.JSONEq(t, `{"max_level":2,"groups":[{"id":"`+group.String()+`","name":"SQL","current":1,"target":2}]}`, rec.Body.String())
}

func TestProfileInvalidRequest(t *testing.T) {
	track := "track_id=" + uuid.NewString()
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"", http.StatusUnauthorized},
		{"period=2026-Q1", http.StatusBadRequest},
		{"track_id=bad&period=2026-Q1", http.StatusBadRequest},
		{track + "&period=2026-Q5", http.StatusBadRequest},
		{track, http.StatusBadRequest},
	} {
		t.Run(tc.query, func(t *testing.T) {
			router := chi.NewRouter()
			RegisterAssessmentRoutes(router, nil, slog.Default(), func(context.Context) (uuid.UUID, bool) {
				return uuid.New(), tc.status != http.StatusUnauthorized
			})
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me/profile?"+tc.query, nil))
			require.Equal(t, tc.status, rec.Code)
		})
	}
}
