package manager

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

func TestSkillGaps(t *testing.T) {
	level, other := uuid.New(), uuid.New()
	sql, goID, git, linux := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	report := assessment.Report{
		Track:  assessment.Track{TargetLevelID: level},
		Levels: []assessment.Level{{ID: level, Score: 5}, {ID: other, Score: 8}},
		Items: []assessment.Item{
			{SkillID: sql, SkillName: "SQL", LevelID: other, Answer: assessment.Answer{Score: new(8)}},
			{SkillID: sql, SkillName: "SQL", LevelID: level, Answer: assessment.Answer{Score: new(0)}},
			{SkillID: sql, SkillName: "SQL", LevelID: level, Answer: assessment.Answer{Score: new(3)}},
			{SkillID: sql, SkillName: "SQL", LevelID: level},
			{SkillID: goID, SkillName: "Go", LevelID: level},
			{SkillID: git, SkillName: "Git", LevelID: level, Answer: assessment.Answer{Score: new(5)}},
			{SkillID: linux, SkillName: "Linux", LevelID: level, Answer: assessment.Answer{Score: new(6)}},
		},
	}
	require.Equal(t, []SkillGap{
		{SkillID: sql, SkillName: "SQL", Current: new(1.5), Target: 5, Delta: new(3.5)},
		{SkillID: goID, SkillName: "Go", Target: 5},
	}, SkillGaps(report))
	report.Items = report.Items[5:]
	require.Equal(t, []SkillGap{}, SkillGaps(report))
	require.Nil(t, SkillGaps(assessment.Report{}))
}
