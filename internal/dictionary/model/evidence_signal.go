package model

import "github.com/google/uuid"

// EvidenceSignal описывает признак применения навыка для классификации фактов работы
// Связан с одним навыком через SkillID и не имеет отдельного владельца
type EvidenceSignal struct {
	ID          uuid.UUID
	SkillID     uuid.UUID
	Description string
}

// CreateEvidenceSignalParams содержит поля для создания сигнала навыка
type CreateEvidenceSignalParams struct {
	SkillID     uuid.UUID
	Description string
}
