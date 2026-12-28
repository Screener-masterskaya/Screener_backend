// Package assessment stores draft self-assessments against a fixed matrix version.
package assessment

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotFound          = errors.New("track or assessment not found")
	ErrInvalidTrack      = errors.New("matrix version or levels are invalid")
	ErrInvalidItems      = errors.New("assessment items are invalid")
	ErrNotDraft          = errors.New("assessment is not a draft")
	ErrIncomplete        = errors.New("assessment has unassessed items")
	ErrEvidenceNotFound  = errors.New("evidence not found")
	ErrEvidenceNotUsable = errors.New("evidence is not usable for assessment")
)

type Period struct {
	From time.Time
	To   time.Time
}

// ParsePeriod accepts a quarter or a pair of inclusive ISO dates.
func ParsePeriod(quarter, from, to string) (Period, error) {
	if len(quarter) == 7 && quarter[4:6] == "-Q" && from == "" && to == "" {
		year, err := strconv.Atoi(quarter[:4])
		q := int(quarter[6] - '0')
		if err == nil && year >= 1 && q >= 1 && q <= 4 {
			start := time.Date(year, time.Month(3*q-2), 1, 0, 0, 0, 0, time.UTC)
			return Period{From: start, To: start.AddDate(0, 3, -1)}, nil
		}
	}
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if quarter != "" || startErr != nil || endErr != nil || start.Year() < 1 || end.Before(start) {
		return Period{}, fmt.Errorf("provide YYYY-Qn or inclusive period_from and period_to dates")
	}
	return Period{From: start, To: end}, nil
}

type Track struct {
	ID             uuid.UUID `json:"id"`
	VersionID      uuid.UUID `json:"matrix_version_id"`
	CurrentLevelID uuid.UUID `json:"current_level_id"`
	TargetLevelID  uuid.UUID `json:"target_level_id"`
}

type Level struct {
	ID    uuid.UUID `json:"id"`
	Key   string    `json:"key"`
	Name  string    `json:"name"`
	Score int       `json:"score"`
}

type ItemStatus string

const (
	ItemUnassessed    ItemStatus = "unassessed"
	ItemScored        ItemStatus = "scored"
	ItemNotApplicable ItemStatus = "not_applicable"
)

type Answer struct {
	RequirementID uuid.UUID  `json:"requirement_id"`
	Score         *int       `json:"score"`
	Comment       string     `json:"comment"`
	Status        ItemStatus `json:"status,omitempty"`
	NAReason      string     `json:"na_reason,omitempty"`
}

// ItemEvidence describes an evidence fact attached to an assessment item.
// For submitted assessments the fields reflect the captured evidence revision.
type ItemEvidence struct {
	EvidenceID  uuid.UUID  `json:"evidence_id"`
	RevisionID  *uuid.UUID `json:"evidence_revision_id,omitempty"`
	Revision    *int       `json:"revision,omitempty"`
	Title       string     `json:"title"`
	Description *string    `json:"description,omitempty"`
	FactTypeID  uuid.UUID  `json:"fact_type_id"`
	PeriodFrom  string     `json:"period_from"`
	PeriodTo    string     `json:"period_to"`
	Source      string     `json:"source"`
	SourceURL   *string    `json:"source_url,omitempty"`
	Status      string     `json:"status"`
}

type Item struct {
	Answer
	Criterion string         `json:"criterion_text"`
	GroupID   uuid.UUID      `json:"group_id"`
	GroupName string         `json:"group_name"`
	SkillID   uuid.UUID      `json:"skill_id"`
	SkillName string         `json:"skill_name"`
	LevelID   uuid.UUID      `json:"level_id"`
	Evidence  []ItemEvidence `json:"evidence"`
}

type Report struct {
	ID          uuid.UUID  `json:"id"`
	Track       Track      `json:"user_matrix"`
	Type        string     `json:"type"`
	Status      string     `json:"status"`
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	PeriodFrom  string     `json:"period_from"`
	PeriodTo    string     `json:"period_to"`
	Levels      []Level    `json:"levels"`
	MaxLevel    int        `json:"max_level"`
	Items       []Item     `json:"items"`
	Answered    int        `json:"answered"`
	Total       int        `json:"total"`
}

func validateAnswers(answers []Answer, maxLevel int) error {
	seen := make(map[uuid.UUID]struct{}, len(answers))
	for _, a := range answers {
		if a.RequirementID == uuid.Nil {
			return fmt.Errorf("%w: requirement_id is required", ErrInvalidItems)
		}
		if _, exists := seen[a.RequirementID]; exists {
			return fmt.Errorf("%w: repeated requirement_id", ErrInvalidItems)
		}
		seen[a.RequirementID] = struct{}{}
		if a.Score != nil && (*a.Score < 0 || *a.Score > maxLevel) {
			return fmt.Errorf("%w: score must be between 0 and %d", ErrInvalidItems, maxLevel)
		}
		reason := strings.TrimSpace(a.NAReason)
		switch a.Status {
		case "":
			if a.NAReason != "" {
				return fmt.Errorf("%w: na_reason requires not_applicable status", ErrInvalidItems)
			}
		case ItemUnassessed:
			if a.Score != nil || a.NAReason != "" {
				return fmt.Errorf("%w: unassessed item cannot have a score or na_reason", ErrInvalidItems)
			}
		case ItemScored:
			if a.Score == nil || a.NAReason != "" {
				return fmt.Errorf("%w: scored item requires a score without na_reason", ErrInvalidItems)
			}
		case ItemNotApplicable:
			if a.Score != nil || reason == "" {
				return fmt.Errorf("%w: not_applicable item requires na_reason without a score", ErrInvalidItems)
			}
		default:
			return fmt.Errorf("%w: unknown item status", ErrInvalidItems)
		}
	}
	return nil
}
