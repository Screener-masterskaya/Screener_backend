package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const evidenceSignalColumns = `id, skill_id, description`

// CreateEvidenceSignal сохраняет сигнал активного навыка под блокировкой строки навыка
func (r *Repository) CreateEvidenceSignal(ctx context.Context, params model.CreateEvidenceSignalParams) (model.EvidenceSignal, error) {
	const lockSkill = `SELECT active FROM skills WHERE id = $1 FOR SHARE`
	const query = `
		INSERT INTO evidence_signals (skill_id, description)
		VALUES ($1, $2)
		RETURNING id, skill_id, description`
	var signal model.EvidenceSignal
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var active bool
		err := tx.QueryRow(ctx, lockSkill, params.SkillID).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrSkillNotFound
		}
		if err != nil {
			return err
		}
		if !active {
			return model.ErrSkillInactive
		}
		return tx.QueryRow(ctx, query, params.SkillID, params.Description).
			Scan(&signal.ID, &signal.SkillID, &signal.Description)
	})
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("create evidence signal: %w", mapDatabaseError(err))
	}
	return signal, nil
}

// GetEvidenceSignalByID возвращает сигнал независимо от активности навыка
func (r *Repository) GetEvidenceSignalByID(ctx context.Context, id uuid.UUID) (model.EvidenceSignal, error) {
	const query = `SELECT ` + evidenceSignalColumns + ` FROM evidence_signals WHERE id = $1`
	rows, err := r.pool.Query(ctx, query, id)
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("get evidence signal by ID: %w", mapDatabaseError(err))
	}
	signal, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[model.EvidenceSignal])
	if errors.Is(err, pgx.ErrNoRows) {
		return model.EvidenceSignal{}, model.ErrEvidenceSignalNotFound
	}
	if err != nil {
		return model.EvidenceSignal{}, fmt.Errorf("get evidence signal by ID: %w", mapDatabaseError(err))
	}
	return signal, nil
}

// ListEvidenceSignalsBySkillID возвращает сигналы навыка по возрастанию ID
func (r *Repository) ListEvidenceSignalsBySkillID(ctx context.Context, skillID uuid.UUID) ([]model.EvidenceSignal, error) {
	const query = `SELECT ` + evidenceSignalColumns + ` FROM evidence_signals WHERE skill_id = $1 ORDER BY id`
	rows, err := r.pool.Query(ctx, query, skillID)
	if err != nil {
		return nil, fmt.Errorf("list evidence signals by skill ID: %w", mapDatabaseError(err))
	}
	signals, err := pgx.CollectRows(rows, pgx.RowToStructByName[model.EvidenceSignal])
	if err != nil {
		return nil, fmt.Errorf("list evidence signals by skill ID: %w", mapDatabaseError(err))
	}
	return signals, nil
}
