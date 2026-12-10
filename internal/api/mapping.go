package api

import (
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

func toMatrixDetail(matrix catalog.MatrixDetail) gen.MatrixDetail {
	levels := make([]gen.MatrixLevel, 0, len(matrix.Levels))
	for _, level := range matrix.Levels {
		levels = append(levels, gen.MatrixLevel{Id: level.ID, Key: level.Key, Name: level.Name})
	}
	groups := make([]gen.CompetencyGroup, 0, len(matrix.Groups))
	for _, group := range matrix.Groups {
		groups = append(groups, gen.CompetencyGroup{Id: group.ID, Name: group.Name})
	}
	return gen.MatrixDetail{
		Id: matrix.ID, Name: matrix.Name, Description: matrix.Description,
		MatrixVersionId: matrix.MatrixVersionID, Levels: levels, Groups: groups,
		RequirementsCount: matrix.RequirementsCount,
	}
}

// Этот файл — граница между доменной моделью и HTTP-представлением.
//
// Домен (internal/dictionary/model) не знает о JSON-тегах и nullable-полях,
// а api/openapi.yaml описывает контракт. Явный маппинг не даёт этим слоям
// протечь друг в друга: изменение JSON-поля не трогает бизнес-модель,
// а изменение модели не ломает контракт незаметно.
//
// Типы gen.* сгенерированы из api/openapi.yaml, поэтому именно они,
// а не доменные структуры, сериализуются в ответ.

func toAPISkill(skill model.Skill) gen.Skill {
	return gen.Skill{
		Id:          skill.ID,
		Key:         skill.Key,
		Name:        skill.Name,
		Description: nullableString(skill.Description),
		CategoryId:  skill.CategoryID,
		Scope:       gen.SkillScope(skill.Scope),
		// Копируем указатели, чтобы HTTP-ответ не ссылался на память доменной модели.
		OwnerUserId:         copyUUIDPointer(skill.OwnerUserID),
		OwnerOrganizationId: copyUUIDPointer(skill.OwnerOrganizationID),
		Active:              skill.Active,
		// В API все времена — UTC, как требует api-conventions.md.
		CreatedAt: skill.CreatedAt.UTC(),
		UpdatedAt: skill.UpdatedAt.UTC(),
	}
}

func toAPISkillCategory(category model.SkillCategory) gen.SkillCategory {
	return gen.SkillCategory{
		Id:   category.ID,
		Key:  category.Key,
		Name: category.Name,
	}
}

func toAPIFactType(factType model.FactType) gen.FactType {
	return gen.FactType{
		Id:   factType.ID,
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
