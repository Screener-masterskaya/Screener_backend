package model

import (
	"time"

	"github.com/google/uuid"
)

// Skill описывает навык, существующий независимо от матрицы компетенций
type Skill struct {
	ID                  uuid.UUID
	Key                 string
	Name                string
	Description         string
	CategoryID          uuid.UUID
	Scope               Scope
	OwnerUserID         *uuid.UUID
	OwnerOrganizationID *uuid.UUID
	Active              bool
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// CreateSkillParams содержит поля для создания навыка
// Active передаётся вызывающим кодом, значение false означает создание неактивного навыка
type CreateSkillParams struct {
	Key         string
	Name        string
	Description string
	CategoryID  uuid.UUID
	Scope       Scope
	OwnerID     *uuid.UUID // Scope определяет тип владельца
	Active      bool
}

// UpdateSkillParams содержит полный набор редактируемых полей навыка
// Пустое Description очищает описание, Name и CategoryID обязательны
// Ключ, область, владелец и активность этой операцией не изменяются
type UpdateSkillParams struct {
	Name        string
	Description string
	CategoryID  uuid.UUID
}

// PatchSkillParams содержит только поля, которые нужно изменить
// nil сохраняет прежнее значение, пустая строка очищает описание
type PatchSkillParams struct {
	Name        *string
	Description *string
	CategoryID  *uuid.UUID
	Active      *bool
}
