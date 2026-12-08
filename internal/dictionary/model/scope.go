package model

// Scope определяет область принадлежности навыка
type Scope string

const (
	// ScopeSystem обозначает системный навык без владельца
	ScopeSystem Scope = "system"
	// ScopeOrganization обозначает навык организации
	ScopeOrganization Scope = "organization"
	// ScopePersonal обозначает личный навык пользователя
	ScopePersonal Scope = "personal"
)
