package api

import (
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// Этот файл — граница между доменной моделью и HTTP-представлением.
//
// Домен (internal/dictionary/model) не знает о JSON-тегах и nullable-полях,
// а api/openapi.yaml описывает контракт. Явный маппинг не даёт этим слоям
// протечь друг в друга: изменение JSON-поля не трогает бизнес-модель,
// а изменение модели не ломает контракт незаметно.

func toSkillResponse(skill model.Skill) Skill {
	return Skill{
		ID:          skill.ID,
		Key:         skill.Key,
		Name:        skill.Name,
		Description: nullableString(skill.Description),
		CategoryID:  skill.CategoryID,
		Scope:       SkillScope(skill.Scope),
		// Копируем указатели, чтобы HTTP-ответ не ссылался на память доменной модели.
		OwnerUserID:         copyUUIDPointer(skill.OwnerUserID),
		OwnerOrganizationID: copyUUIDPointer(skill.OwnerOrganizationID),
		Active:              skill.Active,
		// В API все времена — UTC, как требует api-conventions.md.
		CreatedAt: skill.CreatedAt.UTC(),
		UpdatedAt: skill.UpdatedAt.UTC(),
	}
}

func toSkillCategoryResponse(category model.SkillCategory) SkillCategory {
	return SkillCategory{
		ID:   category.ID,
		Key:  category.Key,
		Name: category.Name,
	}
}

func toFactTypeResponse(factType model.FactType) FactType {
	return FactType{
		ID:   factType.ID,
		Key:  factType.Key,
		Name: factType.Name,
	}
}

// nullableString возвращает nil для пустой строки: по соглашениям API
// отсутствующее значение передаётся как null, а не как "".
func nullableString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// copyUUIDPointer копирует UUID, чтобы не делить указатель с доменной моделью.
func copyUUIDPointer(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	value := *id
	return &value
}
