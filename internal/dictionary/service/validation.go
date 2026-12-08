package service

import (
	"fmt"
	"regexp"
	"strings"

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
	if err := validateNonBlankString("name", params.Name); err != nil {
		return err
	}
	if err := validateNonZeroUUID("category_id", params.CategoryID); err != nil {
		return err
	}
	return validateSkillOwners(params.Scope, params.OwnerUserID, params.OwnerOrganizationID)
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

// validateSkillOwners проверяет два поля владельца при создании навыка
func validateSkillOwners(scope model.Scope, ownerUserID, ownerOrganizationID *uuid.UUID) error {
	switch scope {
	case model.ScopeSystem:
		if ownerUserID != nil || ownerOrganizationID != nil {
			return fmt.Errorf("%w: owner_user_id and owner_organization_id must be absent for system scope", model.ErrInvalidArgument)
		}
	case model.ScopePersonal:
		if ownerUserID == nil || ownerOrganizationID != nil {
			return fmt.Errorf("%w: personal scope requires only owner_user_id", model.ErrInvalidArgument)
		}
		return validateNonZeroUUID("owner_user_id", *ownerUserID)
	case model.ScopeOrganization:
		if ownerOrganizationID == nil || ownerUserID != nil {
			return fmt.Errorf("%w: organization scope requires only owner_organization_id", model.ErrInvalidArgument)
		}
		return validateNonZeroUUID("owner_organization_id", *ownerOrganizationID)
	default:
		return fmt.Errorf("%w: unknown scope", model.ErrInvalidArgument)
	}
	return nil
}

// validateScopeAndOwner проверяет область и логического владельца при поиске по ключу
func validateScopeAndOwner(scope model.Scope, ownerID *uuid.UUID) error {
	switch scope {
	case model.ScopeSystem:
		if ownerID != nil {
			return fmt.Errorf("%w: owner_id must be absent for system scope", model.ErrInvalidArgument)
		}
	case model.ScopeOrganization, model.ScopePersonal:
		if ownerID == nil {
			return fmt.Errorf("%w: owner_id is required for %s scope", model.ErrInvalidArgument, scope)
		}
		return validateNonZeroUUID("owner_id", *ownerID)
	default:
		return fmt.Errorf("%w: unknown scope", model.ErrInvalidArgument)
	}
	return nil
}
