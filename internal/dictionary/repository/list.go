package repository

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"

	"github.com/jackc/pgx/v5"
)

// ListSkills возвращает страницу системных навыков.
// Сортировка стабильная: created_at DESC, id DESC.
// Неактивные записи попадают в выборку только при явном Active.
func (r *Repository) ListSkills(ctx context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
	if params.Limit < 1 {
		return model.SkillPage{}, fmt.Errorf("list skills: %w", model.ErrInvalidArgument)
	}

	conditions := []string{"scope = 'system'"}
	args := make([]any, 0, 6)

	if params.Filter.Scope != "" {
		args = append(args, params.Filter.Scope)
		conditions = append(conditions, fmt.Sprintf("scope = $%d", len(args)))
	}
	if params.Filter.CategoryID != nil {
		args = append(args, *params.Filter.CategoryID)
		conditions = append(conditions, fmt.Sprintf("category_id = $%d", len(args)))
	}
	if params.Filter.Active != nil {
		args = append(args, *params.Filter.Active)
		conditions = append(conditions, fmt.Sprintf("active = $%d", len(args)))
	}
	if params.Filter.Search != "" {
		args = append(args, likePattern(params.Filter.Search))
		placeholder := len(args)
		conditions = append(conditions, fmt.Sprintf(
			"(name ILIKE $%d ESCAPE '\\' OR key ILIKE $%d ESCAPE '\\')", placeholder, placeholder,
		))
	}
	if params.After != nil {
		args = append(args, params.After.CreatedAt, params.After.ID)
		conditions = append(conditions, fmt.Sprintf(
			"(created_at, id) < ($%d, $%d)", len(args)-1, len(args),
		))
	}

	args = append(args, params.Limit+1)
	query := `SELECT ` + skillColumns + ` FROM skills WHERE ` + strings.Join(conditions, " AND ") +
		` ORDER BY created_at DESC, id DESC LIMIT $` + strconv.Itoa(len(args))

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return model.SkillPage{}, fmt.Errorf("list skills: %w", mapDatabaseError(err))
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[model.Skill])
	if err != nil {
		return model.SkillPage{}, fmt.Errorf("list skills: %w", mapDatabaseError(err))
	}
	if items == nil {
		items = []model.Skill{}
	}

	page := model.SkillPage{Items: items}
	if len(items) > params.Limit {
		page.Items = items[:params.Limit]
		last := page.Items[params.Limit-1]
		page.NextCursor = &model.SkillCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return page, nil
}

// ListSkillCategories возвращает страницу категорий.
// Сортировка стабильная: key ASC, id ASC.
func (r *Repository) ListSkillCategories(ctx context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	if params.Limit < 1 {
		return model.SkillCategoryPage{}, fmt.Errorf("list skill categories: %w", model.ErrInvalidArgument)
	}

	conditions := make([]string, 0, 2)
	args := make([]any, 0, 4)

	if params.Filter.Search != "" {
		args = append(args, likePattern(params.Filter.Search))
		placeholder := len(args)
		conditions = append(conditions, fmt.Sprintf(
			"(name ILIKE $%d ESCAPE '\\' OR key ILIKE $%d ESCAPE '\\')", placeholder, placeholder,
		))
	}
	if params.After != nil {
		args = append(args, params.After.Key, params.After.ID)
		conditions = append(conditions, fmt.Sprintf(
			"(key, id) > ($%d, $%d)", len(args)-1, len(args),
		))
	}

	args = append(args, params.Limit+1)
	query := `SELECT id, key, name FROM skill_categories`
	if len(conditions) > 0 {
		query += ` WHERE ` + strings.Join(conditions, " AND ")
	}
	query += ` ORDER BY key ASC, id ASC LIMIT $` + strconv.Itoa(len(args))

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return model.SkillCategoryPage{}, fmt.Errorf("list skill categories: %w", mapDatabaseError(err))
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[model.SkillCategory])
	if err != nil {
		return model.SkillCategoryPage{}, fmt.Errorf("list skill categories: %w", mapDatabaseError(err))
	}
	if items == nil {
		items = []model.SkillCategory{}
	}

	page := model.SkillCategoryPage{Items: items}
	if len(items) > params.Limit {
		page.Items = items[:params.Limit]
		last := page.Items[params.Limit-1]
		page.NextCursor = &model.SkillCategoryCursor{Key: last.Key, ID: last.ID}
	}
	return page, nil
}

// ListFactTypes возвращает страницу типов фактов.
// Сортировка стабильная: key ASC, id ASC.
func (r *Repository) ListFactTypes(ctx context.Context, params model.ListFactTypesParams) (model.FactTypePage, error) {
	if params.Limit < 1 {
		return model.FactTypePage{}, fmt.Errorf("list fact types: %w", model.ErrInvalidArgument)
	}

	conditions := make([]string, 0, 2)
	args := make([]any, 0, 4)

	if params.Filter.Search != "" {
		args = append(args, likePattern(params.Filter.Search))
		placeholder := len(args)
		conditions = append(conditions, fmt.Sprintf(
			"(name ILIKE $%d ESCAPE '\\' OR key ILIKE $%d ESCAPE '\\')", placeholder, placeholder,
		))
	}
	if params.After != nil {
		args = append(args, params.After.Key, params.After.ID)
		conditions = append(conditions, fmt.Sprintf(
			"(key, id) > ($%d, $%d)", len(args)-1, len(args),
		))
	}

	args = append(args, params.Limit+1)
	query := `SELECT ` + factTypeColumns + ` FROM fact_types`
	if len(conditions) > 0 {
		query += ` WHERE ` + strings.Join(conditions, " AND ")
	}
	query += ` ORDER BY key ASC, id ASC LIMIT $` + strconv.Itoa(len(args))

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return model.FactTypePage{}, fmt.Errorf("list fact types: %w", mapDatabaseError(err))
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[model.FactType])
	if err != nil {
		return model.FactTypePage{}, fmt.Errorf("list fact types: %w", mapDatabaseError(err))
	}
	if items == nil {
		items = []model.FactType{}
	}

	page := model.FactTypePage{Items: items}
	if len(items) > params.Limit {
		page.Items = items[:params.Limit]
		last := page.Items[params.Limit-1]
		page.NextCursor = &model.FactTypeCursor{Key: last.Key, ID: last.ID}
	}
	return page, nil
}
