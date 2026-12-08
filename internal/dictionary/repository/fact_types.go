package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const factTypeColumns = `id, key, name`

// CreateFactType сохраняет системный тип факта
func (r *Repository) CreateFactType(ctx context.Context, params model.CreateFactTypeParams) (model.FactType, error) {
	const query = `
		INSERT INTO fact_types (key, name)
		VALUES ($1, $2)
		RETURNING id, key, name`
	var factType model.FactType
	err := r.pool.QueryRow(ctx, query, params.Key, params.Name).Scan(&factType.ID, &factType.Key, &factType.Name)
	if err != nil {
		return model.FactType{}, fmt.Errorf("create fact type: %w", mapDatabaseError(err))
	}
	return factType, nil
}

// GetFactTypeByID возвращает тип факта по ID
func (r *Repository) GetFactTypeByID(ctx context.Context, id uuid.UUID) (model.FactType, error) {
	return r.queryFactType(ctx, `SELECT `+factTypeColumns+` FROM fact_types WHERE id = $1`, id)
}

// GetFactTypeByKey возвращает тип факта по точному ключу
func (r *Repository) GetFactTypeByKey(ctx context.Context, key string) (model.FactType, error) {
	return r.queryFactType(ctx, `SELECT `+factTypeColumns+` FROM fact_types WHERE key = $1`, key)
}

func (r *Repository) queryFactType(ctx context.Context, query string, args ...any) (model.FactType, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return model.FactType{}, fmt.Errorf("query fact type: %w", mapDatabaseError(err))
	}
	factType, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[model.FactType])
	if errors.Is(err, pgx.ErrNoRows) {
		return model.FactType{}, model.ErrFactTypeNotFound
	}
	if err != nil {
		return model.FactType{}, fmt.Errorf("query fact type: %w", mapDatabaseError(err))
	}
	return factType, nil
}
