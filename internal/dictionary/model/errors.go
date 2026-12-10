package model

import "errors"

// ValidationError описывает недопустимое значение конкретного поля
type ValidationError struct {
	Field   string
	Code    string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

func (e *ValidationError) Unwrap() error { return ErrInvalidArgument }

var (
	// ErrInvalidArgument — неверные параметры
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrSkillNotFound — навык не найден
	ErrSkillNotFound = errors.New("skill not found")

	// ErrSkillKeyAlreadyExists — ключ навыка занят в области владельца
	ErrSkillKeyAlreadyExists = errors.New("skill key already exists")

	// ErrSkillInactive — навык деактивирован
	ErrSkillInactive = errors.New("skill is inactive")

	// ErrSkillCategoryNotFound — категория не найдена
	ErrSkillCategoryNotFound = errors.New("skill category not found")

	// ErrSkillCategoryKeyAlreadyExists — ключ категории занят
	ErrSkillCategoryKeyAlreadyExists = errors.New("skill category key already exists")

	// ErrSkillCategoryNameAlreadyExists — название категории занято
	ErrSkillCategoryNameAlreadyExists = errors.New("skill category name already exists")

	// ErrFactTypeNotFound — тип факта не найден
	ErrFactTypeNotFound = errors.New("fact type not found")

	// ErrFactTypeKeyAlreadyExists — ключ типа факта занят
	ErrFactTypeKeyAlreadyExists = errors.New("fact type key already exists")

	// ErrEvidenceSignalNotFound — сигнал не найден
	ErrEvidenceSignalNotFound = errors.New("evidence signal not found")

	// ErrEvidenceSignalAlreadyExists — такой сигнал уже есть у навыка
	ErrEvidenceSignalAlreadyExists = errors.New("evidence signal already exists")
)
