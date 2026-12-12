package repository_test

import (
	"testing"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/repository"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

var _ service.Repository = (*repository.Repository)(nil)

func createCategory(t *testing.T, repo *repository.Repository) model.SkillCategory {
	t.Helper()
	category, err := repo.CreateSkillCategory(t.Context(), model.CreateSkillCategoryParams{
		Key: "databases", Name: "Базы данных",
	})
	require.NoError(t, err)
	return category
}

func skillParams(categoryID uuid.UUID) model.CreateSkillParams {
	return model.CreateSkillParams{
		Key: "postgresql", Name: "PostgreSQL", Description: "Работа с PostgreSQL",
		CategoryID: categoryID, Scope: model.ScopeSystem, Active: true,
	}
}

func TestSkillKeyUniqueWithinScopeAndOwner(t *testing.T) {
	pool := prepareTestDatabase(t)
	repo := repository.New(pool)
	category := createCategory(t, repo)
	user1, user2 := uuid.New(), uuid.New()
	org1, org2 := uuid.New(), uuid.New()
	_, err := pool.Exec(t.Context(),
		"INSERT INTO users (id, display_name) VALUES ($1, 'Первый'), ($2, 'Второй')", user1, user2)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(),
		"INSERT INTO organizations (id, name) VALUES ($1, 'Первая'), ($2, 'Вторая')", org1, org2)
	require.NoError(t, err)

	tests := []struct {
		name    string
		scope   model.Scope
		ownerID *uuid.UUID
	}{
		{"system", model.ScopeSystem, nil},
		{"personal first", model.ScopePersonal, &user1},
		{"personal second", model.ScopePersonal, &user2},
		{"organization first", model.ScopeOrganization, &org1},
		{"organization second", model.ScopeOrganization, &org2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := skillParams(category.ID)
			params.Scope, params.OwnerID = tt.scope, tt.ownerID
			skill, err := repo.CreateSkill(t.Context(), params)
			require.NoError(t, err)
			read, err := repo.GetSkillByKey(t.Context(), params.Key, tt.scope, tt.ownerID)
			require.NoError(t, err)
			require.Equal(t, skill, read)

			_, err = repo.CreateSkill(t.Context(), params)
			require.ErrorIs(t, err, model.ErrSkillKeyAlreadyExists)
			require.NoError(t, repo.DeactivateSkill(t.Context(), skill.ID))
			_, err = repo.CreateSkill(t.Context(), params)
			require.ErrorIs(t, err, model.ErrSkillKeyAlreadyExists)
		})
	}
}

func TestUpdateSkillPreservesKey(t *testing.T) {
	pool := prepareTestDatabase(t)
	repo := repository.New(pool)
	category := createCategory(t, repo)
	otherCategory, err := repo.CreateSkillCategory(t.Context(), model.CreateSkillCategoryParams{
		Key: "backend", Name: "Бэкенд",
	})
	require.NoError(t, err)
	skill, err := repo.CreateSkill(t.Context(), skillParams(category.ID))
	require.NoError(t, err)

	updated, err := repo.UpdateSkill(t.Context(), skill.ID, model.UpdateSkillParams{
		Name: "PostgreSQL advanced", Description: "", CategoryID: otherCategory.ID,
	})
	require.NoError(t, err)
	require.Equal(t, "postgresql", updated.Key)
	require.Equal(t, "PostgreSQL advanced", updated.Name)
	require.Empty(t, updated.Description)
	require.Equal(t, otherCategory.ID, updated.CategoryID)

	_, err = pool.Exec(t.Context(), "UPDATE skills SET key = $1 WHERE id = $2", "postgresql-renamed", skill.ID)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pgerrcode.CheckViolation, pgErr.Code)

	read, err := repo.GetSkillByID(t.Context(), skill.ID)
	require.NoError(t, err)
	require.Equal(t, updated, read)
}

func TestDeactivateSkillPreservesRecord(t *testing.T) {
	pool := prepareTestDatabase(t)
	repo := repository.New(pool)
	svc := service.New(repo)
	category := createCategory(t, repo)
	skill, err := svc.CreateSkill(t.Context(), skillParams(category.ID))
	require.NoError(t, err)
	signal, err := svc.CreateEvidenceSignal(t.Context(), model.CreateEvidenceSignalParams{
		SkillID: skill.ID, Description: "Оптимизирует запросы",
	})
	require.NoError(t, err)
	require.NoError(t, svc.DeactivateSkill(t.Context(), skill.ID))

	read, err := svc.GetSkillByID(t.Context(), skill.ID)
	require.NoError(t, err)
	require.False(t, read.Active)
	require.Equal(t, skill.ID, read.ID)
	require.Equal(t, skill.Key, read.Key)
	require.Equal(t, category.ID, read.CategoryID)
	byKey, err := svc.GetSkillByKey(t.Context(), "postgresql", model.ScopeSystem, nil)
	require.NoError(t, err)
	require.Equal(t, read, byKey)
	signals, err := svc.ListEvidenceSignalsBySkillID(t.Context(), skill.ID)
	require.NoError(t, err)
	require.Equal(t, []model.EvidenceSignal{signal}, signals)
	readSignal, err := svc.GetEvidenceSignalByID(t.Context(), signal.ID)
	require.NoError(t, err)
	require.Equal(t, signal, readSignal)
	_, err = svc.CreateEvidenceSignal(t.Context(), model.CreateEvidenceSignalParams{
		SkillID: skill.ID, Description: "Проектирует индексы",
	})
	require.ErrorIs(t, err, model.ErrSkillInactive)
}

func TestEditCategoryAndSkill(t *testing.T) {
	repo := repository.New(prepareTestDatabase(t))
	svc := service.New(repo)
	ctx := t.Context()
	category := createCategory(t, repo)
	skill, err := svc.CreateSkill(ctx, skillParams(category.ID))
	require.NoError(t, err)

	renamed, err := svc.UpdateSkillCategory(ctx, category.ID, "Хранение данных")
	require.NoError(t, err)
	require.Equal(t, category.ID, renamed.ID)
	require.Equal(t, category.Key, renamed.Key)
	require.Equal(t, "Хранение данных", renamed.Name)

	name, inactive := "PostgreSQL advanced", false
	patched, err := svc.PatchSkill(ctx, skill.ID, model.PatchSkillParams{Name: &name, Active: &inactive})
	require.NoError(t, err)
	require.Equal(t, name, patched.Name)
	require.False(t, patched.Active)
	require.Equal(t, skill.Description, patched.Description)
	require.Equal(t, category.ID, patched.CategoryID)

	unchanged, err := svc.PatchSkill(ctx, skill.ID, model.PatchSkillParams{Active: &inactive})
	require.NoError(t, err)
	require.Equal(t, patched.UpdatedAt, unchanged.UpdatedAt)

	empty, active := "", true
	patched, err = svc.PatchSkill(ctx, skill.ID, model.PatchSkillParams{Description: &empty, Active: &active})
	require.NoError(t, err)
	require.True(t, patched.Active)
	require.Empty(t, patched.Description)
	require.Equal(t, skill.ID, patched.ID)
	require.Equal(t, skill.Key, patched.Key)
	require.Equal(t, name, patched.Name)
}

func TestFactTypeStorage(t *testing.T) {
	repo := repository.New(prepareTestDatabase(t))
	params := model.CreateFactTypeParams{Key: "result", Name: "Результат"}
	factType, err := repo.CreateFactType(t.Context(), params)
	require.NoError(t, err)
	require.Equal(t, "Результат", factType.Name)
	byID, err := repo.GetFactTypeByID(t.Context(), factType.ID)
	require.NoError(t, err)
	require.Equal(t, factType, byID)
	byKey, err := repo.GetFactTypeByKey(t.Context(), "result")
	require.NoError(t, err)
	require.Equal(t, factType, byKey)

	params.Name = "Другой результат"
	_, err = repo.CreateFactType(t.Context(), params)
	require.ErrorIs(t, err, model.ErrFactTypeKeyAlreadyExists)
	_, err = repo.GetFactTypeByID(t.Context(), uuid.New())
	require.ErrorIs(t, err, model.ErrFactTypeNotFound)
	_, err = repo.GetFactTypeByKey(t.Context(), "missing")
	require.ErrorIs(t, err, model.ErrFactTypeNotFound)
}

func TestEvidenceSignalStorage(t *testing.T) {
	pool := prepareTestDatabase(t)
	repo := repository.New(pool)
	category := createCategory(t, repo)
	skill, err := repo.CreateSkill(t.Context(), skillParams(category.ID))
	require.NoError(t, err)
	var description string
	require.NoError(t, pool.QueryRow(t.Context(),
		"SELECT string_agg(md5(n::text), '') FROM generate_series(1, 200) AS n",
	).Scan(&description))
	params := model.CreateEvidenceSignalParams{SkillID: skill.ID, Description: description}
	first, err := repo.CreateEvidenceSignal(t.Context(), params)
	require.NoError(t, err)
	second, err := repo.CreateEvidenceSignal(t.Context(), model.CreateEvidenceSignalParams{
		SkillID: skill.ID, Description: "Проектирует индексы",
	})
	require.NoError(t, err)
	read, err := repo.GetEvidenceSignalByID(t.Context(), first.ID)
	require.NoError(t, err)
	require.Equal(t, first, read)
	signals, err := repo.ListEvidenceSignalsBySkillID(t.Context(), skill.ID)
	require.NoError(t, err)
	require.Equal(t, []model.EvidenceSignal{first, second}, signals)
	empty, err := repo.ListEvidenceSignalsBySkillID(t.Context(), uuid.New())
	require.NoError(t, err)
	require.Equal(t, []model.EvidenceSignal{}, empty)

	_, err = repo.CreateEvidenceSignal(t.Context(), params)
	require.ErrorIs(t, err, model.ErrEvidenceSignalAlreadyExists)
	otherSkillParams := skillParams(category.ID)
	otherSkillParams.Key, otherSkillParams.Name = "mysql", "MySQL"
	otherSkill, err := repo.CreateSkill(t.Context(), otherSkillParams)
	require.NoError(t, err)
	_, err = repo.CreateEvidenceSignal(t.Context(), model.CreateEvidenceSignalParams{
		SkillID: otherSkill.ID, Description: description,
	})
	require.NoError(t, err)
	_, err = repo.GetEvidenceSignalByID(t.Context(), uuid.New())
	require.ErrorIs(t, err, model.ErrEvidenceSignalNotFound)
	params.SkillID = uuid.New()
	_, err = repo.CreateEvidenceSignal(t.Context(), params)
	require.ErrorIs(t, err, model.ErrSkillNotFound)
}
