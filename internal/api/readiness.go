package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

func (h assessmentHandler) readiness(w http.ResponseWriter, r *http.Request) {
	owner, trackID, period, ok := h.trackPeriod(w, r)
	if !ok {
		return
	}

	var passingScore *int
	if values, present := r.URL.Query()["passing_score"]; present {
		if len(values) != 1 {
			writeInvalidPassingScore(w, r)
			return
		}
		value, err := strconv.Atoi(values[0])
		if err != nil || value < 1 || value > 4 {
			writeInvalidPassingScore(w, r)
			return
		}
		passingScore = &value
	}
	report, err := h.store.GetReadiness(r.Context(), owner, trackID, period, passingScore)
	if errors.Is(err, assessment.ErrInvalidPassingScore) {
		writeInvalidPassingScore(w, r)
		return
	}
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusOK, report)
}

func writeInvalidPassingScore(w http.ResponseWriter, r *http.Request) {
	writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_passing_score", "passing_score must be between 1 and the lesser of 4 and the matrix level count")
}
