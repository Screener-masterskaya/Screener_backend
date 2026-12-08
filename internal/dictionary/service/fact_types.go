package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// CreateFactType проверяет параметры и создаёт системный тип факта
func (s *Service) CreateFactType(ctx context.Context, params model.CreateFactTypeParams) (model.FactType, error) {
	if err := validateDictionaryKey(params.Key); err != nil {
		return model.FactType{}, err
	}
	if err := validateNonBlankString("name", params.Name); err != nil {
		return model.FactType{}, err
	}
	factType, err := s.repository.CreateFactType(ctx, params)
	if err != nil {
		return model.FactType{}, fmt.Errorf("create fact type: %w", err)
	}
	return factType, nil
}

// GetFactTypeByID возвращает тип факта по ID
func (s *Service) GetFactTypeByID(ctx context.Context, id uuid.UUID) (model.FactType, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.FactType{}, err
	}
	factType, err := s.repository.GetFactTypeByID(ctx, id)
	if err != nil {
		return model.FactType{}, fmt.Errorf("get fact type by id: %w", err)
	}
	return factType, nil
}

// GetFactTypeByKey ищет точный ключ типа факта
func (s *Service) GetFactTypeByKey(ctx context.Context, key string) (model.FactType, error) {
	if err := validateDictionaryKey(key); err != nil {
		return model.FactType{}, err
	}
	factType, err := s.repository.GetFactTypeByKey(ctx, key)
	if err != nil {
		return model.FactType{}, fmt.Errorf("get fact type by key: %w", err)
	}
	return factType, nil
}
