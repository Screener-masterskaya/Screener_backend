package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// CreateSkill создаёт навык только в существующей категории
func (s *Service) CreateSkill(ctx context.Context, params model.CreateSkillParams) (model.Skill, error) {
	if err := validateCreateSkill(params); err != nil {
		return model.Skill{}, err
	}
	if _, err := s.GetSkillCategoryByID(ctx, params.CategoryID); err != nil {
		return model.Skill{}, fmt.Errorf("create skill: %w", err)
	}
	skill, err := s.repository.CreateSkill(ctx, params)
	if err != nil {
		return model.Skill{}, fmt.Errorf("create skill: %w", err)
	}
	return skill, nil
}

// GetSkillByID возвращает существующий навык независимо от активности
func (s *Service) GetSkillByID(ctx context.Context, id uuid.UUID) (model.Skill, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.Skill{}, err
	}
	skill, err := s.repository.GetSkillByID(ctx, id)
	if err != nil {
		return model.Skill{}, fmt.Errorf("get skill by id: %w", err)
	}
	return skill, nil
}

// GetSkillByKey ищет точное сочетание ключа, области и владельца независимо от активности
// Scope определяет, обозначает ownerID пользователя или организацию
func (s *Service) GetSkillByKey(ctx context.Context, key string, scope model.Scope, ownerID *uuid.UUID) (model.Skill, error) {
	if err := validateDictionaryKey(key); err != nil {
		return model.Skill{}, err
	}
	if err := validateScopeAndOwner(scope, ownerID); err != nil {
		return model.Skill{}, err
	}
	skill, err := s.repository.GetSkillByKey(ctx, key, scope, ownerID)
	if err != nil {
		return model.Skill{}, fmt.Errorf("get skill by key: %w", err)
	}
	return skill, nil
}

// UpdateSkill заменяет название, описание и категорию активного или неактивного навыка
func (s *Service) UpdateSkill(ctx context.Context, id uuid.UUID, params model.UpdateSkillParams) (model.Skill, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.Skill{}, err
	}
	if err := validateDictionaryName(params.Name); err != nil {
		return model.Skill{}, err
	}
	if err := validateDictionaryText("description", params.Description); err != nil {
		return model.Skill{}, err
	}
	if err := validateNonZeroUUID("category_id", params.CategoryID); err != nil {
		return model.Skill{}, err
	}
	if _, err := s.GetSkillCategoryByID(ctx, params.CategoryID); err != nil {
		return model.Skill{}, fmt.Errorf("update skill: %w", err)
	}
	skill, err := s.repository.UpdateSkill(ctx, id, params)
	if err != nil {
		return model.Skill{}, fmt.Errorf("update skill: %w", err)
	}
	return skill, nil
}

// PatchSkill изменяет только переданные поля, включая состояние активности.
func (s *Service) PatchSkill(ctx context.Context, id uuid.UUID, params model.PatchSkillParams) (model.Skill, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.Skill{}, err
	}
	if params.Name != nil {
		if err := validateDictionaryName(*params.Name); err != nil {
			return model.Skill{}, err
		}
	}
	if params.Description != nil {
		if err := validateDictionaryText("description", *params.Description); err != nil {
			return model.Skill{}, err
		}
	}
	if params.CategoryID != nil {
		if _, err := s.GetSkillCategoryByID(ctx, *params.CategoryID); err != nil {
			return model.Skill{}, fmt.Errorf("patch skill: %w", err)
		}
	}
	skill, err := s.repository.PatchSkill(ctx, id, params)
	if err != nil {
		return model.Skill{}, fmt.Errorf("patch skill: %w", err)
	}
	return skill, nil
}

// DeactivateSkill отключает навык без изменения связанных сигналов
func (s *Service) DeactivateSkill(ctx context.Context, id uuid.UUID) error {
	if err := validateNonZeroUUID("id", id); err != nil {
		return err
	}
	if err := s.repository.DeactivateSkill(ctx, id); err != nil {
		return fmt.Errorf("deactivate skill: %w", err)
	}
	return nil
}
