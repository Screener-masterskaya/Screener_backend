package model

import (
	"time"

	"github.com/google/uuid"
)

// Ограничения курсорных списков из docs/design/api-conventions.md.
const (
	// DefaultListLimit — размер страницы, если limit не передан.
	DefaultListLimit = 50
	// MaxListLimit — максимальный размер страницы; большее значение урезается.
	MaxListLimit = 200
	// MaxSearchLength — максимальная длина поисковой строки в символах.
	MaxSearchLength = 200
)

// SkillListFilter описывает фильтры списка навыков.
// Пустой Scope означает отсутствие фильтра по области; MVP-репозиторий
// в любом случае ограничивает выборку системными записями.
type SkillListFilter struct {
	CategoryID *uuid.UUID
	Scope      Scope
	Active     *bool
	Search     string
}

// SkillCursor — позиция в стабильной сортировке created_at DESC, id DESC.
type SkillCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// ListSkillsParams содержит фильтры и курсор одной страницы навыков.
type ListSkillsParams struct {
	Filter SkillListFilter
	Limit  int
	After  *SkillCursor
}

// SkillPage — страница навыков и позиция следующей страницы.
type SkillPage struct {
	Items      []Skill
	NextCursor *SkillCursor
}

// SkillCategoryListFilter описывает фильтры списка категорий.
type SkillCategoryListFilter struct {
	Search string
}

// SkillCategoryCursor — позиция в стабильной сортировке key ASC, id ASC.
type SkillCategoryCursor struct {
	Key string
	ID  uuid.UUID
}

// ListSkillCategoriesParams содержит фильтры и курсор одной страницы категорий.
type ListSkillCategoriesParams struct {
	Filter SkillCategoryListFilter
	Limit  int
	After  *SkillCategoryCursor
}

// SkillCategoryPage — страница категорий и позиция следующей страницы.
type SkillCategoryPage struct {
	Items      []SkillCategory
	NextCursor *SkillCategoryCursor
}

// FactTypeListFilter описывает фильтры списка типов фактов.
type FactTypeListFilter struct {
	Search string
}

// FactTypeCursor — позиция в стабильной сортировке key ASC, id ASC.
type FactTypeCursor struct {
	Key string
	ID  uuid.UUID
}

// ListFactTypesParams содержит фильтры и курсор одной страницы типов фактов.
type ListFactTypesParams struct {
	Filter FactTypeListFilter
	Limit  int
	After  *FactTypeCursor
}

// FactTypePage — страница типов фактов и позиция следующей страницы.
type FactTypePage struct {
	Items      []FactType
	NextCursor *FactTypeCursor
}
