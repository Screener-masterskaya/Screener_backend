package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/profile"
)

func (h assessmentHandler) profile(w http.ResponseWriter, r *http.Request) {
	owner, trackID, period, ok := h.trackPeriod(w, r)
	if !ok {
		return
	}
	report, err := h.store.GetForProfile(r.Context(), owner, trackID, period)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	result, err := profile.FromReport(report)
	if err != nil {
		h.log.ErrorContext(r.Context(), "invalid profile data", "error", err)
		writeAssessmentProblem(w, r, http.StatusInternalServerError, "internal", "")
		return
	}
	writeAssessmentJSON(w, http.StatusOK, result)
}

func (h assessmentHandler) trackPeriod(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, assessment.Period, bool) {
	owner, err := h.owner(w, r)
	if err != nil {
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	query := r.URL.Query()
	trackID, err := uuid.Parse(query.Get("track_id"))
	if err != nil || trackID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_track_id", "track_id must be a UUID")
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	period, err := assessment.ParsePeriod(query.Get("period"), query.Get("period_from"), query.Get("period_to"))
	if err != nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_period", err.Error())
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	return owner, trackID, period, true
}
