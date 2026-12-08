package service_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
)

func TestCreateCategoryRequiresName(t *testing.T) {
	_, err := service.New(repositoryStub{}).CreateSkillCategory(context.Background(),
		model.CreateSkillCategoryParams{Key: "databases"})
	require.ErrorIs(t, err, model.ErrInvalidArgument)
}

func TestCreateFactTypeRequiresName(t *testing.T) {
	_, err := service.New(repositoryStub{}).CreateFactType(context.Background(),
		model.CreateFactTypeParams{Key: "migration"})
	require.ErrorIs(t, err, model.ErrInvalidArgument)
}

func TestCreateSignalRequiresActiveSkill(t *testing.T) {
	for _, tc := range []struct {
		name    string
		active  bool
		readErr error
		wantErr error
	}{
		{"active skill", true, nil, nil},
		{"inactive skill", false, nil, model.ErrSkillInactive},
		{"missing skill", false, model.ErrSkillNotFound, model.ErrSkillNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := repositoryStub{skill: model.Skill{ID: testSkillID, Active: tc.active}, readErr: tc.readErr}
			params := model.CreateEvidenceSignalParams{SkillID: testSkillID, Description: "Query analysis"}
			got, err := service.New(repo).CreateEvidenceSignal(context.Background(), params)
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, model.EvidenceSignal{ID: testSignalID, SkillID: testSkillID, Description: params.Description}, got)
		})
	}
}

func TestCreateSignalRequiredFields(t *testing.T) {
	for _, tc := range []struct {
		name        string
		skillID     uuid.UUID
		description string
	}{
		{"missing skill ID", uuid.Nil, "Query analysis"},
		{"empty description", testSkillID, ""},
		{"blank description", testSkillID, " \t\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := service.New(repositoryStub{}).CreateEvidenceSignal(context.Background(),
				model.CreateEvidenceSignalParams{SkillID: tc.skillID, Description: tc.description})
			require.ErrorIs(t, err, model.ErrInvalidArgument)
		})
	}
}
