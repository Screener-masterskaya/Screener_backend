// Package evidence stores facts of work that back up skill assessments (#59).
//
// Statuses and transitions follow docs/design/evidence-assessment-lifecycle.md, § 1:
// a manual fact is accepted at once, an imported one waits as suggested for the
// owner's decision, and rejected is terminal. Every change of a fact is written to
// audit_logs in the same transaction.
//
// A link starts as a match (a proposal with reason, proposer and, for an agent,
// confidence). Confirming the match creates the link; the match itself is never
// changed, so editing a fact keeps who proposed what (lifecycle, § 2).
package evidence

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrNotFound means the fact does not exist or belongs to another user;
	// the two cases are not told apart, so foreign IDs are not disclosed.
	ErrNotFound = errors.New("evidence not found")
	// ErrInvalid means the input breaks a rule of the fact or its links.
	ErrInvalid = errors.New("evidence is invalid")
	// ErrTransition means the action is not allowed from the current status.
	ErrTransition = errors.New("status transition is not allowed")
	// ErrInUse means the fact is referenced by a submitted assessment and cannot be deleted.
	ErrInUse = errors.New("evidence is used in a submitted assessment")
)

// Status is the state of a fact in its lifecycle.
type Status string

const (
	StatusSuggested Status = "suggested"
	StatusAccepted  Status = "accepted"
	StatusEdited    Status = "edited"
	StatusRejected  Status = "rejected"
)

// Deletable tells whether the fact may be deleted: only a suggestion nobody has
// accepted yet, such as junk from an agent. Accepted, edited and rejected facts are
// never deleted, only withdrawn to rejected, so history and audit stay. A fact used
// in an assessment is never suggested, so it is protected by this rule.
func (s Status) Deletable() bool {
	return s == StatusSuggested
}

// UsableForAssessment tells whether the fact may justify a new assessment:
// suggested and rejected facts may not (lifecycle, § 1).
func (s Status) UsableForAssessment() bool {
	return s == StatusAccepted || s == StatusEdited
}

// Action is what the owner does with a fact.
type Action string

const (
	// ActionAccept accepts a suggested fact as is.
	ActionAccept Action = "accept"
	// ActionEdit changes the fact; on a suggested fact it means "accept with changes".
	ActionEdit Action = "edit"
	// ActionReject declines a suggested fact.
	ActionReject Action = "reject"
	// ActionWithdraw takes back an accepted or edited fact.
	ActionWithdraw Action = "withdraw"
)

// transitions is the full state machine; anything not listed is forbidden.
// rejected has no way out.
var transitions = map[Status]map[Action]Status{
	StatusSuggested: {ActionAccept: StatusAccepted, ActionEdit: StatusEdited, ActionReject: StatusRejected},
	StatusAccepted:  {ActionEdit: StatusEdited, ActionWithdraw: StatusRejected},
	StatusEdited:    {ActionEdit: StatusEdited, ActionWithdraw: StatusRejected},
}

// Next returns the status after the action or ErrTransition.
func Next(from Status, action Action) (Status, error) {
	to, ok := transitions[from][action]
	if !ok {
		return "", fmt.Errorf("%w: %s from %s", ErrTransition, action, from)
	}
	return to, nil
}

// externalIDPattern is ExternalID of api/openapi.yaml: "<source>:<id>".
var externalIDPattern = regexp.MustCompile(`^([a-z][a-z0-9_]*):.+$`)

// SourceManual is the source of a fact created by hand.
const SourceManual = "manual"

// sources are the allowed values of Evidence.Source (ТЗ, п. 16).
var sources = map[string]bool{
	SourceManual: true, "github": true, "gitlab": true, "jira": true, "confluence": true,
	"linear": true, "ai_import": true, "api": true, "other": true,
}

// Fields are the parts of a fact its owner may change.
type Fields struct {
	Title       string
	Description *string
	FactTypeID  uuid.UUID
	PeriodFrom  time.Time
	PeriodTo    time.Time
	SourceURL   *string
}

// NewEvidence is a fact to create by hand.
type NewEvidence struct {
	Fields
	Source     string  // empty means manual
	ExternalID *string // optional stable ID like "github:org/repo:pr:123"
	Links      []LinkInput
}

// LinkInput links a fact to a skill, to a requirement of a track, or to both.
// The owner's link becomes a match without confidence that is confirmed at once.
type LinkInput struct {
	SkillID       *uuid.UUID
	RequirementID *uuid.UUID
	TrackID       *uuid.UUID // user_matrix of the requirement; required with RequirementID
	// OverrideID and OverrideRevision name the edited criterion of a Personal Override;
	// both empty means the original criterion.
	OverrideID       *uuid.UUID
	OverrideRevision *int
	Reason           string
	Confidence       *float64 // agents only; a manual link has none
}

// Match is a stored proposal to link a fact. It never changes.
type Match struct {
	ID               uuid.UUID
	SkillID          *uuid.UUID
	SkillName        *string
	RequirementID    *uuid.UUID
	TrackID          *uuid.UUID
	VersionID        *uuid.UUID
	Criterion        *string
	OverrideID       *uuid.UUID
	OverrideRevision *int
	Confidence       *float64
	Reason           string
	ProposedBy       uuid.UUID
	CreatedAt        time.Time
}

// SkillLink is a confirmed link to a dictionary skill.
type SkillLink struct {
	SkillID   uuid.UUID
	SkillName string
	MatchID   uuid.UUID // the proposal this link confirmed
	CreatedBy uuid.UUID
}

// RequirementLink is a confirmed link to a requirement of a fixed matrix version.
type RequirementLink struct {
	RequirementID    uuid.UUID
	TrackID          uuid.UUID
	VersionID        uuid.UUID
	SkillID          uuid.UUID
	SkillName        string
	Criterion        string // the requirement text when the match was made
	OverrideID       *uuid.UUID
	OverrideRevision *int
	MatchID          uuid.UUID
	CreatedBy        uuid.UUID
}

// Evidence is a stored fact with its links.
type Evidence struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	CreatedBy uuid.UUID
	Fields
	FactTypeName string
	Source       string
	ExternalID   *string
	Status       Status
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Matches      []Match
	Skills       []SkillLink
	Requirements []RequirementLink
}

func (f Fields) validate() []string {
	var problems []string
	if strings.TrimSpace(f.Title) == "" {
		problems = append(problems, "title is required")
	}
	if f.FactTypeID == uuid.Nil {
		problems = append(problems, "fact_type_id is required")
	}
	if f.PeriodFrom.IsZero() || f.PeriodTo.IsZero() {
		problems = append(problems, "period_from and period_to are required")
	} else if f.PeriodTo.Before(f.PeriodFrom) {
		problems = append(problems, "period_from must not be after period_to")
	}
	if f.SourceURL != nil && !isWebURL(*f.SourceURL) {
		problems = append(problems, "source_url must be an absolute http or https URL")
	}
	return problems
}

// isWebURL accepts only absolute http(s) links: the UI shows source_url as a link,
// so schemes like javascript: must not get through.
func isWebURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// validateManual checks a fact created by its owner.
func (n NewEvidence) validateManual() error {
	problems := n.Fields.validate()
	if n.Source != "" && !sources[n.Source] {
		problems = append(problems, fmt.Sprintf("unknown source %q", n.Source))
	}
	if n.ExternalID != nil {
		source := n.Source
		if source == "" {
			source = SourceManual
		}
		// The source is part of the canonical external_id (api-conventions.md, § 4).
		m := externalIDPattern.FindStringSubmatch(*n.ExternalID)
		switch {
		case strings.TrimSpace(*n.ExternalID) == "":
			problems = append(problems, "external_id must not be empty when set")
		case m == nil:
			problems = append(problems, "external_id must look like <source>:<id>")
		case m[1] != source:
			problems = append(problems, fmt.Sprintf("external_id prefix %q must match source %q", m[1], source))
		}
	}
	if len(n.Links) == 0 {
		problems = append(problems, "at least one link to a skill or a requirement is required")
	}
	for i, l := range n.Links {
		for _, p := range l.validateManual() {
			problems = append(problems, fmt.Sprintf("links[%d]: %s", i, p))
		}
	}
	return invalid(problems)
}

func (l LinkInput) validateManual() []string {
	var problems []string
	if l.SkillID == nil && l.RequirementID == nil {
		problems = append(problems, "a skill or a requirement is required")
	}
	if l.RequirementID != nil && l.TrackID == nil {
		problems = append(problems, "track_id is required with requirement_id")
	}
	if l.RequirementID == nil && l.TrackID != nil {
		problems = append(problems, "track_id is only allowed with requirement_id")
	}
	if strings.TrimSpace(l.Reason) == "" {
		problems = append(problems, "reason is required")
	}
	if (l.OverrideID == nil) != (l.OverrideRevision == nil) {
		problems = append(problems, "override_id and override_revision go together")
	}
	if l.OverrideRevision != nil && *l.OverrideRevision < 1 {
		problems = append(problems, "override_revision must be at least 1")
	}
	if l.OverrideID != nil && l.RequirementID == nil {
		problems = append(problems, "an override is only allowed with requirement_id")
	}
	if l.Confidence != nil {
		problems = append(problems, "confidence is set only by an agent")
	}
	return problems
}

func invalid(problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalid, strings.Join(problems, "; "))
}
