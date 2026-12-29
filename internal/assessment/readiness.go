package assessment

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Screener-masterskaya/Screener_backend/internal/readiness"
)

var ErrInvalidPassingScore = errors.New("passing score is out of range")

type ReadinessReport struct {
	Percent               *float64                 `json:"percent"`
	Status                readiness.Status         `json:"status"`
	PassingScore          int                      `json:"passing_score"`
	Groups                []ReadinessGroup         `json:"groups"`
	Gaps                  []ReadinessGap           `json:"gaps"`
	CriticalNotApplicable []ReadinessNotApplicable `json:"critical_not_applicable"`
}

type ReadinessGroup struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Weight  float64  `json:"weight"`
	Percent *float64 `json:"percent"`
}

type ReadinessGap struct {
	RequirementID string              `json:"requirement_id"`
	Criterion     string              `json:"criterion_text"`
	SkillID       string              `json:"skill_id"`
	SkillName     string              `json:"skill_name"`
	Current       *int                `json:"current"`
	Target        int                 `json:"target"`
	Delta         int                 `json:"delta"`
	Weight        float64             `json:"weight"`
	Fulfilment    float64             `json:"fulfilment"`
	Reason        readiness.GapReason `json:"reason"`
	Critical      bool                `json:"critical"`
	Required      bool                `json:"required"`
	BlocksReady   bool                `json:"blocks_ready"`
}

type ReadinessNotApplicable struct {
	RequirementID string `json:"requirement_id"`
	Criterion     string `json:"criterion_text"`
	SkillID       string `json:"skill_id"`
	SkillName     string `json:"skill_name"`
	Reason        string `json:"reason"`
}

type readinessRow struct {
	groupID, groupName       string
	groupWeight              float64
	skillID, skillName       string
	skillWeight              float64
	requirementID, criterion string
	weight                   float64
	required, critical       bool
	score                    *int
	status                   ItemStatus
	naReason                 string
	criterionChanged         bool
}

// GetReadiness reads the owner's target-level requirements and optional snapshot
// in one transaction. A nil passing score uses the default for the matrix scale.
func (s *Repository) GetReadiness(ctx context.Context, owner, trackID uuid.UUID, period Period, passingScore *int) (ReadinessReport, error) {
	var report ReadinessReport
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		track, err := findTrack(ctx, tx, owner, trackID, false)
		if err != nil {
			return err
		}
		var maxLevel int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM levels WHERE matrix_version_id = $1", track.VersionID).Scan(&maxLevel); err != nil {
			return err
		}
		passing := min(readiness.DefaultPassingScore, maxLevel)
		if passingScore != nil {
			passing = *passingScore
		}
		if passing < 1 || passing > min(maxLevel, 4) {
			return ErrInvalidPassingScore
		}
		var assessmentID uuid.UUID
		var kind, status string
		err = selectedAssessment(ctx, tx, track.ID, period).Scan(&assessmentID, &kind, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := readReadinessRows(ctx, tx, track, assessmentID)
		if err != nil {
			return err
		}
		report, err = evaluateReadiness(rows, maxLevel, passing)
		return err
	})
	return report, err
}

func readReadinessRows(ctx context.Context, tx pgx.Tx, track Track, assessmentID uuid.UUID) ([]readinessRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT g.id::text, g.name, g.weight, COALESCE(ms.skill_id::text, ''),
		       COALESCE(s.name, ''), COALESCE(ms.weight, 0), COALESCE(r.id::text, ''),
		       COALESCE(r.description, ''), COALESCE(r.weight, 0), COALESCE(r.required, false),
		       COALESCE(r.critical, false), ai.score, COALESCE(ai.status, 'unassessed'),
		       COALESCE(ai.na_reason, ''), ai.requirement_id IS NOT NULL AND ai.criterion_text <> r.description
		FROM competency_groups g
		LEFT JOIN matrix_skills ms ON ms.matrix_version_id = g.matrix_version_id AND ms.group_id = g.id AND ms.active
		LEFT JOIN skills s ON s.id = ms.skill_id
		LEFT JOIN level_requirements r ON r.matrix_version_id = ms.matrix_version_id
		  AND r.matrix_skill_id = ms.id AND r.level_id = $2
		LEFT JOIN assessment_items ai ON ai.assessment_id = $3 AND ai.requirement_id = r.id
		WHERE g.matrix_version_id = $1
		ORDER BY g.position, ms.position, r.id`, track.VersionID, track.TargetLevelID, assessmentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (readinessRow, error) {
		var item readinessRow
		err := row.Scan(&item.groupID, &item.groupName, &item.groupWeight, &item.skillID, &item.skillName,
			&item.skillWeight, &item.requirementID, &item.criterion, &item.weight, &item.required,
			&item.critical, &item.score, &item.status, &item.naReason, &item.criterionChanged)
		return item, err
	})
}

func evaluateReadiness(rows []readinessRow, maxLevel, passing int) (ReadinessReport, error) {
	var input readiness.Input
	items := make(map[string]readinessRow)
	groupNames := make(map[string]string)
	for _, row := range rows {
		if len(input.Groups) == 0 || input.Groups[len(input.Groups)-1].ID != row.groupID {
			input.Groups = append(input.Groups, readiness.Group{ID: row.groupID, Weight: row.groupWeight})
			groupNames[row.groupID] = row.groupName
		}
		if row.requirementID == "" {
			continue
		}
		group := &input.Groups[len(input.Groups)-1]
		if len(group.Skills) == 0 || group.Skills[len(group.Skills)-1].ID != row.skillID {
			group.Skills = append(group.Skills, readiness.Skill{ID: row.skillID, Weight: row.skillWeight})
		}
		skill := &group.Skills[len(group.Skills)-1]
		requirement, err := row.requirement(maxLevel, passing)
		if err != nil {
			return ReadinessReport{}, err
		}
		skill.Requirements = append(skill.Requirements, requirement)
		items[row.requirementID] = row
	}
	policy, err := readiness.NewWeighted(readiness.DefaultThreshold)
	if err != nil {
		return ReadinessReport{}, err
	}
	result, err := policy.Evaluate(input)
	if err != nil {
		return ReadinessReport{}, err
	}
	report := ReadinessReport{
		Percent: result.Percent, Status: result.Status, PassingScore: passing,
		Groups: make([]ReadinessGroup, 0, len(result.Groups)), Gaps: make([]ReadinessGap, 0, len(result.Gaps)),
		CriticalNotApplicable: make([]ReadinessNotApplicable, 0, len(result.CriticalNotApplicable)),
	}
	for _, group := range result.Groups {
		report.Groups = append(report.Groups, ReadinessGroup{ID: group.ID, Name: groupNames[group.ID], Weight: group.Weight, Percent: group.Percent})
	}
	for _, gap := range result.Gaps {
		item := items[gap.RequirementID]
		current, delta := (*int)(nil), passing
		if gap.Reason == readiness.GapPartial && item.score != nil {
			current, delta = item.score, passing-*item.score
		}
		report.Gaps = append(report.Gaps, ReadinessGap{
			RequirementID: gap.RequirementID, Criterion: item.criterion, SkillID: gap.SkillID, SkillName: item.skillName,
			Current: current, Target: passing, Delta: delta, Weight: item.weight, Fulfilment: gap.Fulfilment,
			Reason: gap.Reason, Critical: gap.Critical, Required: gap.Required, BlocksReady: gap.BlocksReady,
		})
	}
	sort.SliceStable(report.Gaps, func(i, j int) bool { return report.Gaps[i].Delta > report.Gaps[j].Delta })
	for _, excluded := range result.CriticalNotApplicable {
		item := items[excluded.RequirementID]
		report.CriticalNotApplicable = append(report.CriticalNotApplicable, ReadinessNotApplicable{
			RequirementID: excluded.RequirementID, Criterion: item.criterion, SkillID: excluded.SkillID,
			SkillName: item.skillName, Reason: excluded.Reason,
		})
	}
	return report, nil
}

func (r readinessRow) requirement(maxLevel, passing int) (readiness.Requirement, error) {
	req := readiness.Requirement{ID: r.requirementID, Weight: r.weight, Required: r.required, Critical: r.critical, NAReason: r.naReason}
	switch {
	case r.status == ItemUnassessed && r.score == nil && r.naReason == "":
		req.State = readiness.StateNotAssessed
	case r.criterionChanged:
		req.State = readiness.StateNeedsReview
	case r.status == ItemNotApplicable && r.score == nil && strings.TrimSpace(r.naReason) != "":
		req.State = readiness.StateNotApplicable
	case r.status == ItemScored && r.naReason == "" && r.score != nil && *r.score >= 0 && *r.score <= maxLevel:
		req.State = readiness.StateAssessed
		// The report supports larger matrices. Scores above the policy scale are already fully met.
		fulfilment, err := readiness.Fulfilment(min(*r.score, 4), passing)
		if err != nil {
			return req, err
		}
		req.Fulfilment = fulfilment
	default:
		req.State = readiness.StateNeedsReview
	}
	return req, nil
}
