package service_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
)

func TestUpdateInactiveSkillWithEmptyDescription(t *testing.T) {
	params := model.UpdateSkillParams{Name: "PostgreSQL", Description: "", CategoryID: testCategoryID}
	want := model.Skill{
		ID: testSkillID, Key: "postgresql", Name: params.Name, CategoryID: testCategoryID,
		Scope: model.ScopeSystem, Active: false,
	}
	got, err := service.New(repositoryStub{skill: want}).UpdateSkill(context.Background(), testSkillID, params)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestUpdateSkillRequiresCategory(t *testing.T) {
	repo := repositoryStub{categoryErr: model.ErrSkillCategoryNotFound}
	params := model.UpdateSkillParams{Name: "PostgreSQL", CategoryID: testCategoryID}
	_, err := service.New(repo).UpdateSkill(context.Background(), testSkillID, params)
	require.ErrorIs(t, err, model.ErrSkillCategoryNotFound)
}

func TestUpdateSkillRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		name       string
		id         uuid.UUID
		title      string
		categoryID uuid.UUID
	}{
		{"missing skill ID", uuid.Nil, "PostgreSQL", testCategoryID},
		{"blank name", testSkillID, " \t\n", testCategoryID},
		{"missing category", testSkillID, "PostgreSQL", uuid.Nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := model.UpdateSkillParams{Name: tc.title, CategoryID: tc.categoryID}
			_, err := service.New(repositoryStub{}).UpdateSkill(context.Background(), tc.id, params)
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}

func TestListSignalsForInactiveSkill(t *testing.T) {
	signals := []model.EvidenceSignal{{ID: testSignalID, SkillID: testSkillID, Description: "Query analysis"}}
	for _, tc := range []struct {
		name    string
		signals []model.EvidenceSignal
		want    []model.EvidenceSignal
		readErr error
	}{
		{"with signals", signals, signals, nil},
		{"without signals", nil, []model.EvidenceSignal{}, nil},
		{"missing skill", nil, nil, model.ErrSkillNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := repositoryStub{
				skill: model.Skill{ID: testSkillID, Active: false}, signals: tc.signals, readErr: tc.readErr,
			}
			got, err := service.New(repo).ListEvidenceSignalsBySkillID(context.Background(), testSkillID)
			if tc.readErr != nil {
				require.ErrorIs(t, err, tc.readErr)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Equal(t, tc.want, got)
		})
	}
}
