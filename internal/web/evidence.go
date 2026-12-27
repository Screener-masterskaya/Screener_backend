package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const evidencePageSize = 50

// EvidenceStore is the owner-scoped evidence API used by the web UI.
type EvidenceStore interface {
	List(ctx context.Context, userID uuid.UUID, filter evidence.Filter) (evidence.Page, error)
	Accept(ctx context.Context, userID, id uuid.UUID) (evidence.Evidence, error)
	EditFunc(ctx context.Context, userID, id uuid.UUID, apply func(evidence.Fields) (evidence.Fields, error)) (evidence.Evidence, error)
	Reject(ctx context.Context, userID, id uuid.UUID, reason string) (evidence.Evidence, error)
}

// FactTypeLister supplies the select options for the evidence edit form.
type FactTypeLister interface {
	ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error)
}

type evidencePageData struct {
	Status         evidence.Status
	IsQueue        bool
	IsAchievements bool
	Items          []evidenceCard
	Error          string
	ReadOnly       bool
	EmptyTitle     string
	EmptyText      string
}

type evidenceCard struct {
	ID              string
	Title           string
	Description     string
	FactTypeName    string
	Source          string
	SourceURL       string
	HasSourceURL    bool
	Period          string
	PeriodFrom      string
	PeriodTo        string
	Status          string
	StatusTone      string
	Primary         *evidenceMatch
	Matches         []evidenceMatch
	MoreMatches     int
	FactTypeOptions []evidenceFactTypeOption
	ShowActions     bool
}

type evidenceMatch struct {
	SkillName  string
	Confidence string
	Reason     string
	ProposedBy string
}

type evidenceFactTypeOption struct {
	ID       uuid.UUID
	Name     string
	Selected bool
}

func (h *Handler) evidenceRoutes(r chi.Router) {
	writable := r.With(demosession.RequireWritable(reportWriteForbidden))
	r.Get("/evidence", h.showEvidence)
	writable.Post("/evidence/{id}/accept", h.acceptEvidence)
	writable.Post("/evidence/{id}/reject", h.rejectEvidence)
	writable.Post("/evidence/{id}/edit", h.editEvidence)
}

func (h *Handler) showEvidence(w http.ResponseWriter, r *http.Request) {
	owner, ok := demosession.UserID(r.Context())
	if !ok {
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
		return
	}
	status, ok := evidenceStatusFromRequest(r)
	if !ok {
		http.NotFound(w, r)
		return
	}

	items, err := h.evidenceList(r, owner, status)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	factTypes, err := h.evidenceFactTypes(r.Context())
	if err != nil {
		h.serverError(w, r, err)
		return
	}

	pageName := "evidence"
	if status == evidence.StatusAccepted {
		pageName = "achievements"
	}
	h.render(w, r, http.StatusOK, pageName, evidenceTitle(status), h.evidencePageData(r.Context(), status, items, factTypes, ""))
}

func (h *Handler) acceptEvidence(w http.ResponseWriter, r *http.Request) {
	owner, id, status, ok := h.evidenceActionTarget(w, r)
	if !ok {
		return
	}
	_, err := h.evidenceStore.Accept(r.Context(), owner, id)
	h.finishEvidenceAction(w, r, status, err)
}

func (h *Handler) rejectEvidence(w http.ResponseWriter, r *http.Request) {
	owner, id, status, ok := h.evidenceActionTarget(w, r)
	if !ok {
		return
	}
	_, err := h.evidenceStore.Reject(r.Context(), owner, id, "")
	h.finishEvidenceAction(w, r, status, err)
}

func (h *Handler) editEvidence(w http.ResponseWriter, r *http.Request) {
	owner, id, status, ok := h.evidenceActionTarget(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		h.finishEvidenceProblem(w, r, status, http.StatusBadRequest, "Не удалось прочитать форму.")
		return
	}

	title := strings.TrimSpace(r.PostForm.Get("title"))
	if title == "" {
		h.finishEvidenceProblem(w, r, status, http.StatusUnprocessableEntity, "Укажите название факта.")
		return
	}
	factTypeID, err := uuid.Parse(strings.TrimSpace(r.PostForm.Get("fact_type_id")))
	if err != nil || factTypeID == uuid.Nil {
		h.finishEvidenceProblem(w, r, status, http.StatusUnprocessableEntity, "Выберите тип факта.")
		return
	}
	period, err := assessment.ParsePeriod("", r.PostForm.Get("period_from"), r.PostForm.Get("period_to"))
	if err != nil {
		h.finishEvidenceProblem(w, r, status, http.StatusUnprocessableEntity, "Укажите корректный период.")
		return
	}
	description := optionalFormString(r.PostForm.Get("description"))
	sourceURL := optionalFormString(r.PostForm.Get("source_url"))

	_, err = h.evidenceStore.EditFunc(r.Context(), owner, id, func(cur evidence.Fields) (evidence.Fields, error) {
		cur.Title = title
		cur.Description = description
		cur.FactTypeID = factTypeID
		cur.PeriodFrom = period.From
		cur.PeriodTo = period.To
		cur.SourceURL = sourceURL
		return cur, nil
	})
	h.finishEvidenceAction(w, r, status, err)
}

func (h *Handler) evidenceActionTarget(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, evidence.Status, bool) {
	owner, ok := demosession.UserID(r.Context())
	if !ok {
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
		return uuid.Nil, uuid.Nil, "", false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		http.NotFound(w, r)
		return uuid.Nil, uuid.Nil, "", false
	}
	status, ok := evidenceStatusFromRequest(r)
	if !ok || status != evidence.StatusSuggested {
		http.NotFound(w, r)
		return uuid.Nil, uuid.Nil, "", false
	}
	return owner, id, status, true
}

func (h *Handler) finishEvidenceAction(w http.ResponseWriter, r *http.Request, status evidence.Status, err error) {
	if err != nil {
		code, message := evidenceActionError(err)
		if code == http.StatusInternalServerError {
			h.log.ErrorContext(r.Context(), "evidence action failed",
				"request_id", httpmw.RequestIDFromContext(r.Context()))
		}
		h.finishEvidenceProblem(w, r, status, code, message)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		h.renderEvidenceFragment(w, r, status, http.StatusOK, "")
		return
	}
	http.Redirect(w, r, "/evidence?status="+url.QueryEscape(string(status)), http.StatusSeeOther)
}

func (h *Handler) finishEvidenceProblem(w http.ResponseWriter, r *http.Request, status evidence.Status, code int, message string) {
	if r.Header.Get("HX-Request") == "true" {
		h.renderEvidenceFragment(w, r, status, code, message)
		return
	}
	http.Error(w, message, code)
}

func (h *Handler) renderEvidenceFragment(w http.ResponseWriter, r *http.Request, status evidence.Status, code int, message string) {
	owner, ok := demosession.UserID(r.Context())
	if !ok {
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
		return
	}
	items, err := h.evidenceList(r, owner, status)
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	factTypes, err := h.evidenceFactTypes(r.Context())
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	h.renderFragmentStatus(w, r, code, "evidence", "evidence-list", h.evidencePageData(r.Context(), status, items, factTypes, message))
}

func (h *Handler) evidenceList(r *http.Request, owner uuid.UUID, status evidence.Status) ([]evidence.Evidence, error) {
	page, err := h.evidenceStore.List(r.Context(), owner, evidence.Filter{
		Statuses: []evidence.Status{status},
		Limit:    evidencePageSize,
	})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

func (h *Handler) evidenceFactTypes(ctx context.Context) ([]model.FactType, error) {
	if h.factTypes == nil {
		return nil, nil
	}
	page, err := h.factTypes.ListFactTypes(ctx, model.ListFactTypesParams{Limit: model.MaxListLimit})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

func (h *Handler) evidencePageData(ctx context.Context, status evidence.Status, items []evidence.Evidence, factTypes []model.FactType, errMsg string) evidencePageData {
	readOnly := demosession.IsReadOnly(ctx)
	data := evidencePageData{
		Status:         status,
		IsQueue:        status == evidence.StatusSuggested,
		IsAchievements: status == evidence.StatusAccepted,
		ReadOnly:       readOnly,
		Error:          errMsg,
	}
	switch status {
	case evidence.StatusSuggested:
		data.EmptyTitle = "Очередь пуста"
		data.EmptyText = "Предложений от AI-агента пока нет. Когда агент пришлёт факты, они появятся здесь."
	case evidence.StatusAccepted:
		data.EmptyTitle = "Достижений пока нет"
		data.EmptyText = "Примите или исправьте предложение в очереди — оно появится здесь."
	default:
		data.EmptyTitle = "Фактов нет"
		data.EmptyText = "В выбранном статусе пока нет доказательств."
	}
	for _, ev := range items {
		data.Items = append(data.Items, toEvidenceCard(ev, factTypes, readOnly))
	}
	return data
}

func toEvidenceCard(ev evidence.Evidence, factTypes []model.FactType, readOnly bool) evidenceCard {
	card := evidenceCard{
		ID:           ev.ID.String(),
		Title:        ev.Title,
		Description:  pointerText(ev.Description),
		FactTypeName: ev.FactTypeName,
		Source:       ev.Source,
		Period:       evidencePeriodLabel(ev.PeriodFrom, ev.PeriodTo),
		PeriodFrom:   ev.PeriodFrom.Format(time.DateOnly),
		PeriodTo:     ev.PeriodTo.Format(time.DateOnly),
		Status:       string(ev.Status),
		StatusTone:   evidenceStatusTone(ev.Status),
		ShowActions:  ev.Status == evidence.StatusSuggested && !readOnly,
	}
	if ev.SourceURL != nil {
		card.SourceURL = *ev.SourceURL
		card.HasSourceURL = true
	}
	for _, ft := range factTypes {
		card.FactTypeOptions = append(card.FactTypeOptions, evidenceFactTypeOption{
			ID: ft.ID, Name: ft.Name, Selected: ft.ID == ev.FactTypeID,
		})
	}
	card.Matches, card.Primary = evidenceMatchViews(ev.Matches)
	if card.Primary != nil && len(card.Matches) > 0 {
		card.MoreMatches = len(card.Matches) - 1
	}
	return card
}

func evidenceMatchViews(matches []evidence.Match) ([]evidenceMatch, *evidenceMatch) {
	views := make([]evidenceMatch, len(matches))
	primaryIndex := -1
	bestConfidence := -1.0
	for i, m := range matches {
		name := "—"
		if m.SkillName != nil && strings.TrimSpace(*m.SkillName) != "" {
			name = *m.SkillName
		}
		views[i] = evidenceMatch{
			SkillName:  name,
			Confidence: formatConfidence(m.Confidence),
			Reason:     m.Reason,
			ProposedBy: m.ProposedBy.String(),
		}
		confidence := -1.0
		if m.Confidence != nil {
			confidence = *m.Confidence
		}
		if primaryIndex == -1 || confidence > bestConfidence {
			primaryIndex, bestConfidence = i, confidence
		}
	}
	if primaryIndex == -1 {
		return views, nil
	}
	primary := views[primaryIndex]
	return views, &primary
}

func formatConfidence(value *float64) string {
	if value == nil {
		return ""
	}
	return fmt.Sprintf("%.0f%%", *value*100)
}

func evidencePeriodLabel(from, to time.Time) string {
	if from.Day() == 1 && (int(from.Month())-1)%3 == 0 && to.Equal(from.AddDate(0, 3, -1)) {
		return fmt.Sprintf("%d-Q%d", from.Year(), (int(from.Month())-1)/3+1)
	}
	return from.Format(time.DateOnly) + " — " + to.Format(time.DateOnly)
}

func evidenceStatusTone(status evidence.Status) string {
	switch status {
	case evidence.StatusAccepted:
		return "success"
	case evidence.StatusEdited:
		return "info"
	case evidence.StatusRejected:
		return "danger"
	default:
		return "warning"
	}
}

func evidenceTitle(status evidence.Status) string {
	switch status {
	case evidence.StatusAccepted:
		return "Мои достижения"
	case evidence.StatusSuggested:
		return "Очередь подтверждений"
	default:
		return "Доказательства"
	}
}

func evidenceStatusFromRequest(r *http.Request) (evidence.Status, bool) {
	raw := r.URL.Query().Get("status")
	if raw == "" {
		raw = string(evidence.StatusSuggested)
	}
	status := evidence.Status(raw)
	switch status {
	case evidence.StatusSuggested, evidence.StatusAccepted, evidence.StatusEdited, evidence.StatusRejected:
		return status, true
	default:
		return "", false
	}
}

func evidenceActionError(err error) (int, string) {
	switch {
	case errors.Is(err, evidence.ErrNotFound):
		return http.StatusNotFound, "Доказательство не найдено."
	case errors.Is(err, evidence.ErrTransition):
		return http.StatusConflict, "Действие уже недоступно: статус факта изменился."
	case errors.Is(err, evidence.ErrInvalid):
		return http.StatusUnprocessableEntity, "Проверьте заполнение полей."
	default:
		return http.StatusInternalServerError, "Не удалось сохранить изменения. Попробуйте ещё раз."
	}
}

func pointerText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func optionalFormString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return &value
}
