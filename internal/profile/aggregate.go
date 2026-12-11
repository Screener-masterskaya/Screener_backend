// Package profile calculates the competency profile for one matrix version.
package profile

import "github.com/google/uuid"

// Requirement contains a target level and an optional score from the selected report.
// A nil score means the requirement has not been scored. Zero is a recorded score.
type Requirement struct {
	LevelOrder int
	Score      *int
}

type Group struct {
	ID           uuid.UUID
	Name         string
	Requirements []Requirement
}

type GroupResult struct {
	ID      uuid.UUID
	Name    string
	Current float64
	Target  float64
}

type Profile struct {
	MaxLevel int
	Groups   []GroupResult
}

// Aggregate takes the level count and ordered groups of the selected matrix version.
// The caller supplies one row per applicable requirement, including unanswered ones.
// Both scores and level orders are on that version's scale.
func Aggregate(levelCount int, groups []Group) Profile {
	result := Profile{MaxLevel: levelCount, Groups: make([]GroupResult, 0, len(groups))}
	for _, group := range groups {
		out := GroupResult{ID: group.ID, Name: group.Name}
		scored := 0
		for _, req := range group.Requirements {
			out.Target += float64(req.LevelOrder)
			if req.Score != nil {
				out.Current += float64(*req.Score)
				scored++
			}
		}
		if scored > 0 {
			out.Current /= float64(scored)
		}
		if len(group.Requirements) > 0 {
			out.Target /= float64(len(group.Requirements))
		}
		result.Groups = append(result.Groups, out)
	}
	return result
}
