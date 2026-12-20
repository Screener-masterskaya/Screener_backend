package profile

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

// FromReport builds a profile in the order groups first appear in the report.
func FromReport(report assessment.Report) (Profile, error) {
	orders := make(map[uuid.UUID]int, len(report.Levels))
	for _, level := range report.Levels {
		orders[level.ID] = level.Score
	}

	var groups []Group
	indices := make(map[uuid.UUID]int)
	for _, item := range report.Items {
		order, ok := orders[item.LevelID]
		if !ok {
			return Profile{}, fmt.Errorf("profile: unknown level %s for requirement %s", item.LevelID, item.RequirementID)
		}

		i, exists := indices[item.GroupID]
		if !exists {
			i = len(groups)
			indices[item.GroupID] = i
			groups = append(groups, Group{ID: item.GroupID, Name: item.GroupName})
		}
		groups[i].Requirements = append(groups[i].Requirements, Requirement{
			LevelOrder: order,
			Score:      item.Score,
		})
	}
	return Aggregate(report.MaxLevel, groups), nil
}
