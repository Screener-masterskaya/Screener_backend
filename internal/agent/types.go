// Package agent implements the external AI Agent API business logic,
// idempotency handling, and PostgreSQL storage.
package agent

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Domain and storage sentinel errors returned by the Agent API service.
var (
	ErrTrackNotFound           = errors.New("track not found")
	ErrMultipleTracks          = errors.New("multiple active tracks")
	ErrInvalidCursor           = errors.New("invalid cursor")
	ErrIdempotencyKeyReused    = errors.New("idempotency key reused with different request")
	ErrIdempotencyInProgress   = errors.New("idempotency key is currently in progress")
	ErrAgentOwnerNotFound      = errors.New("agent owner user not found")
	ErrEvidenceStorageNotReady = errors.New("evidence tables are not migrated yet")
)

// MultipleTracksError is returned when the user has more than one active track
// and did not specify user_matrix_id.
type MultipleTracksError struct {
	Tracks []TrackChoice
}

func (e *MultipleTracksError) Error() string {
	return ErrMultipleTracks.Error()
}

func (e *MultipleTracksError) Unwrap() error {
	return ErrMultipleTracks
}

// TrackChoice describes an active track returned in 422 available_tracks.
type TrackChoice struct {
	ID               uuid.UUID
	MatrixName       string
	CurrentLevelName string
	TargetLevelName  string
}

// GrowthContextQuery holds filters and pagination for loading a track's growth context.
type GrowthContextQuery struct {
	OwnerUserID  uuid.UUID
	UserMatrixID *uuid.UUID
	Period       *Period
	Limit        int
	Cursor       *EvidenceCursor
	// ResolveCursor decodes and verifies an opaque cursor against the effective resolvedTrackID
	// before loading evidence, returning ErrInvalidCursor when filters do not match.
	ResolveCursor func(resolvedTrackID uuid.UUID) (*EvidenceCursor, error)
}

// Period represents a calendar quarter and its inclusive date boundaries.
type Period struct {
	Quarter string
	From    time.Time
	To      time.Time
}

// EvidenceCursor points after the last evidence item of a page (created_at DESC, id DESC).
type EvidenceCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// GrowthContext contains a track's pinned matrix version, levels, competencies,
// requirements, skills, signals, fact types, and a page of existing user evidence.
type GrowthContext struct {
	User          User
	UserMatrixID  uuid.UUID
	Matrix        Matrix
	MatrixVersion MatrixVersion
	CurrentLevel  Level
	TargetLevel   Level
	Competencies  []Competency
	Requirements  []Requirement
	Skills        []Skill
	Signals       []Signal
	FactTypes     []FactType
	Evidence      EvidencePage
}

// User identifies the token owner in GrowthContext.
type User struct {
	ID          uuid.UUID
	DisplayName string
}

// Matrix describes the competency matrix of the selected track.
type Matrix struct {
	ID          uuid.UUID
	Name        string
	Description *string
}

// MatrixVersion identifies the matrix revision pinned to the selected track.
type MatrixVersion struct {
	ID        uuid.UUID
	VersionNo int
	Status    string
}

// Level describes the current or target level of the track.
type Level struct {
	ID          uuid.UUID
	Key         string
	Name        string
	Description *string
	Order       int
}

// Competency describes a competency group in the pinned matrix version.
type Competency struct {
	ID     uuid.UUID
	Name   string
	Weight float64
	Order  int
}

// Skill describes a skill included in the pinned matrix version.
type Skill struct {
	ID          uuid.UUID
	Key         string
	Name        string
	Description *string
	Scope       string
	GroupID     uuid.UUID
	Active      bool
}

// Requirement describes a level requirement with its effective criterion text and override revision.
type Requirement struct {
	ID               uuid.UUID
	SkillID          uuid.UUID
	LevelID          uuid.UUID
	Description      string
	CriterionText    string
	OverrideID       *uuid.UUID
	OverrideRevision *int
	Required         bool
	Critical         bool
	Weight           float64
}

// Signal describes an observable indicator of a skill.
type Signal struct {
	ID          uuid.UUID
	SkillID     uuid.UUID
	Description string
}

// FactType describes an entry in the fact_types dictionary.
type FactType struct {
	Key  string
	Name string
}

// EvidencePage holds one keyset-paginated page of user evidence.
type EvidencePage struct {
	Items      []Evidence
	NextCursor *EvidenceCursor
}

// Evidence represents an existing user evidence record returned in growth-context.
type Evidence struct {
	ID          uuid.UUID
	ExternalID  *string
	Title       string
	Description *string
	FactType    string
	Period      *string
	PeriodFrom  time.Time
	PeriodTo    time.Time
	Source      string
	SourceURL   *string
	Status      string
	CreatedAt   time.Time
}

// Store defines the persistence operations required by the Agent API service.
type Store interface {
	ResolveOwner(ctx context.Context, configuredID uuid.UUID) (uuid.UUID, error)
	ListActiveTracks(ctx context.Context, userID uuid.UUID) ([]TrackChoice, error)
	LoadGrowthContext(ctx context.Context, query GrowthContextQuery) (GrowthContext, error)
	LoadTrackValidationContext(ctx context.Context, userID, trackID uuid.UUID) (TrackValidationContext, error)
	FactTypeExists(ctx context.Context, key string) (bool, error)
	FindEvidenceByExternalID(ctx context.Context, userID uuid.UUID, externalID string) (uuid.UUID, bool, error)
	// CreateEvidence inserts a suggested evidence item with its matches, returning (id, true, nil)
	// when newly created or (existingID, false, nil) when a concurrent insert already stored external_id.
	CreateEvidence(ctx context.Context, input CreateEvidenceInput) (uuid.UUID, bool, error)
}

// TrackValidationContext caches a track's matrix version, skills, and requirements during batch validation.
type TrackValidationContext struct {
	UserMatrixID    uuid.UUID
	MatrixVersionID uuid.UUID
	SkillsByID      map[uuid.UUID]Skill
	SkillsByKey     map[string][]Skill
	Requirements    map[uuid.UUID]Requirement
}

// CreateEvidenceInput holds a validated evidence item and its proposed matches for persistence.
type CreateEvidenceInput struct {
	UserID      uuid.UUID
	ExternalID  string
	Title       string
	Description *string
	FactType    string
	PeriodFrom  time.Time
	PeriodTo    time.Time
	Source      string
	SourceURL   *string
	Matches     []CreateMatchInput
}

// CreateMatchInput holds a validated proposed match for evidence_match.
// When RequirementID is set, MatrixVersionID, UserMatrixID, and CriterionText must also be set.
// When RequirementID is nil (skill-only match), MatrixVersionID, UserMatrixID, CriterionText,
// OverrideID, and OverrideRev must all be nil.
type CreateMatchInput struct {
	SkillID         *uuid.UUID
	RequirementID   *uuid.UUID
	MatrixVersionID *uuid.UUID
	UserMatrixID    *uuid.UUID
	CriterionText   *string
	OverrideID      *uuid.UUID
	OverrideRev     *int
	Confidence      float64
	Reason          string
}

// IdempotencyStore persists idempotency keys for 24h to replay or reject duplicate batch calls.
type IdempotencyStore interface {
	Acquire(ctx context.Context, ownerID uuid.UUID, key, fingerprint string, ttl time.Duration) (IdempotencyAcquireResult, error)
	Complete(ctx context.Context, ownerID uuid.UUID, key string, status int, body []byte) error
	Release(ctx context.Context, ownerID uuid.UUID, key string) error
}

// IdempotencyState reports whether an idempotency key was freshly claimed or matched a completed response.
type IdempotencyState int

const (
	IdempotencyAcquired IdempotencyState = iota
	IdempotencyReplay
)

// IdempotencyAcquireResult contains the outcome of claiming an Idempotency-Key.
type IdempotencyAcquireResult struct {
	State          IdempotencyState
	ResponseStatus int
	ResponseBody   []byte
}
