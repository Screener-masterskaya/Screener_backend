package service_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
)

var (
	testSkillID    = uuid.MustParse("00000000-0000-4000-8000-000000000001")
	testCategoryID = uuid.MustParse("00000000-0000-4000-8000-000000000002")
	testOwnerID    = uuid.MustParse("00000000-0000-4000-8000-000000000003")
	testSignalID   = uuid.MustParse("00000000-0000-4000-8000-000000000004")
	testFactTypeID = uuid.MustParse("00000000-0000-4000-8000-000000000005")
)

// repositoryStub возвращает заданные данные и ошибки без обращения к БД
type repositoryStub struct {
	skill        model.Skill
	signals      []model.EvidenceSignal
	skillPage    model.SkillPage
	categoryPage model.SkillCategoryPage
	factTypePage model.FactTypePage
	categoryErr  error
	readErr      error
	writeErr     error
}

func (r repositoryStub) CreateSkill(context.Context, model.CreateSkillParams) (model.Skill, error) {
	return r.skill, r.writeErr
}

func (r repositoryStub) GetSkillByID(context.Context, uuid.UUID) (model.Skill, error) {
	return r.skill, r.readErr
}

func (r repositoryStub) GetSkillByKey(context.Context, string, model.Scope, *uuid.UUID) (model.Skill, error) {
	return r.skill, r.readErr
}

func (r repositoryStub) UpdateSkill(context.Context, uuid.UUID, model.UpdateSkillParams) (model.Skill, error) {
	return r.skill, r.writeErr
}

func (r repositoryStub) DeactivateSkill(context.Context, uuid.UUID) error {
	return r.writeErr
}

func (r repositoryStub) CreateSkillCategory(_ context.Context, p model.CreateSkillCategoryParams) (model.SkillCategory, error) {
	return model.SkillCategory{ID: testCategoryID, Key: p.Key, Name: p.Name}, r.writeErr
}

func (r repositoryStub) GetSkillCategoryByID(_ context.Context, id uuid.UUID) (model.SkillCategory, error) {
	return model.SkillCategory{ID: id}, r.categoryErr
}

func (r repositoryStub) CreateFactType(_ context.Context, p model.CreateFactTypeParams) (model.FactType, error) {
	return model.FactType{ID: testFactTypeID, Key: p.Key, Name: p.Name}, r.writeErr
}

func (r repositoryStub) GetFactTypeByID(_ context.Context, id uuid.UUID) (model.FactType, error) {
	return model.FactType{ID: id}, r.readErr
}

func (r repositoryStub) GetFactTypeByKey(_ context.Context, key string) (model.FactType, error) {
	return model.FactType{Key: key}, r.readErr
}

func (r repositoryStub) CreateEvidenceSignal(_ context.Context, p model.CreateEvidenceSignalParams) (model.EvidenceSignal, error) {
	return model.EvidenceSignal{ID: testSignalID, SkillID: p.SkillID, Description: p.Description}, r.writeErr
}

func (r repositoryStub) GetEvidenceSignalByID(_ context.Context, id uuid.UUID) (model.EvidenceSignal, error) {
	return model.EvidenceSignal{ID: id}, r.readErr
}

func (r repositoryStub) ListEvidenceSignalsBySkillID(context.Context, uuid.UUID) ([]model.EvidenceSignal, error) {
	return r.signals, r.readErr
}

func (r repositoryStub) ListSkills(context.Context, model.ListSkillsParams) (model.SkillPage, error) {
	return r.skillPage, r.readErr
}

func (r repositoryStub) ListSkillCategories(context.Context, model.ListSkillCategoriesParams) (model.SkillCategoryPage, error) {
	return r.categoryPage, r.readErr
}

func (r repositoryStub) ListFactTypes(context.Context, model.ListFactTypesParams) (model.FactTypePage, error) {
	return r.factTypePage, r.readErr
}

func validParams() model.CreateSkillParams {
	return model.CreateSkillParams{
		Key: "postgresql", Name: "PostgreSQL", CategoryID: testCategoryID,
		Scope: model.ScopeSystem, Active: true,
	}
}

func TestCreateSkillOwnership(t *testing.T) {
	zero := uuid.Nil
	for _, tc := range []struct {
		name    string
		scope   model.Scope
		user    *uuid.UUID
		org     *uuid.UUID
		invalid bool
	}{
		{"system", model.ScopeSystem, nil, nil, false},
		{"personal", model.ScopePersonal, &testOwnerID, nil, false},
		{"organization", model.ScopeOrganization, nil, &testOwnerID, false},
		{"unknown scope", "unknown", nil, nil, true},
		{"system with user", model.ScopeSystem, &testOwnerID, nil, true},
		{"system with organization", model.ScopeSystem, nil, &testOwnerID, true},
		{"personal without user", model.ScopePersonal, nil, nil, true},
		{"organization without owner", model.ScopeOrganization, nil, nil, true},
		{"personal with both owners", model.ScopePersonal, &testOwnerID, &testOwnerID, true},
		{"organization with both owners", model.ScopeOrganization, &testOwnerID, &testOwnerID, true},
		{"personal with zero user", model.ScopePersonal, &zero, nil, true},
		{"organization with zero owner", model.ScopeOrganization, nil, &zero, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := validParams()
			params.Scope, params.OwnerUserID, params.OwnerOrganizationID = tc.scope, tc.user, tc.org
			repo := repositoryStub{skill: model.Skill{ID: testSkillID}}
			got, err := service.New(repo).CreateSkill(context.Background(), params)
			if tc.invalid {
				require.ErrorIs(t, err, model.ErrInvalidArgument)
				return
			}
			require.NoError(t, err)
			require.Equal(t, testSkillID, got.ID)
		})
	}
}

func TestCreateSkillRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		name     string
		key      string
		title    string
		category uuid.UUID
	}{
		{"empty key", "", "PostgreSQL", testCategoryID},
		{"blank name", "postgresql", " \t\n", testCategoryID},
		{"missing category", "postgresql", "PostgreSQL", uuid.Nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := validParams()
			params.Key, params.Name, params.CategoryID = tc.key, tc.title, tc.category
			_, err := service.New(repositoryStub{}).CreateSkill(context.Background(), params)
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}

func TestCreateSkillRequiresCategory(t *testing.T) {
	repo := repositoryStub{categoryErr: model.ErrSkillCategoryNotFound}
	params := validParams()
	params.Active = false
	_, err := service.New(repo).CreateSkill(context.Background(), params)
	require.ErrorIs(t, err, model.ErrSkillCategoryNotFound)
}

func TestReadInactiveSkill(t *testing.T) {
	want := model.Skill{ID: testSkillID, Key: "postgresql", Scope: model.ScopeSystem, Active: false}
	svc := service.New(repositoryStub{skill: want})
	byID, err := svc.GetSkillByID(context.Background(), testSkillID)
	require.NoError(t, err)
	require.Equal(t, want, byID)
	byKey, err := svc.GetSkillByKey(context.Background(), want.Key, model.ScopeSystem, nil)
	require.NoError(t, err)
	require.Equal(t, want, byKey)
}

func TestGetSkillByKeyRejectsInvalidOwner(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope model.Scope
		owner *uuid.UUID
	}{
		{"unknown scope", "unknown", nil},
		{"system with owner", model.ScopeSystem, &testOwnerID},
		{"personal without owner", model.ScopePersonal, nil},
		{"organization without owner", model.ScopeOrganization, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.New(repositoryStub{}).GetSkillByKey(context.Background(), "postgresql", tc.scope, tc.owner)
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}

func TestSkillRejectsZeroID(t *testing.T) {
	svc := service.New(repositoryStub{})
	_, err := svc.GetSkillByID(context.Background(), uuid.Nil)
	require.ErrorIs(t, err, model.ErrInvalidArgument)
	require.ErrorIs(t, svc.DeactivateSkill(context.Background(), uuid.Nil), model.ErrInvalidArgument)
}

func TestRepositoryErrors(t *testing.T) {
	svc := service.New(repositoryStub{
		skill: model.Skill{ID: testSkillID}, readErr: model.ErrSkillNotFound, writeErr: model.ErrSkillKeyAlreadyExists,
	})
	got, err := svc.GetSkillByID(context.Background(), testSkillID)
	require.ErrorIs(t, err, model.ErrSkillNotFound)
	require.Empty(t, got)
	got, err = svc.CreateSkill(context.Background(), validParams())
	require.ErrorIs(t, err, model.ErrSkillKeyAlreadyExists)
	require.Empty(t, got)
}
