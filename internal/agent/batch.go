package agent

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

var (
	externalIDPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]*:.+$`)
	dictionaryKeyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	quarterPattern       = regexp.MustCompile(`^[0-9]{4}-Q[1-4]$`)
)

var validEvidenceSources = map[string]struct{}{
	"manual":     {},
	"github":     {},
	"gitlab":     {},
	"jira":       {},
	"confluence": {},
	"linear":     {},
	"ai_import":  {},
	"api":        {},
	"other":      {},
}

// BatchInput holds a parsed POST /api/v1/evidence/batch request envelope and per-item inputs.
type BatchInput struct {
	OwnerUserID  uuid.UUID
	Period       string
	UserMatrixID *uuid.UUID
	Items        []BatchItemInput
}

// BatchItemInput represents one element of EvidenceBatchRequest.items.
// DecodeErrors carries per-item JSON type/format errors collected before domain validation
// so that a malformed element becomes status="invalid" instead of failing the whole batch.
type BatchItemInput struct {
	ExternalID    string
	ExternalIDSet bool
	Title         string
	Description   *string
	FactType      string
	Source        string
	SourceURL     *string
	Matches       []BatchMatchInput
	MatchesSet    bool
	DecodeErrors  []BatchFieldError
}

// BatchMatchInput represents one proposed match inside an evidence batch item.
type BatchMatchInput struct {
	SkillKey            *string
	SkillID             *uuid.UUID
	RequirementID       *uuid.UUID
	OverrideIDSet       bool
	OverrideID          *uuid.UUID
	OverrideRevisionSet bool
	OverrideRevision    *int
	Confidence          *float64
	Reason              *string
}

// BatchFieldError describes a single validation failure on a request field path.
type BatchFieldError struct {
	Field   string
	Code    string
	Message string
}

// BatchItemResult holds the per-item outcome ("created", "duplicate", or "invalid").
type BatchItemResult struct {
	ExternalID *string
	Status     string
	EvidenceID *uuid.UUID
	Errors     []BatchFieldError
}

// BatchValidationError is returned when the batch envelope itself is invalid (422).
type BatchValidationError struct {
	Fields []BatchFieldError
}

func (e *BatchValidationError) Error() string {
	return "batch validation failed"
}

// ImportEvidenceBatch validates the batch envelope and processes each item independently.
func (s *Service) ImportEvidenceBatch(ctx context.Context, input BatchInput) ([]BatchItemResult, error) {
	if input.OwnerUserID == uuid.Nil {
		ownerID, err := s.ResolveOwner(ctx)
		if err != nil {
			return nil, err
		}
		input.OwnerUserID = ownerID
	}

	period, envelopeErrs := validateBatchEnvelope(input)
	if len(envelopeErrs) > 0 {
		return nil, &BatchValidationError{Fields: envelopeErrs}
	}

	var trackCtx *TrackValidationContext
	var trackErr error
	trackLoaded := false

	loadTrack := func() (*TrackValidationContext, error) {
		if trackLoaded {
			return trackCtx, trackErr
		}
		trackLoaded = true
		if input.UserMatrixID == nil {
			trackErr = ErrTrackNotFound
			return nil, trackErr
		}
		loaded, err := s.store.LoadTrackValidationContext(ctx, input.OwnerUserID, *input.UserMatrixID)
		if err != nil {
			trackErr = err
			return nil, err
		}
		trackCtx = &loaded
		return trackCtx, nil
	}

	factTypeCache := make(map[string]bool)
	results := make([]BatchItemResult, 0, len(input.Items))

	for idx, item := range input.Items {
		res, err := s.processBatchItem(ctx, idx, input.OwnerUserID, period, input.UserMatrixID, item, loadTrack, factTypeCache)
		if err != nil {
			return nil, err
		}
		results = append(results, res)
	}

	return results, nil
}

func validateBatchEnvelope(input BatchInput) (assessment.Period, []BatchFieldError) {
	var errs []BatchFieldError
	var period assessment.Period

	if !quarterPattern.MatchString(input.Period) {
		errs = append(errs, BatchFieldError{
			Field:   "period",
			Code:    "invalid_format",
			Message: "period must match YYYY-Q[1-4]",
		})
	} else {
		p, err := assessment.ParsePeriod(input.Period, "", "")
		if err != nil {
			errs = append(errs, BatchFieldError{
				Field:   "period",
				Code:    "invalid_format",
				Message: err.Error(),
			})
		} else {
			period = p
		}
	}

	if len(input.Items) == 0 {
		errs = append(errs, BatchFieldError{
			Field:   "items",
			Code:    "required",
			Message: "items must contain at least 1 element",
		})
	} else if len(input.Items) > 100 {
		errs = append(errs, BatchFieldError{
			Field:   "items",
			Code:    "too_many_items",
			Message: "items must not exceed 100 elements",
		})
	}

	return period, errs
}

func (s *Service) processBatchItem(
	ctx context.Context,
	itemIdx int,
	ownerID uuid.UUID,
	period assessment.Period,
	userMatrixID *uuid.UUID,
	item BatchItemInput,
	loadTrack func() (*TrackValidationContext, error),
	factTypeCache map[string]bool,
) (BatchItemResult, error) {
	itemPrefix := fmt.Sprintf("items[%d]", itemIdx)

	var extPtr *string
	if item.ExternalIDSet {
		ext := item.ExternalID
		extPtr = &ext
	}

	// If JSON decoding of this item already recorded type/format errors, check external_id first
	// and fail only this item.
	if len(item.DecodeErrors) > 0 {
		return BatchItemResult{
			ExternalID: extPtr,
			Status:     "invalid",
			Errors:     item.DecodeErrors,
		}, nil
	}

	if !item.ExternalIDSet || !externalIDPattern.MatchString(item.ExternalID) {
		return BatchItemResult{
			ExternalID: extPtr,
			Status:     "invalid",
			Errors: []BatchFieldError{{
				Field:   itemPrefix + ".external_id",
				Code:    "invalid_format",
				Message: "external_id must be a non-empty <source>:<id> string",
			}},
		}, nil
	}

	// Duplicate lookup runs immediately after external_id format verification so existing facts
	// (including ones tied to stale criteria or another track) return duplicate without re-checking matches.
	existingID, found, err := s.store.FindEvidenceByExternalID(ctx, ownerID, item.ExternalID)
	if err != nil {
		return BatchItemResult{}, err
	}
	if found {
		return BatchItemResult{
			ExternalID: extPtr,
			Status:     "duplicate",
			EvidenceID: &existingID,
		}, nil
	}

	var itemErrs []BatchFieldError

	if strings.TrimSpace(item.Title) == "" {
		itemErrs = append(itemErrs, BatchFieldError{
			Field:   itemPrefix + ".title",
			Code:    "required",
			Message: "title must not be empty",
		})
	}

	if _, ok := validEvidenceSources[item.Source]; !ok {
		itemErrs = append(itemErrs, BatchFieldError{
			Field:   itemPrefix + ".source",
			Code:    "invalid_value",
			Message: "unsupported evidence source",
		})
	} else {
		prefix, _, _ := strings.Cut(item.ExternalID, ":")
		if prefix != item.Source {
			itemErrs = append(itemErrs, BatchFieldError{
				Field:   itemPrefix + ".external_id",
				Code:    "source_mismatch",
				Message: "external_id prefix must match source",
			})
		}
	}

	if !dictionaryKeyPattern.MatchString(item.FactType) {
		itemErrs = append(itemErrs, BatchFieldError{
			Field:   itemPrefix + ".fact_type",
			Code:    "invalid_format",
			Message: "fact_type must be a valid dictionary key",
		})
	} else {
		exists, cached := factTypeCache[item.FactType]
		if !cached {
			exists, err = s.store.FactTypeExists(ctx, item.FactType)
			if err != nil {
				return BatchItemResult{}, err
			}
			factTypeCache[item.FactType] = exists
		}
		if !exists {
			itemErrs = append(itemErrs, BatchFieldError{
				Field:   itemPrefix + ".fact_type",
				Code:    "unknown_key",
				Message: fmt.Sprintf("fact type %q does not exist", item.FactType),
			})
		}
	}

	if item.SourceURL != nil {
		if !isValidSourceURL(*item.SourceURL) {
			itemErrs = append(itemErrs, BatchFieldError{
				Field:   itemPrefix + ".source_url",
				Code:    "invalid_format",
				Message: "source_url must be a valid URI",
			})
		}
	}

	if !item.MatchesSet {
		itemErrs = append(itemErrs, BatchFieldError{
			Field:   itemPrefix + ".matches",
			Code:    "required",
			Message: "matches array is required (use [] when there are no matches)",
		})
	}

	var createMatches []CreateMatchInput
	if item.MatchesSet && len(item.Matches) > 0 {
		tCtx, tErr := loadTrack()
		if tErr != nil {
			if errors.Is(tErr, ErrTrackNotFound) {
				itemErrs = append(itemErrs, BatchFieldError{
					Field:   itemPrefix + ".matches",
					Code:    "track_not_found",
					Message: "valid active user_matrix_id is required when matches are provided",
				})
			} else {
				return BatchItemResult{}, tErr
			}
		} else {
			seenSkillOnly := make(map[uuid.UUID]struct{}, len(item.Matches))
			seenReqs := make(map[uuid.UUID]struct{}, len(item.Matches))
			for i, m := range item.Matches {
				cm, mErrs := validateMatch(itemPrefix, i, m, tCtx, userMatrixID)
				itemErrs = append(itemErrs, mErrs...)
				if len(mErrs) > 0 {
					continue
				}
				if cm.RequirementID != nil {
					if _, dup := seenReqs[*cm.RequirementID]; dup {
						itemErrs = append(itemErrs, BatchFieldError{
							Field:   fmt.Sprintf("%s.matches[%d].requirement_id", itemPrefix, i),
							Code:    "duplicate_target",
							Message: "duplicate requirement_id in item matches",
						})
						continue
					}
					seenReqs[*cm.RequirementID] = struct{}{}
				} else if cm.SkillID != nil {
					if _, dup := seenSkillOnly[*cm.SkillID]; dup {
						itemErrs = append(itemErrs, BatchFieldError{
							Field:   fmt.Sprintf("%s.matches[%d]", itemPrefix, i),
							Code:    "duplicate_target",
							Message: "duplicate skill match in item matches",
						})
						continue
					}
					seenSkillOnly[*cm.SkillID] = struct{}{}
				}
				createMatches = append(createMatches, cm)
			}
		}
	}

	if len(itemErrs) > 0 {
		return BatchItemResult{
			ExternalID: extPtr,
			Status:     "invalid",
			Errors:     itemErrs,
		}, nil
	}

	storedID, created, err := s.store.CreateEvidence(ctx, CreateEvidenceInput{
		UserID:      ownerID,
		ExternalID:  item.ExternalID,
		Title:       strings.TrimSpace(item.Title),
		Description: item.Description,
		FactType:    item.FactType,
		PeriodFrom:  period.From,
		PeriodTo:    period.To,
		Source:      item.Source,
		SourceURL:   item.SourceURL,
		Matches:     createMatches,
	})
	if err != nil {
		return BatchItemResult{}, err
	}

	status := "created"
	if !created {
		status = "duplicate"
	}
	return BatchItemResult{
		ExternalID: extPtr,
		Status:     status,
		EvidenceID: &storedID,
	}, nil
}

func validateMatch(itemPrefix string, idx int, m BatchMatchInput, tCtx *TrackValidationContext, userMatrixID *uuid.UUID) (CreateMatchInput, []BatchFieldError) {
	prefix := fmt.Sprintf("%s.matches[%d]", itemPrefix, idx)
	var errs []BatchFieldError

	if m.Confidence == nil || *m.Confidence < 0 || *m.Confidence > 1 {
		errs = append(errs, BatchFieldError{
			Field:   prefix + ".confidence",
			Code:    "invalid_value",
			Message: "confidence must be between 0 and 1",
		})
	}
	if m.Reason == nil || strings.TrimSpace(*m.Reason) == "" {
		errs = append(errs, BatchFieldError{
			Field:   prefix + ".reason",
			Code:    "required",
			Message: "reason must not be empty",
		})
	}
	if m.RequirementID == nil && m.SkillKey == nil && m.SkillID == nil {
		errs = append(errs, BatchFieldError{
			Field:   prefix,
			Code:    "required",
			Message: "at least one of requirement_id, skill_key, or skill_id is required",
		})
		return CreateMatchInput{}, errs
	}

	var out CreateMatchInput
	if m.Confidence != nil {
		out.Confidence = *m.Confidence
	}
	if m.Reason != nil {
		out.Reason = strings.TrimSpace(*m.Reason)
	}

	if m.RequirementID != nil {
		if !m.OverrideIDSet || !m.OverrideRevisionSet {
			errs = append(errs, BatchFieldError{
				Field:   prefix,
				Code:    "required",
				Message: "override_id and override_revision must both be present when requirement_id is provided",
			})
			return CreateMatchInput{}, errs
		}
		if (m.OverrideID == nil) != (m.OverrideRevision == nil) {
			errs = append(errs, BatchFieldError{
				Field:   prefix,
				Code:    "invalid_value",
				Message: "override_id and override_revision must either both be null or both be set",
			})
			return CreateMatchInput{}, errs
		}
		if m.OverrideRevision != nil && *m.OverrideRevision < 1 {
			errs = append(errs, BatchFieldError{
				Field:   prefix + ".override_revision",
				Code:    "invalid_value",
				Message: "override_revision must be >= 1",
			})
			return CreateMatchInput{}, errs
		}

		req, ok := tCtx.Requirements[*m.RequirementID]
		if !ok {
			errs = append(errs, BatchFieldError{
				Field:   prefix + ".requirement_id",
				Code:    "not_found",
				Message: "requirement does not belong to the track",
			})
			return CreateMatchInput{}, errs
		}

		if !equalUUIDPtr(req.OverrideID, m.OverrideID) || !equalIntPtr(req.OverrideRevision, m.OverrideRevision) {
			errs = append(errs, BatchFieldError{
				Field:   prefix,
				Code:    "stale_criterion",
				Message: "criterion override revision does not match current growth-context",
			})
			return CreateMatchInput{}, errs
		}

		reqID := req.ID
		skillID := req.SkillID
		verID := tCtx.MatrixVersionID
		trackID := *userMatrixID
		crit := req.CriterionText
		out.RequirementID = &reqID
		out.SkillID = &skillID
		out.MatrixVersionID = &verID
		out.UserMatrixID = &trackID
		out.CriterionText = &crit
		out.OverrideID = m.OverrideID
		out.OverrideRev = m.OverrideRevision

		if m.SkillID != nil && *m.SkillID != req.SkillID {
			errs = append(errs, BatchFieldError{
				Field:   prefix + ".skill_id",
				Code:    "invalid_value",
				Message: "skill_id does not match the requirement's skill",
			})
		}
		if m.SkillKey != nil {
			sk, exists := tCtx.SkillsByID[req.SkillID]
			if !exists || sk.Key != *m.SkillKey {
				errs = append(errs, BatchFieldError{
					Field:   prefix + ".skill_key",
					Code:    "invalid_value",
					Message: "skill_key does not match the requirement's skill",
				})
			}
		}
		return out, errs
	}

	// Skill-only match: override_id / override_revision are not allowed without requirement_id.
	if m.OverrideID != nil || m.OverrideRevision != nil {
		errs = append(errs, BatchFieldError{
			Field:   prefix,
			Code:    "invalid_value",
			Message: "override_id and override_revision are only allowed with requirement_id",
		})
	}

	var resolvedSkill *Skill
	if m.SkillID != nil {
		sk, ok := tCtx.SkillsByID[*m.SkillID]
		if !ok {
			errs = append(errs, BatchFieldError{
				Field:   prefix + ".skill_id",
				Code:    "not_found",
				Message: "skill_id does not belong to the track",
			})
		} else {
			resolvedSkill = &sk
		}
	}
	if m.SkillKey != nil {
		matches := tCtx.SkillsByKey[*m.SkillKey]
		switch len(matches) {
		case 0:
			errs = append(errs, BatchFieldError{
				Field:   prefix + ".skill_key",
				Code:    "not_found",
				Message: "skill_key does not belong to the track",
			})
		case 1:
			if resolvedSkill != nil && resolvedSkill.ID != matches[0].ID {
				errs = append(errs, BatchFieldError{
					Field:   prefix + ".skill_key",
					Code:    "invalid_value",
					Message: "skill_key does not match skill_id",
				})
			} else if resolvedSkill == nil {
				sk := matches[0]
				resolvedSkill = &sk
			}
		default:
			if resolvedSkill == nil {
				errs = append(errs, BatchFieldError{
					Field:   prefix + ".skill_key",
					Code:    "ambiguous_skill_key",
					Message: "skill_key matches multiple skills in this version; provide skill_id",
				})
			} else if resolvedSkill.Key != *m.SkillKey {
				errs = append(errs, BatchFieldError{
					Field:   prefix + ".skill_key",
					Code:    "invalid_value",
					Message: "skill_key does not match skill_id",
				})
			}
		}
	}

	if resolvedSkill != nil && len(errs) == 0 {
		id := resolvedSkill.ID
		out.SkillID = &id
	}
	return out, errs
}

func isValidSourceURL(raw string) bool {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil {
		return false
	}
	return u.Scheme != "" && u.Host != ""
}

func equalUUIDPtr(a, b *uuid.UUID) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func equalIntPtr(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
