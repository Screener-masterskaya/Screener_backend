package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CreateSkillCategory сохраняет категорию
func (r *Repository) CreateSkillCategory(ctx context.Context, params model.CreateSkillCategoryParams) (model.SkillCategory, error) {
	const query = `
		INSERT INTO skill_categories (key, name)
		VALUES ($1, $2)
		RETURNING id, key, name`

	var category model.SkillCategory
	err := r.pool.QueryRow(ctx, query, params.Key, params.Name).Scan(&category.ID, &category.Key, &category.Name)
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("create skill category: %w", mapDatabaseError(err))
	}
	return category, nil
}

// GetSkillCategoryByID возвращает категорию по ID
func (r *Repository) GetSkillCategoryByID(ctx context.Context, id uuid.UUID) (model.SkillCategory, error) {
	const query = `SELECT id, key, name FROM skill_categories WHERE id = $1`

	var category model.SkillCategory
	err := r.pool.QueryRow(ctx, query, id).Scan(&category.ID, &category.Key, &category.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.SkillCategory{}, model.ErrSkillCategoryNotFound
	}
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("get skill category by ID: %w", err)
	}
	return category, nil
}

// UpdateSkillCategory меняет только название категории
func (r *Repository) UpdateSkillCategory(ctx context.Context, id uuid.UUID, name string) (model.SkillCategory, error) {
	const query = `UPDATE skill_categories SET name = $2 WHERE id = $1 RETURNING id, key, name`
	var category model.SkillCategory
	err := r.pool.QueryRow(ctx, query, id, name).Scan(&category.ID, &category.Key, &category.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.SkillCategory{}, model.ErrSkillCategoryNotFound
	}
	if err != nil {
		return model.SkillCategory{}, fmt.Errorf("update skill category: %w", mapDatabaseError(err))
	}
	return category, nil
}
