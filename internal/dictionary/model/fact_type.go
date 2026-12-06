package model

import "github.com/google/uuid"

type FactType struct {
	ID   uuid.UUID
	Key  string
	Name string
}

// CreateFactTypeParams содержит поля для создания типа факта
type CreateFactTypeParams struct {
	Key  string
	Name string
}
