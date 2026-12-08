// Package api implements the public /api/v1 HTTP API for dictionaries.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const (
	skillsPath          = "/api/v1/skills"
	skillCategoriesPath = "/api/v1/skill-categories"
	factTypesPath       = "/api/v1/fact-types"
)

// DictionaryService описывает чтение словарей, необходимое HTTP-слою.
type DictionaryService interface {
	ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error)
	ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error)
	ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error)
}

// Handler обслуживает эндпоинты словарей.
type Handler struct {
	service DictionaryService
	log     *slog.Logger
}

// New создаёт обработчик словарей. log может быть nil.
func New(service DictionaryService, log *slog.Logger) *Handler {
	return &Handler{service: service, log: log}
}

// Register монтирует маршруты словарей в переданный роутер.
func (h *Handler) Register(r chi.Router) {
	r.Get(skillsPath, h.listSkills)
	r.Get(skillCategoriesPath, h.listSkillCategories)
	r.Get(factTypesPath, h.listFactTypes)
}

// listSkills возвращает страницу системных навыков.
func (h *Handler) listSkills(w http.ResponseWriter, r *http.Request) {
	params, filter, problem := h.parseSkillsParams(r)
	if problem != nil {
		writeProblem(w, r, problem)
		return
	}

	page, err := h.service.ListSkills(r.Context(), params)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	items := make([]Skill, 0, len(page.Items))
	for _, skill := range page.Items {
		items = append(items, toSkillResponse(skill))
	}

	response := SkillList{Items: items}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor(
			filter,
			page.NextCursor.CreatedAt.UTC().Format(time.RFC3339Nano),
			page.NextCursor.ID,
		)
	}
	writeJSON(w, http.StatusOK, response)
}

// listSkillCategories возвращает страницу категорий навыков.
func (h *Handler) listSkillCategories(w http.ResponseWriter, r *http.Request) {
	params, filter, problem := h.parseSkillCategoryParams(r)
	if problem != nil {
		writeProblem(w, r, problem)
		return
	}

	page, err := h.service.ListSkillCategories(r.Context(), params)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	items := make([]SkillCategory, 0, len(page.Items))
	for _, category := range page.Items {
		items = append(items, toSkillCategoryResponse(category))
	}

	response := SkillCategoryList{Items: items}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor(filter, page.NextCursor.Key, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

// listFactTypes возвращает страницу типов фактов.
func (h *Handler) listFactTypes(w http.ResponseWriter, r *http.Request) {
	params, filter, problem := h.parseFactTypeParams(r)
	if problem != nil {
		writeProblem(w, r, problem)
		return
	}

	page, err := h.service.ListFactTypes(r.Context(), params)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	items := make([]FactType, 0, len(page.Items))
	for _, factType := range page.Items {
		items = append(items, toFactTypeResponse(factType))
	}

	response := FactTypeList{Items: items}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor(filter, page.NextCursor.Key, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *Handler) parseSkillsParams(r *http.Request) (model.ListSkillsParams, string, *problemError) {
	query := r.URL.Query()

	limit, problem := parseListLimit(query.Get("limit"))
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}
	search, problem := parseSearch(query.Get("search"))
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}
	active, activeMode, problem := parseActiveFilter(query.Get("active"))
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}
	scope, problem := parseScopeFilter(query.Get("scope"))
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}
	categoryID, problem := parseCategoryFilter(query.Get("category"))
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}

	filter := filterFingerprint(
		"skills",
		uuidString(categoryID),
		string(scope),
		activeMode,
		strings.ToLower(search),
	)

	after, problem := parseSkillsCursor(query.Get("cursor"), filter)
	if problem != nil {
		return model.ListSkillsParams{}, "", problem
	}

	return model.ListSkillsParams{
		Filter: model.SkillListFilter{
			CategoryID: categoryID,
			Scope:      scope,
			Active:     active,
			Search:     search,
		},
		Limit: limit,
		After: after,
	}, filter, nil
}

func (h *Handler) parseSkillCategoryParams(r *http.Request) (model.ListSkillCategoriesParams, string, *problemError) {
	query := r.URL.Query()

	limit, problem := parseListLimit(query.Get("limit"))
	if problem != nil {
		return model.ListSkillCategoriesParams{}, "", problem
	}
	search, problem := parseSearch(query.Get("search"))
	if problem != nil {
		return model.ListSkillCategoriesParams{}, "", problem
	}

	filter := filterFingerprint("skill-categories", strings.ToLower(search))

	after, problem := parseSkillCategoryCursor(query.Get("cursor"), filter)
	if problem != nil {
		return model.ListSkillCategoriesParams{}, "", problem
	}

	return model.ListSkillCategoriesParams{
		Filter: model.SkillCategoryListFilter{Search: search},
		Limit:  limit,
		After:  after,
	}, filter, nil
}

func (h *Handler) parseFactTypeParams(r *http.Request) (model.ListFactTypesParams, string, *problemError) {
	query := r.URL.Query()

	limit, problem := parseListLimit(query.Get("limit"))
	if problem != nil {
		return model.ListFactTypesParams{}, "", problem
	}
	search, problem := parseSearch(query.Get("search"))
	if problem != nil {
		return model.ListFactTypesParams{}, "", problem
	}

	filter := filterFingerprint("fact-types", strings.ToLower(search))

	after, problem := parseFactTypeCursor(query.Get("cursor"), filter)
	if problem != nil {
		return model.ListFactTypesParams{}, "", problem
	}

	return model.ListFactTypesParams{
		Filter: model.FactTypeListFilter{Search: search},
		Limit:  limit,
		After:  after,
	}, filter, nil
}

// parseListLimit применяет правила api-conventions.md: 50 по умолчанию,
// значения больше 200 урезаются, значения меньше 1 отклоняются.
func parseListLimit(raw string) (int, *problemError) {
	if raw == "" {
		return model.DefaultListLimit, nil
	}

	limit, err := strconv.Atoi(raw)
	if err != nil {
		return 0, invalidQueryParameter("limit", "limit must be an integer")
	}
	if limit < 1 {
		return 0, validationError(
			"limit", "invalid_value",
			fmt.Sprintf("limit must be between 1 and %d", model.MaxListLimit),
		)
	}
	if limit > model.MaxListLimit {
		return model.MaxListLimit, nil
	}
	return limit, nil
}

// parseSearch обрезает пробелы и ограничивает длину поисковой строки.
func parseSearch(raw string) (string, *problemError) {
	search := strings.TrimSpace(raw)
	if utf8.RuneCountInString(search) > model.MaxSearchLength {
		return "", validationError(
			"search", "invalid_value",
			fmt.Sprintf("search must be at most %d characters", model.MaxSearchLength),
		)
	}
	return search, nil
}

// parseActiveFilter разбирает active: true (по умолчанию), false или any.
// Возвращает значение фильтра и канонический режим для отпечатка курсора.
func parseActiveFilter(raw string) (*bool, string, *problemError) {
	switch raw {
	case "", "true":
		return boolPointer(true), "true", nil
	case "false":
		return boolPointer(false), "false", nil
	case "any":
		return nil, "any", nil
	default:
		return nil, "", validationError(
			"active", "invalid_value",
			"active must be one of: true, false, any",
		)
	}
}

// parseScopeFilter проверяет scope и возвращает пустую область,
// если фильтр не задан.
func parseScopeFilter(raw string) (model.Scope, *problemError) {
	scope := model.Scope(raw)
	switch scope {
	case "":
		return "", nil
	case model.ScopeSystem, model.ScopeOrganization, model.ScopePersonal:
		return scope, nil
	default:
		return "", validationError(
			"scope", "invalid_value",
			"scope must be one of: system, organization, personal",
		)
	}
}

// parseCategoryFilter принимает UUID категории.
func parseCategoryFilter(raw string) (*uuid.UUID, *problemError) {
	if raw == "" {
		return nil, nil
	}

	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, invalidQueryParameter("category", "category must be a valid UUID")
	}
	if id == uuid.Nil {
		return nil, validationError("category", "invalid_value", "category must be a non-zero UUID")
	}
	return &id, nil
}

func parseSkillsCursor(raw, filter string) (*model.SkillCursor, *problemError) {
	if raw == "" {
		return nil, nil
	}

	cursor, err := decodeSkillCursor(raw, filter)
	if err != nil {
		return nil, invalidCursorError()
	}
	return cursor, nil
}

func parseSkillCategoryCursor(raw, filter string) (*model.SkillCategoryCursor, *problemError) {
	if raw == "" {
		return nil, nil
	}

	key, id, err := decodeCursor(raw, filter)
	if err != nil {
		return nil, invalidCursorError()
	}
	return &model.SkillCategoryCursor{Key: key, ID: id}, nil
}

func parseFactTypeCursor(raw, filter string) (*model.FactTypeCursor, *problemError) {
	if raw == "" {
		return nil, nil
	}

	key, id, err := decodeCursor(raw, filter)
	if err != nil {
		return nil, invalidCursorError()
	}
	return &model.FactTypeCursor{Key: key, ID: id}, nil
}

// encodePageCursor кодирует курсор следующей страницы.
func encodePageCursor(filter, key string, id uuid.UUID) *string {
	cursor := encodeCursor(filter, key, id)
	return &cursor
}

func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, model.ErrInvalidArgument) {
		writeProblem(w, r, &problemError{
			status: http.StatusUnprocessableEntity,
			code:   "validation_failed",
			title:  "Request validation failed",
			detail: "invalid query parameters",
		})
		return
	}

	h.logError(r, err)
	writeProblem(w, r, &problemError{
		status: http.StatusInternalServerError,
		code:   "internal",
		title:  "Internal server error",
	})
}

func (h *Handler) logError(r *http.Request, err error) {
	if h.log == nil {
		return
	}
	h.log.ErrorContext(r.Context(), "api request failed",
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpmw.RequestIDFromContext(r.Context()),
	)
}

func uuidString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func boolPointer(value bool) *bool {
	return &value
}
