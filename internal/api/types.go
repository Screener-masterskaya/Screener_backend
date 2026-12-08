package api

import (
	"time"

	"github.com/google/uuid"
)

// SkillScope — область принадлежности навыка в ответе API.
// Значения совпадают с enum SkillScope в api/openapi.yaml.
type SkillScope string

const (
	SkillScopeSystem       SkillScope = "system"
	SkillScopeOrganization SkillScope = "organization"
	SkillScopePersonal     SkillScope = "personal"
)

// Skill — HTTP-представление навыка.
// Структура повторяет components.schemas.Skill в api/openapi.yaml.
type Skill struct {
	ID                  uuid.UUID  `json:"id"`
	Key                 string     `json:"key"`
	Name                string     `json:"name"`
	Description         *string    `json:"description"`
	CategoryID          uuid.UUID  `json:"category_id"`
	Scope               SkillScope `json:"scope"`
	OwnerUserID         *uuid.UUID `json:"owner_user_id"`
	OwnerOrganizationID *uuid.UUID `json:"owner_organization_id"`
	Active              bool       `json:"active"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// SkillList — страница навыков.
type SkillList struct {
	Items      []Skill `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// SkillCategory — HTTP-представление категории навыков.
type SkillCategory struct {
	ID   uuid.UUID `json:"id"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
}

// SkillCategoryList — страница категорий навыков.
type SkillCategoryList struct {
	Items      []SkillCategory `json:"items"`
	NextCursor *string         `json:"next_cursor"`
}

// FactType — HTTP-представление типа факта.
type FactType struct {
	ID   uuid.UUID `json:"id"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
}

// FactTypeList — страница типов фактов.
type FactTypeList struct {
	Items      []FactType `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

// FieldError описывает ошибку одного поля запроса.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Problem — RFC 9457 Problem Details с расширениями API.
type Problem struct {
	Type      string       `json:"type"`
	Title     string       `json:"title"`
	Status    int          `json:"status"`
	Detail    *string      `json:"detail"`
	Instance  *string      `json:"instance"`
	Code      string       `json:"code"`
	RequestID string       `json:"request_id"`
	Errors    []FieldError `json:"errors,omitempty"`
}
