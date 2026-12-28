// Package api implements the public /api/v1 HTTP API.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

// DictionaryService описывает операции словарей, необходимые HTTP-слою.
type DictionaryService interface {
	ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error)
	ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error)
	ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error)
	CreateSkill(ctx context.Context, params model.CreateSkillParams) (model.Skill, error)
	PatchSkill(ctx context.Context, id uuid.UUID, params model.PatchSkillParams) (model.Skill, error)
	CreateSkillCategory(ctx context.Context, params model.CreateSkillCategoryParams) (model.SkillCategory, error)
	UpdateSkillCategory(ctx context.Context, id uuid.UUID, name string) (model.SkillCategory, error)
}

// Handler serves the generated API endpoints.
type Handler struct {
	ReadCard     manager.ReadCard
	CardSession  func(http.Handler) http.Handler
	service      DictionaryService
	matrixReader catalog.Reader
	log          *slog.Logger
}

// Handler реализует сгенерированный StrictServerInterface.
// Строка ниже превращает несовпадение сигнатур в ошибку компиляции.
var _ gen.StrictServerInterface = (*Handler)(nil)

// New creates a handler for the supplied API dependencies. The logger is optional.
func New(service DictionaryService, matrixReader catalog.Reader, log *slog.Logger) *Handler {
	return &Handler{service: service, matrixReader: matrixReader, log: log}
}

// Register mounts the generated /api/v1 routes.
func (h *Handler) Register(r chi.Router, writeSchemas DictionaryWriteSchemas, dictionaryWriteToken string) {
	strict := gen.NewStrictHandlerWithOptions(h, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  h.handleRequestError,
		ResponseErrorHandlerFunc: h.handleResponseError,
	})

	r.Group(func(r chi.Router) {
		r.Use(jsonCharset, h.checkRoute, requireDictionaryWriteToken(writeSchemas, dictionaryWriteToken))
		options := gen.ChiServerOptions{
			BaseRouter:       r,
			ErrorHandlerFunc: h.handleRequestError,
			Middlewares:      []gen.MiddlewareFunc{validateDictionaryWrite(writeSchemas)},
		}
		gen.HandlerWithOptions(strict, options)
	})
}

// ListSkills возвращает страницу системных навыков.
func (h *Handler) ListSkills(ctx context.Context, request gen.ListSkillsRequestObject) (gen.ListSkillsResponseObject, error) {
	params, filter, err := h.skillListParams(request.Params)
	if err != nil {
		return nil, err
	}

	page, err := h.service.ListSkills(ctx, params)
	if err != nil {
		return nil, err
	}

	items := make([]gen.Skill, 0, len(page.Items))
	for _, skill := range page.Items {
		items = append(items, toAPISkill(skill))
	}

	var nextCursor *string
	if page.NextCursor != nil {
		cursor := encodeCursor(filter,
			page.NextCursor.CreatedAt.UTC().Format(time.RFC3339Nano),
			page.NextCursor.ID,
		)
		nextCursor = &cursor
	}

	return gen.ListSkills200JSONResponse{Items: items, NextCursor: nextCursor}, nil
}

// ListSkillCategories возвращает страницу категорий навыков.
func (h *Handler) ListSkillCategories(ctx context.Context, request gen.ListSkillCategoriesRequestObject) (gen.ListSkillCategoriesResponseObject, error) {
	params, filter, err := h.skillCategoryListParams(request.Params)
	if err != nil {
		return nil, err
	}

	page, err := h.service.ListSkillCategories(ctx, params)
	if err != nil {
		return nil, err
	}

	items := make([]gen.SkillCategory, 0, len(page.Items))
	for _, category := range page.Items {
		items = append(items, toAPISkillCategory(category))
	}

	var nextCursor *string
	if page.NextCursor != nil {
		cursor := encodeCursor(filter, page.NextCursor.Key, page.NextCursor.ID)
		nextCursor = &cursor
	}

	return gen.ListSkillCategories200JSONResponse{Items: items, NextCursor: nextCursor}, nil
}

// ListFactTypes возвращает страницу типов фактов.
func (h *Handler) ListFactTypes(ctx context.Context, request gen.ListFactTypesRequestObject) (gen.ListFactTypesResponseObject, error) {
	params, filter, err := h.factTypeListParams(request.Params)
	if err != nil {
		return nil, err
	}

	page, err := h.service.ListFactTypes(ctx, params)
	if err != nil {
		return nil, err
	}

	items := make([]gen.FactType, 0, len(page.Items))
	for _, factType := range page.Items {
		items = append(items, toAPIFactType(factType))
	}

	var nextCursor *string
	if page.NextCursor != nil {
		cursor := encodeCursor(filter, page.NextCursor.Key, page.NextCursor.ID)
		nextCursor = &cursor
	}

	return gen.ListFactTypes200JSONResponse{Items: items, NextCursor: nextCursor}, nil
}

func (h *Handler) skillListParams(p gen.ListSkillsParams) (model.ListSkillsParams, string, error) {
	limit, err := listLimit(p.Limit)
	if err != nil {
		return model.ListSkillsParams{}, "", err
	}

	search, err := parseSearch(p.Search)
	if err != nil {
		return model.ListSkillsParams{}, "", err
	}

	activeMode := "true"
	active := boolPointer(true)
	if p.Active != nil {
		switch *p.Active {
		case gen.ListSkillsParamsActiveTrue:
			active = boolPointer(true)
			activeMode = "true"
		case gen.ListSkillsParamsActiveFalse:
			active = boolPointer(false)
			activeMode = "false"
		case gen.ListSkillsParamsActiveAny:
			active = nil
			activeMode = "any"
		default:
			return model.ListSkillsParams{}, "", validationError(
				"active", "invalid_value",
				"active must be one of: true, false, any",
			)
		}
	}

	var scope model.Scope
	if p.Scope != nil {
		scope = model.Scope(*p.Scope)
		switch scope {
		case model.ScopeSystem, model.ScopeOrganization, model.ScopePersonal:
		default:
			return model.ListSkillsParams{}, "", validationError(
				"scope", "invalid_value",
				"scope must be one of: system, organization, personal",
			)
		}
	}

	var categoryID *uuid.UUID
	if p.Category != nil {
		id := *p.Category
		if id == uuid.Nil {
			return model.ListSkillsParams{}, "", validationError(
				"category", "invalid_value",
				"category must be a non-zero UUID",
			)
		}
		categoryID = &id
	}

	filter := filterFingerprint(
		"skills",
		uuidString(categoryID),
		string(scope),
		activeMode,
		strings.ToLower(search),
	)

	var after *model.SkillCursor
	if p.Cursor != nil && *p.Cursor != "" {
		after, err = decodeSkillCursor(*p.Cursor, filter)
		if err != nil {
			return model.ListSkillsParams{}, "", invalidCursorError()
		}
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

func (h *Handler) skillCategoryListParams(p gen.ListSkillCategoriesParams) (model.ListSkillCategoriesParams, string, error) {
	limit, err := listLimit(p.Limit)
	if err != nil {
		return model.ListSkillCategoriesParams{}, "", err
	}

	search, err := parseSearch(p.Search)
	if err != nil {
		return model.ListSkillCategoriesParams{}, "", err
	}

	filter := filterFingerprint("skill-categories", strings.ToLower(search))

	var after *model.SkillCategoryCursor
	if p.Cursor != nil && *p.Cursor != "" {
		key, id, err := decodeCursor(*p.Cursor, filter)
		if err != nil {
			return model.ListSkillCategoriesParams{}, "", invalidCursorError()
		}
		after = &model.SkillCategoryCursor{Key: key, ID: id}
	}

	return model.ListSkillCategoriesParams{
		Filter: model.SkillCategoryListFilter{Search: search},
		Limit:  limit,
		After:  after,
	}, filter, nil
}

func (h *Handler) factTypeListParams(p gen.ListFactTypesParams) (model.ListFactTypesParams, string, error) {
	limit, err := listLimit(p.Limit)
	if err != nil {
		return model.ListFactTypesParams{}, "", err
	}

	search, err := parseSearch(p.Search)
	if err != nil {
		return model.ListFactTypesParams{}, "", err
	}

	filter := filterFingerprint("fact-types", strings.ToLower(search))

	var after *model.FactTypeCursor
	if p.Cursor != nil && *p.Cursor != "" {
		key, id, err := decodeCursor(*p.Cursor, filter)
		if err != nil {
			return model.ListFactTypesParams{}, "", invalidCursorError()
		}
		after = &model.FactTypeCursor{Key: key, ID: id}
	}

	return model.ListFactTypesParams{
		Filter: model.FactTypeListFilter{Search: search},
		Limit:  limit,
		After:  after,
	}, filter, nil
}

// parseSearch нормализует поисковую строку и отсекает значения,
// которые PostgreSQL не сможет обработать: NUL-байт и невалидный UTF-8.
func parseSearch(search *gen.Search) (string, error) {
	value := ""
	if search != nil {
		value = strings.TrimSpace(string(*search))
	}
	if !utf8.ValidString(value) || strings.IndexByte(value, '\x00') >= 0 {
		return "", validationError(
			"search", "invalid_value",
			"search must be valid UTF-8 and must not contain NUL bytes",
		)
	}
	if utf8.RuneCountInString(value) > model.MaxSearchLength {
		return "", validationError(
			"search", "invalid_value",
			"search must be at most 200 characters",
		)
	}
	return value, nil
}

func listLimit(limit *gen.Limit) (int, error) {
	if limit == nil {
		return model.DefaultListLimit, nil
	}
	if *limit < 1 {
		return 0, validationError(
			"limit", "invalid_value",
			"limit must be between 1 and 200",
		)
	}
	if *limit > model.MaxListLimit {
		return model.MaxListLimit, nil
	}
	return *limit, nil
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
