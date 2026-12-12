package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const skillColumns = `id, key, name, description, category_id, scope,
	owner_user_id, owner_organization_id, active, created_at, updated_at`

// CreateSkill сохраняет навык, ID и даты заполняет БД
func (r *Repository) CreateSkill(ctx context.Context, params model.CreateSkillParams) (model.Skill, error) {
	const query = `
		INSERT INTO skills (key, name, description, category_id, scope, owner_user_id, owner_organization_id, active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at, updated_at`

	skill := model.Skill{
		Key: params.Key, Name: params.Name, Description: params.Description,
		CategoryID: params.CategoryID, Scope: params.Scope,
		Active: params.Active,
	}
	if params.OwnerID != nil {
		ownerID := *params.OwnerID
		switch params.Scope {
		case model.ScopePersonal:
			skill.OwnerUserID = &ownerID
		case model.ScopeOrganization:
			skill.OwnerOrganizationID = &ownerID
		default:
			return model.Skill{}, model.ErrInvalidArgument
		}
	}
	err := r.pool.QueryRow(ctx, query, params.Key, params.Name, params.Description, params.CategoryID,
		params.Scope, skill.OwnerUserID, skill.OwnerOrganizationID, params.Active,
	).Scan(&skill.ID, &skill.CreatedAt, &skill.UpdatedAt)
	if err != nil {
		return model.Skill{}, fmt.Errorf("create skill: %w", mapDatabaseError(err))
	}
	return skill, nil
}

// GetSkillByID возвращает навык, включая неактивный
func (r *Repository) GetSkillByID(ctx context.Context, id uuid.UUID) (model.Skill, error) {
	return r.querySkill(ctx, `SELECT `+skillColumns+` FROM skills WHERE id = $1`, id)
}

// GetSkillByKey ищет навык в указанной области владельца
func (r *Repository) GetSkillByKey(ctx context.Context, key string, scope model.Scope, ownerID *uuid.UUID) (model.Skill, error) {
	const query = `SELECT ` + skillColumns + ` FROM skills WHERE key = $1 AND `
	switch scope {
	case model.ScopeSystem:
		return r.querySkill(ctx, query+`scope = 'system'`, key)
	case model.ScopePersonal:
		return r.querySkill(ctx, query+`scope = 'personal' AND owner_user_id = $2`, key, ownerID)
	case model.ScopeOrganization:
		return r.querySkill(ctx, query+`scope = 'organization' AND owner_organization_id = $2`, key, ownerID)
	default:
		return model.Skill{}, model.ErrInvalidArgument
	}
}

// UpdateSkill меняет только название, описание и категорию
func (r *Repository) UpdateSkill(ctx context.Context, id uuid.UUID, params model.UpdateSkillParams) (model.Skill, error) {
	return r.PatchSkill(ctx, id, model.PatchSkillParams{
		Name:        &params.Name,
		Description: &params.Description,
		CategoryID:  &params.CategoryID,
	})
}

// PatchSkill сохраняет пропущенные поля из текущей версии строки.
func (r *Repository) PatchSkill(ctx context.Context, id uuid.UUID, params model.PatchSkillParams) (model.Skill, error) {
	const query = `
		UPDATE skills
		SET name = COALESCE($2, name),
			description = COALESCE($3, description),
			category_id = COALESCE($4, category_id),
			active = COALESCE($5, active),
			updated_at = CASE
				WHEN (name, description, category_id, active) IS DISTINCT FROM
					(COALESCE($2, name), COALESCE($3, description), COALESCE($4, category_id), COALESCE($5, active))
				THEN CURRENT_TIMESTAMP
				ELSE updated_at
			END
		WHERE id = $1
		RETURNING ` + skillColumns
	return r.querySkill(ctx, query, id, params.Name, params.Description, params.CategoryID, params.Active)
}

// DeactivateSkill сохраняет запись и обновляет дату только при первой деактивации
func (r *Repository) DeactivateSkill(ctx context.Context, id uuid.UUID) error {
	const query = `
		UPDATE skills
		SET active = false,
			updated_at = CASE WHEN active THEN CURRENT_TIMESTAMP ELSE updated_at END
		WHERE id = $1`
	result, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("deactivate skill: %w", err)
	}
	if result.RowsAffected() == 0 {
		return model.ErrSkillNotFound
	}
	return nil
}

func (r *Repository) querySkill(ctx context.Context, query string, args ...any) (model.Skill, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return model.Skill{}, fmt.Errorf("query skill: %w", mapDatabaseError(err))
	}
	skill, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[model.Skill])
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Skill{}, model.ErrSkillNotFound
	}
	if err != nil {
		return model.Skill{}, fmt.Errorf("query skill: %w", mapDatabaseError(err))
	}
	return skill, nil
}
