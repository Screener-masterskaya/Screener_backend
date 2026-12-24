package web

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
)

func (h *Handler) team(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	viewer, ok := demosession.UserID(r.Context())
	if !ok {
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
		return
	}
	members, err := h.reportStore.ListTeam(r.Context(), viewer, assessment.TeamFilter{})
	if errors.Is(err, assessment.ErrTeamForbidden) {
		http.Error(w, "Доступ запрещён", http.StatusForbidden)
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	h.render(w, r, http.StatusOK, "team", "Моя команда", members)
}

// The card accepts a bare user ID when there is no assessment to display.
func teamCardURL(member assessment.TeamMember) string {
	path := "/manager/team/" + member.ID.String()
	if member.TrackID == nil {
		return path
	}
	query := url.Values{
		"track_id":    {member.TrackID.String()},
		"period_from": {member.PeriodFrom.Format(time.DateOnly)},
		"period_to":   {member.PeriodTo.Format(time.DateOnly)},
	}
	return path + "?" + query.Encode()
}
