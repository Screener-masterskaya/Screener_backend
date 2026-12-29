package web

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

func (h *Handler) showGaps(w http.ResponseWriter, r *http.Request) {
	owner, track, period, ok := reportRequest(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	report, err := h.reportStore.GetReadiness(r.Context(), owner, track, period, nil)
	if errors.Is(err, assessment.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	status := map[readiness.Status]string{
		readiness.StatusReady:           "Готов к целевому уровню",
		readiness.StatusNotReady:        "Пока не готов к целевому уровню",
		readiness.StatusNothingToAssess: "Готовность пока нельзя рассчитать",
	}[report.Status]
	var percent string
	if report.Percent != nil {
		percent = strings.Replace(fmt.Sprintf("%.1f%%", math.Round(*report.Percent*1000)/10), ".", ",", 1)
	}
	h.render(w, r, http.StatusOK, "gaps", "Гэпы", struct {
		Report     assessment.ReadinessReport
		ReportHref string
		Percent    string
		Status     string
	}{
		Report: report, ReportHref: "/reports/" + track.String() + "?" + reportQuery(period),
		Percent: percent, Status: status,
	})
}
