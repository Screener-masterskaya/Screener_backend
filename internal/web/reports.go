package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

type reportGroup struct {
	Name  string
	Items []assessment.Item
}

func reportWriteForbidden(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "Демонстрационный режим. Данные доступны только для просмотра.", http.StatusForbidden)
}

func (h *Handler) reportRoutes(r chi.Router) {
	writable := r.With(demosession.RequireWritable(reportWriteForbidden))
	r.Get("/reports/new/{matrixID}", h.newReport)
	writable.Post("/reports/new/{matrixID}", h.newReport)
	r.Get("/reports/{trackID}", h.showReport)
	r.Get("/reports/{trackID}/profile", h.showProfile)
	r.Get("/reports/{trackID}/gaps", h.showGaps)
	writable.Post("/reports/{trackID}/items/{requirementID}", h.saveReportItem)
}

func (h *Handler) newReport(w http.ResponseWriter, r *http.Request) {
	owner, ok := demosession.UserID(r.Context())
	if !ok {
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
		return
	}
	matrixID, err := uuid.Parse(chi.URLParam(r, "matrixID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	matrix, err := h.matrixReader.GetMatrix(r.Context(), matrixID)
	if errors.Is(err, catalog.ErrMatrixNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	now := time.Now().UTC()
	quarter := strconv.Itoa(now.Year()) + "-Q" + strconv.Itoa((int(now.Month())-1)/3+1)
	if r.Method == http.MethodGet {
		h.render(w, r, http.StatusOK, "report-start", "Отчёт по навыкам", reportStartData(matrix, quarter, ""))
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	err = r.ParseForm()
	quarter = r.PostForm.Get("period")
	period, periodErr := assessment.ParsePeriod(quarter, "", "")
	current, currentErr := uuid.Parse(r.PostForm.Get("current_level_id"))
	target, targetErr := uuid.Parse(r.PostForm.Get("target_level_id"))
	if err != nil || periodErr != nil || currentErr != nil || targetErr != nil || current == uuid.Nil || target == uuid.Nil {
		h.render(w, r, http.StatusBadRequest, "report-start", "Отчёт по навыкам", reportStartData(matrix, quarter, "Укажите квартал и оба уровня."))
		return
	}
	proposed := assessment.Track{VersionID: matrix.MatrixVersionID, CurrentLevelID: current, TargetLevelID: target}
	track, err := h.findOrCreateTrack(r.Context(), owner, proposed)
	if errors.Is(err, assessment.ErrInvalidTrack) {
		h.render(w, r, http.StatusBadRequest, "report-start", "Отчёт по навыкам", reportStartData(matrix, quarter, "Выберите уровни опубликованной матрицы."))
		return
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	if _, err = h.reportStore.Get(r.Context(), owner, track.ID, period); errors.Is(err, assessment.ErrNotFound) {
		_, err = h.reportStore.Save(r.Context(), owner, track.ID, period, []assessment.Answer{})
	}
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/reports/"+track.ID.String()+"?"+reportQuery(period), http.StatusSeeOther)
}

func reportStartData(matrix catalog.MatrixDetail, quarter, message string) any {
	return struct {
		Matrix  catalog.MatrixDetail
		Quarter string
		Error   string
	}{matrix, quarter, message}
}

func (h *Handler) findOrCreateTrack(ctx context.Context, owner uuid.UUID, proposed assessment.Track) (assessment.Track, error) {
	tracks, err := h.reportStore.ListTracks(ctx, owner)
	if err != nil {
		return assessment.Track{}, err
	}
	for _, track := range tracks {
		if track.VersionID == proposed.VersionID && track.CurrentLevelID == proposed.CurrentLevelID && track.TargetLevelID == proposed.TargetLevelID {
			return track, nil
		}
	}
	return h.reportStore.CreateTrack(ctx, owner, proposed)
}

func reportQuery(period assessment.Period) string {
	return url.Values{"period_from": {period.From.Format(time.DateOnly)}, "period_to": {period.To.Format(time.DateOnly)}}.Encode()
}

func reportRequest(r *http.Request) (owner, track uuid.UUID, period assessment.Period, ok bool) {
	owner, ok = demosession.UserID(r.Context())
	track, trackErr := uuid.Parse(chi.URLParam(r, "trackID"))
	q := r.URL.Query()
	period, periodErr := assessment.ParsePeriod(q.Get("period"), q.Get("period_from"), q.Get("period_to"))
	return owner, track, period, ok && trackErr == nil && periodErr == nil
}

func (h *Handler) showReport(w http.ResponseWriter, r *http.Request) {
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
	var groups []reportGroup
	for i, item := range report.Items {
		if i == 0 || item.GroupID != report.Items[i-1].GroupID {
			groups = append(groups, reportGroup{Name: item.GroupName})
		}
		group := &groups[len(groups)-1]
		group.Items = append(group.Items, item)
	}
	h.render(w, r, http.StatusOK, "report", "Отчёт по навыкам", struct {
		Report assessment.Report
		Groups []reportGroup
		Query  string
	}{report, groups, reportQuery(period)})
}

func (h *Handler) saveReportItem(w http.ResponseWriter, r *http.Request) {
	owner, track, period, ok := reportRequest(r)
	requirement, err := uuid.Parse(chi.URLParam(r, "requirementID"))
	if !ok || err != nil || requirement == uuid.Nil {
		http.NotFound(w, r)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil || len(r.PostForm["score"]) != 1 || len(r.PostForm["comment"]) != 1 {
		h.reportSaveError(w, r, "Не удалось прочитать ответ. Проверьте длину комментария.")
		return
	}
	answer := assessment.Answer{RequirementID: requirement, Comment: r.PostForm.Get("comment")}
	raw := r.PostForm.Get("score")
	switch raw {
	case "na":
		answer.Status = assessment.ItemNotApplicable
		answer.NAReason = strings.TrimSpace(r.PostForm.Get("na_reason"))
		if answer.NAReason == "" {
			h.reportSaveError(w, r, "Укажите причину, по которой требование неприменимо.")
			return
		}
	case "":
	default:
		score, err := strconv.Atoi(raw)
		if err != nil {
			h.reportSaveError(w, r, "Выберите значение из шкалы матрицы.")
			return
		}
		answer.Score = &score
	}
	report, err := h.reportStore.Save(r.Context(), owner, track, period, []assessment.Answer{answer})
	switch {
	case errors.Is(err, assessment.ErrInvalidItems):
		h.reportSaveError(w, r, "Ответ не сохранён. Проверьте оценку и требование.")
	case errors.Is(err, assessment.ErrNotFound):
		h.reportSaveError(w, r, "Отчёт недоступен. Откройте его заново.")
	case err != nil:
		h.log.ErrorContext(r.Context(), "save report item", "request_id", httpmw.RequestIDFromContext(r.Context()))
		h.reportSaveError(w, r, "Не удалось сохранить. Повторите попытку.")
	case r.Header.Get("HX-Request") == "true":
		h.renderFragment(w, r, "report", "report-saved", report)
	default:
		http.Redirect(w, r, "/reports/"+track.String()+"?"+reportQuery(period), http.StatusSeeOther)
	}
}

func (h *Handler) reportSaveError(w http.ResponseWriter, r *http.Request, message string) {
	if r.Header.Get("HX-Request") == "true" {
		h.renderFragmentStatus(w, r, http.StatusUnprocessableEntity, "report", "report-save-error", message)
		return
	}
	http.Error(w, message, http.StatusUnprocessableEntity)
}

func scoreIs(score *int, value int) bool {
	return score != nil && *score == value
}
