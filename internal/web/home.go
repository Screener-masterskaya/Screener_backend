package web

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
)

// AssessmentStore also supplies the read-only overview used on the demo home page.
type AssessmentStore interface {
	api.AssessmentStore
	DemoOverview(context.Context, uuid.UUID, assessment.Period) (assessment.Overview, error)
}

type homePage struct {
	MatricesHref string
	ChooseRole   bool
	assessment.Overview
	ShowTeam       bool
	ReportsEnabled bool
	PeriodFrom     string
	PeriodTo       string
}

func (h *Handler) home(w http.ResponseWriter, r *http.Request) {
	var data homePage
	if h.matrixReader != nil {
		data.MatricesHref = matricesNav.Href
	}
	if h.demoEnabled() {
		owner, ok := demosession.UserID(r.Context())
		data.ChooseRole = !ok || !demoseed.IsSwitchableUser(owner)
		if !data.ChooseRole && h.reportStore != nil {
			period := assessment.Period(demoseed.DemoPeriod(time.Now()))
			overview, err := h.reportStore.DemoOverview(r.Context(), owner, period)
			if err != nil {
				h.serverError(w, r, err)
				return
			}
			data.Overview = overview
			data.ShowTeam = overview.Team != nil
			data.ReportsEnabled = h.matrixReader != nil && h.reportMiddleware != nil
			data.PeriodFrom = period.From.Format(time.DateOnly)
			data.PeriodTo = period.To.Format(time.DateOnly)
		}
	}
	h.render(w, r, http.StatusOK, "home", "Главная", data)
}
