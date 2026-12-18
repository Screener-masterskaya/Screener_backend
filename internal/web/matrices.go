package web

import (
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

const (
	matrixPageSize = 50
	afterCreatedAt = "after_created_at"
	afterMatrixID  = "after_id"
)

type matricesPage struct {
	Items         []catalog.MatrixSummary
	ReportEnabled bool
	FirstHref     string
	NextHref      string
}

func (h *Handler) matrices(w http.ResponseWriter, r *http.Request) {
	after, ok := matricesPosition(r.URL.RawQuery)
	if !ok {
		h.render(w, r, http.StatusBadRequest, "error", "Ошибка", map[string]any{
			"Title": "Неверная ссылка на страницу библиотеки",
			"Text":  "Откройте библиотеку из меню, чтобы вернуться к началу списка.",
		})
		return
	}

	page, err := h.matrixReader.ListMatrices(
		r.Context(),
		catalog.ListParams{
			Limit: matrixPageSize,
			After: after,
		},
	)
	if err != nil {
		h.serverError(w, r, err)
		return
	}

	data := matricesPage{Items: page.Items, ReportEnabled: h.reportStore != nil && h.reportMiddleware != nil}
	if after != nil {
		data.FirstHref = matricesNav.Href
	}
	if page.Next != nil {
		query := url.Values{
			afterCreatedAt: {page.Next.CreatedAt.UTC().Format(time.RFC3339Nano)},
			afterMatrixID:  {page.Next.MatrixID.String()},
		}
		data.NextHref = matricesNav.Href + "?" + query.Encode()
	}
	h.render(w, r, http.StatusOK, matricesNav.Key, matricesNav.Label, data)
}

func matricesPosition(rawQuery string) (*catalog.Position, bool) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, false
	}
	timestamps, ids := query[afterCreatedAt], query[afterMatrixID]
	if len(timestamps) == 0 && len(ids) == 0 {
		return nil, true
	}
	if len(timestamps) != 1 || len(ids) != 1 {
		return nil, false
	}
	createdAt, err := time.Parse(time.RFC3339Nano, timestamps[0])
	if err != nil {
		return nil, false
	}
	matrixID, err := uuid.Parse(ids[0])
	if err != nil {
		return nil, false
	}
	return &catalog.Position{CreatedAt: createdAt, MatrixID: matrixID}, true
}
