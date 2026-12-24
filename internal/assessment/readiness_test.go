package assessment

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

func TestReadinessReportOrdersGapsAndDistinguishesZero(t *testing.T) {
	zero, one := 0, 1
	rows := make([]readinessRow, 60)
	for i := range rows {
		rows[i] = readinessRow{groupID: "group", groupName: "Group", groupWeight: 1, skillID: "skill",
			skillName: "Skill", skillWeight: 1, requirementID: fmt.Sprint(i), weight: 1, status: ItemScored, score: &one}
	}
	rows[1].score, rows[1].critical = &zero, true
	rows[2].score, rows[2].status = nil, ItemUnassessed
	rows[3].score, rows[3].status, rows[3].naReason = nil, ItemNotApplicable, "Not in this role"
	report, err := evaluateReadiness(rows, 8, 3)
	require.NoError(t, err)
	require.Len(t, report.Gaps, 59)
	require.Equal(t, "1", report.Gaps[0].RequirementID)
	require.Equal(t, &zero, report.Gaps[0].Current)
	require.Equal(t, readiness.GapPartial, report.Gaps[0].Reason)
	require.True(t, report.Gaps[0].BlocksReady)
	require.Equal(t, "2", report.Gaps[1].RequirementID)
	require.Nil(t, report.Gaps[1].Current)
	require.Equal(t, readiness.GapNotAssessed, report.Gaps[1].Reason)
	require.InDelta(t, 57.0/3/59, *report.Percent, 1e-9)
}

func TestValidateAssessmentItemStatus(t *testing.T) {
	id := uuid.New()
	zero := 0
	for _, tc := range []struct {
		name      string
		answer    Answer
		wantError bool
	}{
		{"legacy zero", Answer{Score: &zero}, false},
		{"explicit zero", Answer{Status: ItemScored, Score: &zero}, false},
		{"not applicable", Answer{Status: ItemNotApplicable, NAReason: "role"}, false},
		{"missing reason", Answer{Status: ItemNotApplicable, NAReason: " \t"}, true},
		{"N/A with score", Answer{Status: ItemNotApplicable, Score: &zero, NAReason: "role"}, true},
		{"reason without N/A", Answer{NAReason: "role"}, true},
		{"scored without score", Answer{Status: ItemScored}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.answer.RequirementID = id
			err := validateAnswers([]Answer{tc.answer}, 8)
			if tc.wantError {
				require.ErrorIs(t, err, ErrInvalidItems)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
