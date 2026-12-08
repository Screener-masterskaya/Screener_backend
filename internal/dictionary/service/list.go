package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// ListSkills возвращает страницу системных навыков с фильтрами.
func (s *Service) ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
	if err := validateListLimit(params.Limit); err != nil {
		return model.SkillPage{}, err
	}
	if params.Filter.Scope != "" && !validScope(params.Filter.Scope) {
		return model.SkillPage{}, fmt.Errorf("%w: unknown scope", model.ErrInvalidArgument)
	}
	if params.Filter.CategoryID != nil && *params.Filter.CategoryID == uuid.Nil {
		return model.SkillPage{}, fmt.Errorf("%w: category_id must be a non-zero UUID", model.ErrInvalidArgument)
	}
	if params.After != nil && (params.After.ID == uuid.Nil || params.After.CreatedAt.IsZero()) {
		return model.SkillPage{}, fmt.Errorf("%w: invalid skill cursor", model.ErrInvalidArgument)
	}
	search, err := normalizeSearch(params.Filter.Search)
	if err != nil {
		return model.SkillPage{}, err
	}
	params.Filter.Search = search

	page, err := s.repository.ListSkills(ctx, params)
	if err != nil {
		return model.SkillPage{}, fmt.Errorf("list skills: %w", err)
	}
	if page.Items == nil {
		page.Items = []model.Skill{}
	}
	return page, nil
}

// ListSkillCategories возвращает страницу категорий навыков.
func (s *Service) ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	if err := validateListLimit(params.Limit); err != nil {
		return model.SkillCategoryPage{}, err
	}
	if params.After != nil && (params.After.Key == "" || params.After.ID == uuid.Nil) {
		return model.SkillCategoryPage{}, fmt.Errorf("%w: invalid skill category cursor", model.ErrInvalidArgument)
	}
	search, err := normalizeSearch(params.Filter.Search)
	if err != nil {
		return model.SkillCategoryPage{}, err
	}
	params.Filter.Search = search

	page, err := s.repository.ListSkillCategories(ctx, params)
	if err != nil {
		return model.SkillCategoryPage{}, fmt.Errorf("list skill categories: %w", err)
	}
	if page.Items == nil {
		page.Items = []model.SkillCategory{}
	}
	return page, nil
}

// ListFactTypes возвращает страницу типов фактов.
func (s *Service) ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error) {
	if err := validateListLimit(params.Limit); err != nil {
		return model.FactTypePage{}, err
	}
	if params.After != nil && (params.After.Key == "" || params.After.ID == uuid.Nil) {
		return model.FactTypePage{}, fmt.Errorf("%w: invalid fact type cursor", model.ErrInvalidArgument)
	}
	search, err := normalizeSearch(params.Filter.Search)
	if err != nil {
		return model.FactTypePage{}, err
	}
	params.Filter.Search = search

	page, err := s.repository.ListFactTypes(ctx, params)
	if err != nil {
		return model.FactTypePage{}, fmt.Errorf("list fact types: %w", err)
	}
	if page.Items == nil {
		page.Items = []model.FactType{}
	}
	return page, nil
}

func validateListLimit(limit int) error {
	if limit < 1 || limit > model.MaxListLimit {
		return fmt.Errorf("%w: limit must be between 1 and %d", model.ErrInvalidArgument, model.MaxListLimit)
	}
	return nil
}

func normalizeSearch(search string) (string, error) {
	search = strings.TrimSpace(search)
	if utf8.RuneCountInString(search) > model.MaxSearchLength {
		return "", fmt.Errorf("%w: search must be at most %d characters", model.ErrInvalidArgument, model.MaxSearchLength)
	}
	return search, nil
}

func validScope(scope model.Scope) bool {
	switch scope {
	case model.ScopeSystem, model.ScopeOrganization, model.ScopePersonal:
		return true
	default:
		return false
	}
}
