package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
)

type skillGapRow struct {
	SkillName      string
	Target         int
	Current, Delta string
}

func formatGapValue(value *float64, missing string) string {
	if value == nil {
		return missing
	}
	return strconv.FormatFloat(*value, 'f', 1, 64)
}

func (h *Handler) teamMember(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, err := uuid.Parse(chi.URLParam(r, "user_id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	query := r.URL.Query()
	card, err := h.readCard(r.Context(), id, manager.Selection{
		TrackID: query.Get("track_id"), Quarter: query.Get("period"),
		From: query.Get("period_from"), To: query.Get("period_to"),
	})
	switch {
	case errors.Is(err, manager.ErrInvalidSelection):
		http.Error(w, "Укажите track_id и квартал или обе даты периода", http.StatusBadRequest)
	case errors.Is(err, manager.ErrSessionRequired):
		http.Error(w, "Требуется сессия", http.StatusUnauthorized)
	case errors.Is(err, manager.ErrForbidden):
		http.Error(w, "Доступ запрещён", http.StatusForbidden)
	case errors.Is(err, manager.ErrNotFound):
		http.NotFound(w, r)
	case err != nil:
		h.serverError(w, r, err)
	default:
		data := struct {
			manager.Card
			ProfileHref string
			Gaps        []skillGapRow
		}{Card: card}
		if card.Gaps != nil {
			data.Gaps = make([]skillGapRow, 0, len(card.Gaps))
			for _, gap := range card.Gaps {
				data.Gaps = append(data.Gaps, skillGapRow{
					SkillName: gap.SkillName,
					Target:    gap.Target,
					Current:   formatGapValue(gap.Current, "Нет оценки"),
					Delta:     formatGapValue(gap.Delta, "—"),
				})
			}
		}
		if card.Profile != nil {
			selection := url.Values{}
			for _, key := range []string{"track_id", "period", "period_from", "period_to"} {
				if value := query.Get(key); value != "" {
					selection.Set(key, value)
				}
			}
			data.ProfileHref = "/api/v1/manager/team/" + id.String() + "?" + selection.Encode()
		}
		h.render(w, r, http.StatusOK, "manager-card", "Карточка сотрудника", data)
	}
}
