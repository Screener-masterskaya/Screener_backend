package web

import (
	"errors"
	"net/http"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

func (h *Handler) showProfile(w http.ResponseWriter, r *http.Request) {
	owner, track, period, ok := reportRequest(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	report, err := h.reportStore.Get(r.Context(), owner, track, period)
	if errors.Is(err, assessment.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}

	query := reportQuery(period)
	h.render(w, r, http.StatusOK, "profile", "Роза ветров", struct {
		APIHref    string
		ReportHref string
		Empty      bool
	}{
		APIHref:    "/api/v1/me/profile?track_id=" + track.String() + "&" + query,
		ReportHref: "/reports/" + track.String() + "?" + query,
		Empty:      report.Answered == 0,
	})
}
