package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// CreateSkillCategory проверяет параметры и создаёт системную категорию
func (s *Service) CreateSkillCategory(ctx context.Context, params model.CreateSkillCategoryParams) (model.SkillCategory, error) {
	if err := validateDictionaryKey(params.Key); err != nil {
		return model.SkillCategory{}, err
	}
	if err := validateDictionaryName(params.Name); err != nil {
		return model.SkillCategory{}, err
	}
	category, err := s.repository.CreateSkillCategory(ctx, params)
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("create skill category: %w", err)
	}
	return category, nil
}

// GetSkillCategoryByID возвращает категорию по ID
func (s *Service) GetSkillCategoryByID(ctx context.Context, id uuid.UUID) (model.SkillCategory, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.SkillCategory{}, err
	}
	category, err := s.repository.GetSkillCategoryByID(ctx, id)
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("get skill category by id: %w", err)
	}
	return category, nil
}

// UpdateSkillCategory переименовывает категорию, сохраняя её ключ и ID
func (s *Service) UpdateSkillCategory(ctx context.Context, id uuid.UUID, name string) (model.SkillCategory, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.SkillCategory{}, err
	}
	if err := validateDictionaryName(name); err != nil {
		return model.SkillCategory{}, err
	}
	category, err := s.repository.UpdateSkillCategory(ctx, id, name)
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("update skill category: %w", err)
	}
	return category, nil
}
