// Package readiness evaluates readiness for the requirements of a target level.
package readiness

import (
	"errors"
	"fmt"
	"strings"
)

const (
	DefaultThreshold    = 0.8
	DefaultPassingScore = 3
)

var ErrInvalidInput = errors.New("invalid readiness input")

type State string

const (
	StateAssessed      State = "assessed"
	StateNotAssessed   State = "not_assessed"
	StateNeedsReview   State = "needs_review"
	StateNotApplicable State = "not_applicable"
)

type Input struct{ Groups []Group }

type Group struct {
	ID     string
	Weight float64
	Skills []Skill
}

type Skill struct {
	ID           string
	Weight       float64
	Inactive     bool
	Requirements []Requirement
}

type Requirement struct {
	ID         string
	Weight     float64
	Required   bool
	Critical   bool
	State      State
	Fulfilment float64
	NAReason   string
}

type Status string

const (
	StatusReady           Status = "ready"
	StatusNotReady        Status = "not_ready"
	StatusNothingToAssess Status = "nothing_to_assess"
)

type GapReason string

const (
	GapPartial     GapReason = "partial"
	GapNotAssessed GapReason = "not_assessed"
	GapNeedsReview GapReason = "needs_review"
)

type Result struct {
	Percent               *float64
	Status                Status
	Groups                []GroupResult
	Gaps                  []Gap
	CriticalNotApplicable []NotApplicable
}

type GroupResult struct {
	ID      string
	Weight  float64
	Percent *float64
}

type Gap struct {
	RequirementID string
	SkillID       string
	Fulfilment    float64
	Reason        GapReason
	Critical      bool
	Required      bool
	BlocksReady   bool
}

type NotApplicable struct {
	RequirementID string
	SkillID       string
	Reason        string
}

type Policy interface {
	Evaluate(Input) (Result, error)
}

type Weighted struct {
	threshold float64
}

func NewWeighted(threshold float64) (*Weighted, error) {
	if !unitInterval(threshold) {
		return nil, fmt.Errorf("%w: threshold must be between 0 and 1", ErrInvalidInput)
	}
	return &Weighted{threshold: threshold}, nil
}

// Fulfilment converts a score on the policy's four-point scale to the unit interval.
func Fulfilment(score, passingScore int) (float64, error) {
	if score < 0 || score > 4 || passingScore < 1 || passingScore > 4 {
		return 0, fmt.Errorf("%w: score or passing score is out of range", ErrInvalidInput)
	}
	return min(1, float64(score)/float64(passingScore)), nil
}

func (w *Weighted) Evaluate(in Input) (Result, error) {
	if err := validate(in); err != nil {
		return Result{}, err
	}
	var result Result
	var total weightedMean
	for _, group := range in.Groups {
		var groupMean weightedMean
		for _, skill := range group.Skills {
			if skill.Inactive {
				continue
			}
			skillMean := result.evaluateSkill(skill)
			if skillPercent := skillMean.percent(); skillPercent != nil {
				groupMean.add(*skillPercent, skill.Weight)
			}
		}
		percent := groupMean.percent()
		result.Groups = append(result.Groups, GroupResult{ID: group.ID, Weight: group.Weight, Percent: percent})
		if percent != nil {
			total.add(*percent, group.Weight)
		}
	}
	result.Percent = total.percent()
	result.Status = w.status(result)
	return result, nil
}

func (r *Result) evaluateSkill(skill Skill) weightedMean {
	var mean weightedMean
	for _, req := range skill.Requirements {
		if req.State == StateNotApplicable {
			if req.Critical {
				r.CriticalNotApplicable = append(r.CriticalNotApplicable, NotApplicable{req.ID, skill.ID, req.NAReason})
			}
			continue
		}
		var fulfilment float64
		var reason GapReason
		switch req.State {
		case StateAssessed:
			fulfilment = req.Fulfilment
			reason = GapPartial
		case StateNotAssessed:
			reason = GapNotAssessed
		case StateNeedsReview:
			reason = GapNeedsReview
		}
		mean.add(fulfilment, req.Weight)
		if fulfilment < 1 {
			r.Gaps = append(r.Gaps, Gap{
				RequirementID: req.ID, SkillID: skill.ID, Fulfilment: fulfilment, Reason: reason,
				Critical: req.Critical, Required: req.Required, BlocksReady: req.Critical || (req.Required && fulfilment == 0),
			})
		}
	}
	return mean
}

func (w *Weighted) status(result Result) Status {
	for _, gap := range result.Gaps {
		if gap.BlocksReady {
			return StatusNotReady
		}
	}
	if result.Percent == nil {
		return StatusNothingToAssess
	}
	if *result.Percent+1e-9 >= w.threshold {
		return StatusReady
	}
	return StatusNotReady
}

type weightedMean struct{ sum, weight float64 }

func (m *weightedMean) add(value, weight float64) {
	m.sum += value * weight
	m.weight += weight
}

func (m weightedMean) percent() *float64 {
	if m.weight == 0 {
		return nil
	}
	value := m.sum / m.weight
	return &value
}

func unitInterval(v float64) bool { return v >= 0 && v <= 1 }

func validate(in Input) error {
	for _, group := range in.Groups {
		if !unitInterval(group.Weight) {
			return fmt.Errorf("%w: invalid weight for group %s", ErrInvalidInput, group.ID)
		}
		for _, skill := range group.Skills {
			if !unitInterval(skill.Weight) {
				return fmt.Errorf("%w: invalid weight for skill %s", ErrInvalidInput, skill.ID)
			}
			for _, req := range skill.Requirements {
				if !unitInterval(req.Weight) {
					return fmt.Errorf("%w: invalid weight for requirement %s", ErrInvalidInput, req.ID)
				}
				if err := validateState(req); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateState(req Requirement) error {
	switch req.State {
	case StateAssessed:
		if !unitInterval(req.Fulfilment) {
			return fmt.Errorf("%w: invalid fulfilment for requirement %s", ErrInvalidInput, req.ID)
		}
	case StateNotApplicable:
		if strings.TrimSpace(req.NAReason) == "" {
			return fmt.Errorf("%w: missing N/A reason for requirement %s", ErrInvalidInput, req.ID)
		}
	case StateNotAssessed, StateNeedsReview:
	default:
		return fmt.Errorf("%w: unknown state for requirement %s", ErrInvalidInput, req.ID)
	}
	return nil
}
