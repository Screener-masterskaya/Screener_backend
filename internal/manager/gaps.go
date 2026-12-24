package manager

import (
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

type SkillGap struct {
	SkillID   uuid.UUID
	SkillName string
	Current   *float64
	Target    int
	Delta     *float64
}

// SkillGaps compares the selected self-report with its own target level.
// As in the demo data acceptance test (#49), average only scored requirements
// of that level for each skill. The group profile (#47) uses all levels.
// Fully unscored skills appear with no current value or delta.
func SkillGaps(report assessment.Report) []SkillGap {
	var target int
	for _, level := range report.Levels {
		if level.ID == report.Track.TargetLevelID {
			target = level.Score
			break
		}
	}
	if target == 0 {
		return nil
	}

	type skill struct {
		name       string
		sum, count int
	}
	byID := make(map[uuid.UUID]*skill)
	var order []uuid.UUID
	for _, item := range report.Items {
		if item.LevelID != report.Track.TargetLevelID {
			continue
		}
		s := byID[item.SkillID]
		if s == nil {
			s = &skill{name: item.SkillName}
			byID[item.SkillID] = s
			order = append(order, item.SkillID)
		}
		if item.Score != nil {
			s.sum += *item.Score
			s.count++
		}
	}

	gaps := make([]SkillGap, 0, len(order))
	for _, id := range order {
		s := byID[id]
		gap := SkillGap{SkillID: id, SkillName: s.name, Target: target}
		if s.count > 0 {
			current := float64(s.sum) / float64(s.count)
			delta := float64(target) - current
			if delta <= 0 {
				continue
			}
			gap.Current, gap.Delta = &current, &delta
		}
		gaps = append(gaps, gap)
	}
	return gaps
}
