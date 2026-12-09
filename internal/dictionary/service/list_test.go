package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
)

// listRepositoryStub запоминает параметры последнего вызова списка.
type listRepositoryStub struct {
	repositoryStub

	skillsParams     model.ListSkillsParams
	categoriesParams model.ListSkillCategoriesParams
	factTypesParams  model.ListFactTypesParams
}

func (r *listRepositoryStub) ListSkills(_ context.Context, params model.ListSkillsParams) (model.SkillPage, error) {
	r.skillsParams = params
	return r.skillPage, r.readErr
}

func (r *listRepositoryStub) ListSkillCategories(_ context.Context, params model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	r.categoriesParams = params
	return r.categoryPage, r.readErr
}

func (r *listRepositoryStub) ListFactTypes(_ context.Context, params model.ListFactTypesParams) (model.FactTypePage, error) {
	r.factTypesParams = params
	return r.factTypePage, r.readErr
}

func TestListSkillsValidatesParams(t *testing.T) {
	categoryID := uuid.New()
	zeroCategory := uuid.Nil
	for _, tc := range []struct {
		name   string
		params model.ListSkillsParams
	}{
		{"zero limit", model.ListSkillsParams{Limit: 0}},
		{"limit above maximum", model.ListSkillsParams{Limit: model.MaxListLimit + 1}},
		{"unknown scope", model.ListSkillsParams{Limit: 1, Filter: model.SkillListFilter{Scope: "global"}}},
		{"zero category", model.ListSkillsParams{Limit: 1, Filter: model.SkillListFilter{CategoryID: &zeroCategory}}},
		{"zero cursor id", model.ListSkillsParams{Limit: 1, After: &model.SkillCursor{CreatedAt: time.Now(), ID: uuid.Nil}}},
		{"zero cursor time", model.ListSkillsParams{Limit: 1, After: &model.SkillCursor{ID: categoryID}}},
		{"too long search", model.ListSkillsParams{Limit: 1, Filter: model.SkillListFilter{
			Search: string(make([]byte, model.MaxSearchLength+1)),
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.New(&listRepositoryStub{}).ListSkills(context.Background(), tc.params)
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}

func TestListSkillsNormalizesInput(t *testing.T) {
	repo := &listRepositoryStub{
		repositoryStub: repositoryStub{
			skillPage: model.SkillPage{Items: []model.Skill{{ID: testSkillID}}},
		},
	}
	svc := service.New(repo)

	got, err := svc.ListSkills(context.Background(), model.ListSkillsParams{
		Limit:  model.DefaultListLimit,
		Filter: model.SkillListFilter{Search: "  PostgreSQL  "},
	})
	require.NoError(t, err)
	require.Equal(t, "PostgreSQL", repo.skillsParams.Filter.Search)
	require.Len(t, got.Items, 1)
}

func TestListSkillsReturnsEmptySlice(t *testing.T) {
	repo := &listRepositoryStub{}
	got, err := service.New(repo).ListSkills(context.Background(), model.ListSkillsParams{Limit: 1})
	require.NoError(t, err)
	require.NotNil(t, got.Items)
	require.Empty(t, got.Items)
}

func TestListDictionaryErrorsAreWrapped(t *testing.T) {
	repo := &listRepositoryStub{
		repositoryStub: repositoryStub{readErr: model.ErrSkillNotFound},
	}
	svc := service.New(repo)

	_, err := svc.ListSkills(context.Background(), model.ListSkillsParams{Limit: 1})
	require.ErrorIs(t, err, model.ErrSkillNotFound)

	_, err = svc.ListSkillCategories(context.Background(), model.ListSkillCategoriesParams{Limit: 1})
	require.ErrorIs(t, err, model.ErrSkillNotFound)

	_, err = svc.ListFactTypes(context.Background(), model.ListFactTypesParams{Limit: 1})
	require.ErrorIs(t, err, model.ErrSkillNotFound)
}

func TestListSkillCategoriesValidatesParams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		params model.ListSkillCategoriesParams
	}{
		{"zero limit", model.ListSkillCategoriesParams{Limit: 0}},
		{"limit above maximum", model.ListSkillCategoriesParams{Limit: model.MaxListLimit + 1}},
		{"cursor without key", model.ListSkillCategoriesParams{Limit: 1, After: &model.SkillCategoryCursor{ID: uuid.New()}}},
		{"too long search", model.ListSkillCategoriesParams{
			Limit:  1,
			Filter: model.SkillCategoryListFilter{Search: string(make([]byte, model.MaxSearchLength+1))},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.New(&listRepositoryStub{}).ListSkillCategories(context.Background(), tc.params)
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}

func TestListFactTypesValidatesParams(t *testing.T) {
	cursor := &model.FactTypeCursor{Key: "code-review", ID: uuid.Nil}
	_, err := service.New(&listRepositoryStub{}).ListFactTypes(context.Background(), model.ListFactTypesParams{
		Limit: 1,
		After: cursor,
	})
	require.ErrorIs(t, err, model.ErrInvalidArgument)
}
