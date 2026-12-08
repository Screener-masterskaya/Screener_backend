package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
)

// CreateEvidenceSignal создаёт сигнал только для существующего активного навыка
func (s *Service) CreateEvidenceSignal(ctx context.Context, params model.CreateEvidenceSignalParams) (model.EvidenceSignal, error) {
	if err := validateNonZeroUUID("skill_id", params.SkillID); err != nil {
		return model.EvidenceSignal{}, err
	}
	if err := validateNonBlankString("description", params.Description); err != nil {
		return model.EvidenceSignal{}, err
	}
	skill, err := s.GetSkillByID(ctx, params.SkillID)
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("create evidence signal: %w", err)
	}
	if !skill.Active {
		return model.EvidenceSignal{}, fmt.Errorf("create evidence signal: %w", model.ErrSkillInactive)
	}
	signal, err := s.repository.CreateEvidenceSignal(ctx, params)
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("create evidence signal: %w", err)
	}
	return signal, nil
}

// ListEvidenceSignalsBySkillID возвращает сигналы существующего навыка независимо от активности
func (s *Service) ListEvidenceSignalsBySkillID(ctx context.Context, skillID uuid.UUID) ([]model.EvidenceSignal, error) {
	if _, err := s.GetSkillByID(ctx, skillID); err != nil {
		return nil, fmt.Errorf("list evidence signals by skill id: %w", err)
	}
	signals, err := s.repository.ListEvidenceSignalsBySkillID(ctx, skillID)
	if err != nil {
		return nil, fmt.Errorf("list evidence signals by skill id: %w", err)
	}
	if signals == nil {
		signals = []model.EvidenceSignal{}
	}
	return signals, nil
}

// GetEvidenceSignalByID возвращает существующий сигнал независимо от активности навыка
func (s *Service) GetEvidenceSignalByID(ctx context.Context, id uuid.UUID) (model.EvidenceSignal, error) {
	if err := validateNonZeroUUID("id", id); err != nil {
		return model.EvidenceSignal{}, err
	}
	signal, err := s.repository.GetEvidenceSignalByID(ctx, id)
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("get evidence signal by id: %w", err)
	}
	return signal, nil
}
