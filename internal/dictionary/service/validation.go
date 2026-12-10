package service

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

var dictionaryKeyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// validateDictionaryKey проверяет постоянный ключ без изменения переданного значения
func validateDictionaryKey(key string) error {
	if !dictionaryKeyPattern.MatchString(key) {
		return fmt.Errorf("%w: key must be in kebab-case", model.ErrInvalidArgument)
	}
	return nil
}

func validateCreateSkill(params model.CreateSkillParams) error {
	if err := validateDictionaryKey(params.Key); err != nil {
		return err
	}
	if err := validateDictionaryName(params.Name); err != nil {
		return err
	}
	if err := validateDictionaryText("description", params.Description); err != nil {
		return err
	}
	if err := validateNonZeroUUID("category_id", params.CategoryID); err != nil {
		return err
	}
	return validateScopeAndOwner(params.Scope, params.OwnerID)
}

func validateDictionaryName(name string) error {
	if err := validateNonBlankString("name", name); err != nil {
		return err
	}
	return validateDictionaryText("name", name)
}

func validateDictionaryText(field, value string) error {
	if !utf8.ValidString(value) {
		return &model.ValidationError{Field: field, Code: "invalid_value", Message: "field must be valid UTF-8"}
	}
	if strings.IndexByte(value, 0) >= 0 {
		return &model.ValidationError{Field: field, Code: "invalid_value", Message: "field must not contain NUL bytes"}
	}
	return nil
}

// validateNonBlankString отклоняет пустую строку и строку только из пробельных символов
func validateNonBlankString(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: %s is required", model.ErrInvalidArgument, field)
	}
	return nil
}

// validateNonZeroUUID отклоняет UUID, состоящий только из нулей
func validateNonZeroUUID(field string, value uuid.UUID) error {
	if value == uuid.Nil {
		return fmt.Errorf("%w: %s must be a non-zero UUID", model.ErrInvalidArgument, field)
	}
	return nil
}

// validateScopeAndOwner проверяет область и владельца при создании и поиске по ключу.
func validateScopeAndOwner(scope model.Scope, ownerID *uuid.UUID) error {
	switch scope {
	case model.ScopeSystem:
		if ownerID != nil {
			return &model.ValidationError{Field: "owner_id", Code: "invalid_value", Message: "system scope must not have an owner"}
		}
	case model.ScopeOrganization, model.ScopePersonal:
		if ownerID == nil || *ownerID == uuid.Nil {
			return &model.ValidationError{Field: "owner_id", Code: "required", Message: "a non-zero owner ID is required for this scope"}
		}
	default:
		return &model.ValidationError{Field: "scope", Code: "invalid_value", Message: "scope must be one of: system, organization, personal"}
	}
	return nil
}
