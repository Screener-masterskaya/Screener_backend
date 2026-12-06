package model

import "github.com/google/uuid"

// SkillCategory объединяет навыки по предметной области
// Key содержит постоянный текстовый ключ, который задаётся только при создании
type SkillCategory struct {
	ID   uuid.UUID
	Key  string
	Name string
}

// CreateSkillCategoryParams содержит поля для создания категории
type CreateSkillCategoryParams struct {
	Key  string
	Name string
}
