package api

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/agent"
	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
)

// GrowthContext matches the OpenAPI GrowthContext schema (without readiness or gaps).
type GrowthContext struct {
	User          ContextUser          `json:"user"`
	UserMatrixID  uuid.UUID            `json:"user_matrix_id"`
	Matrix        ContextMatrix        `json:"matrix"`
	MatrixVersion ContextMatrixVersion `json:"matrix_version"`
	CurrentLevel  ContextLevel         `json:"current_level"`
	TargetLevel   ContextLevel         `json:"target_level"`
	Competencies  []Competency         `json:"competencies"`
	Requirements  []ContextRequirement `json:"requirements"`
	Skills        []ContextSkill       `json:"skills"`
	Signals       []ContextSignal      `json:"signals"`
	FactTypes     []ContextFactType    `json:"fact_types"`
	Evidence      EvidencePage         `json:"evidence"`
}

// ContextUser identifies the token owner in GrowthContext.
type ContextUser struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
}

// ContextMatrix describes the competency matrix in GrowthContext.
type ContextMatrix struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
}

// ContextMatrixVersion identifies the pinned matrix version in GrowthContext.
type ContextMatrixVersion struct {
	ID        uuid.UUID `json:"id"`
	VersionNo int       `json:"version_no"`
	Status    string    `json:"status"`
}

// ContextLevel describes a level in GrowthContext.
type ContextLevel struct {
	ID          uuid.UUID `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	Order       int       `json:"order"`
}

// Competency describes a competency group in GrowthContext.
type Competency struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Weight float64   `json:"weight"`
	Order  int       `json:"order"`
}

// ContextSkill describes a matrix skill in GrowthContext.
type ContextSkill struct {
	ID          uuid.UUID `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description *string   `json:"description"`
	Scope       string    `json:"scope"`
	GroupID     uuid.UUID `json:"group_id"`
	Active      bool      `json:"active"`
}

// ContextRequirement describes a level requirement and its effective criterion in GrowthContext.
type ContextRequirement struct {
	ID               uuid.UUID  `json:"id"`
	SkillID          uuid.UUID  `json:"skill_id"`
	LevelID          uuid.UUID  `json:"level_id"`
	Description      string     `json:"description"`
	CriterionText    string     `json:"criterion_text"`
	OverrideID       *uuid.UUID `json:"override_id"`
	OverrideRevision *int       `json:"override_revision"`
	Required         bool       `json:"required"`
	Critical         bool       `json:"critical"`
	Weight           float64    `json:"weight"`
}

// ContextSignal describes a skill signal in GrowthContext.
type ContextSignal struct {
	ID          uuid.UUID `json:"id"`
	SkillID     uuid.UUID `json:"skill_id"`
	Description string    `json:"description"`
}

// ContextFactType describes a fact type dictionary entry in GrowthContext.
type ContextFactType struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// EvidencePage represents a cursor-paginated page of existing user evidence.
type EvidencePage struct {
	Items      []ContextEvidence `json:"items"`
	NextCursor *string           `json:"next_cursor"`
}

// ContextEvidence represents one existing evidence item in GrowthContext.
type ContextEvidence struct {
	ID          uuid.UUID `json:"id"`
	ExternalID  *string   `json:"external_id"`
	Title       string    `json:"title"`
	Description *string   `json:"description"`
	FactType    string    `json:"fact_type"`
	Period      *string   `json:"period"`
	PeriodFrom  string    `json:"period_from"`
	PeriodTo    string    `json:"period_to"`
	Source      string    `json:"source"`
	SourceURL   *string   `json:"source_url"`
	Status      string    `json:"status"`
}

// evidenceBatchEnvelope parses the outer batch request without eagerly failing on individual item types,
// so that malformed items yield per-item status="invalid" while valid items in the same batch succeed.
type evidenceBatchEnvelope struct {
	Period       json.RawMessage `json:"period"`
	UserMatrixID json.RawMessage `json:"user_matrix_id"`
	Items        json.RawMessage `json:"items"`
}

// parseAgentBatchRequest decodes the JSON body into either:
//   - a 400 syntax/top-level type error (syntaxErr == true),
//   - a 422 envelope validation error (envelopeErrs non-empty), or
//   - a populated agent.BatchInput where per-item type errors are attached to each item's DecodeErrors.
func parseAgentBatchRequest(ownerID uuid.UUID, rawBody []byte) (agent.BatchInput, []gen.FieldError, bool) {
	var topObj map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &topObj); err != nil {
		return agent.BatchInput{}, nil, true
	}
	if topObj == nil {
		return agent.BatchInput{}, nil, true
	}

	var envelopeErrs []gen.FieldError
	var input agent.BatchInput
	input.OwnerUserID = ownerID

	if rawPeriod, ok := topObj["period"]; !ok || isJSONNull(rawPeriod) {
		envelopeErrs = append(envelopeErrs, gen.FieldError{
			Field:   "period",
			Code:    "required",
			Message: "period is required",
		})
	} else {
		if err := json.Unmarshal(rawPeriod, &input.Period); err != nil {
			envelopeErrs = append(envelopeErrs, gen.FieldError{
				Field:   "period",
				Code:    "invalid_format",
				Message: "period must be a YYYY-Q[1-4] string",
			})
		}
	}

	if rawTrack, ok := topObj["user_matrix_id"]; ok && !isJSONNull(rawTrack) {
		var trackStr string
		if err := json.Unmarshal(rawTrack, &trackStr); err != nil {
			envelopeErrs = append(envelopeErrs, gen.FieldError{
				Field:   "user_matrix_id",
				Code:    "invalid_format",
				Message: "user_matrix_id must be a UUID",
			})
		} else {
			id, err := uuid.Parse(trackStr)
			if err != nil || id == uuid.Nil {
				envelopeErrs = append(envelopeErrs, gen.FieldError{
					Field:   "user_matrix_id",
					Code:    "invalid_format",
					Message: "user_matrix_id must be a non-nil UUID",
				})
			} else {
				input.UserMatrixID = &id
			}
		}
	}

	var rawItems []json.RawMessage
	if itemsMsg, ok := topObj["items"]; !ok || isJSONNull(itemsMsg) {
		envelopeErrs = append(envelopeErrs, gen.FieldError{
			Field:   "items",
			Code:    "required",
			Message: "items array is required",
		})
	} else if err := json.Unmarshal(itemsMsg, &rawItems); err != nil {
		envelopeErrs = append(envelopeErrs, gen.FieldError{
			Field:   "items",
			Code:    "invalid_format",
			Message: "items must be an array",
		})
	}

	if len(envelopeErrs) > 0 {
		return agent.BatchInput{}, envelopeErrs, false
	}

	input.Items = make([]agent.BatchItemInput, 0, len(rawItems))
	for idx, rawItem := range rawItems {
		input.Items = append(input.Items, parseBatchItem(idx, rawItem))
	}
	return input, nil, false
}

func parseBatchItem(idx int, raw json.RawMessage) agent.BatchItemInput {
	prefix := fmt.Sprintf("items[%d]", idx)
	var out agent.BatchItemInput

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
			Field:   prefix,
			Code:    "invalid_format",
			Message: "item must be a JSON object",
		})
		return out
	}

	// Best-effort read of external_id first so InvalidEvidenceResult preserves external_id when it is a string.
	if rawExt, ok := obj["external_id"]; ok && !isJSONNull(rawExt) {
		var s string
		if err := json.Unmarshal(rawExt, &s); err == nil {
			out.ExternalID = s
			out.ExternalIDSet = true
		} else {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".external_id",
				Code:    "invalid_format",
				Message: "external_id must be a string",
			})
		}
	}

	if rawTitle, ok := obj["title"]; ok && !isJSONNull(rawTitle) {
		if err := json.Unmarshal(rawTitle, &out.Title); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".title",
				Code:    "invalid_format",
				Message: "title must be a string",
			})
		}
	}

	if rawDesc, ok := obj["description"]; ok && !isJSONNull(rawDesc) {
		var s string
		if err := json.Unmarshal(rawDesc, &s); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".description",
				Code:    "invalid_format",
				Message: "description must be a string or null",
			})
		} else {
			out.Description = &s
		}
	}

	if rawFT, ok := obj["fact_type"]; ok && !isJSONNull(rawFT) {
		if err := json.Unmarshal(rawFT, &out.FactType); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".fact_type",
				Code:    "invalid_format",
				Message: "fact_type must be a string",
			})
		}
	}

	if rawSrc, ok := obj["source"]; ok && !isJSONNull(rawSrc) {
		if err := json.Unmarshal(rawSrc, &out.Source); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".source",
				Code:    "invalid_format",
				Message: "source must be a string",
			})
		}
	}

	if rawURL, ok := obj["source_url"]; ok && !isJSONNull(rawURL) {
		var s string
		if err := json.Unmarshal(rawURL, &s); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".source_url",
				Code:    "invalid_format",
				Message: "source_url must be a string or null",
			})
		} else {
			out.SourceURL = &s
		}
	}

	if rawMatches, ok := obj["matches"]; ok && !isJSONNull(rawMatches) {
		var matchSlice []json.RawMessage
		if err := json.Unmarshal(rawMatches, &matchSlice); err != nil {
			out.DecodeErrors = append(out.DecodeErrors, agent.BatchFieldError{
				Field:   prefix + ".matches",
				Code:    "invalid_format",
				Message: "matches must be an array",
			})
		} else {
			out.MatchesSet = true
			out.Matches = make([]agent.BatchMatchInput, 0, len(matchSlice))
			for mIdx, rawMatch := range matchSlice {
				m, mErrs := parseBatchMatch(prefix, mIdx, rawMatch)
				out.DecodeErrors = append(out.DecodeErrors, mErrs...)
				out.Matches = append(out.Matches, m)
			}
		}
	}

	return out
}

func parseBatchMatch(itemPrefix string, mIdx int, raw json.RawMessage) (agent.BatchMatchInput, []agent.BatchFieldError) {
	prefix := fmt.Sprintf("%s.matches[%d]", itemPrefix, mIdx)
	var out agent.BatchMatchInput
	var errs []agent.BatchFieldError

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		errs = append(errs, agent.BatchFieldError{
			Field:   prefix,
			Code:    "invalid_format",
			Message: "match must be a JSON object",
		})
		return out, errs
	}

	if rawKey, ok := obj["skill_key"]; ok && !isJSONNull(rawKey) {
		var s string
		if err := json.Unmarshal(rawKey, &s); err != nil {
			errs = append(errs, agent.BatchFieldError{
				Field:   prefix + ".skill_key",
				Code:    "invalid_format",
				Message: "skill_key must be a string",
			})
		} else {
			out.SkillKey = &s
		}
	}

	if rawSkillID, ok := obj["skill_id"]; ok && !isJSONNull(rawSkillID) {
		id, okUUID := parseRawUUID(rawSkillID)
		if !okUUID {
			errs = append(errs, agent.BatchFieldError{
				Field:   prefix + ".skill_id",
				Code:    "invalid_format",
				Message: "skill_id must be a UUID",
			})
		} else {
			out.SkillID = &id
		}
	}

	if rawReqID, ok := obj["requirement_id"]; ok && !isJSONNull(rawReqID) {
		id, okUUID := parseRawUUID(rawReqID)
		if !okUUID {
			errs = append(errs, agent.BatchFieldError{
				Field:   prefix + ".requirement_id",
				Code:    "invalid_format",
				Message: "requirement_id must be a UUID",
			})
		} else {
			out.RequirementID = &id
		}
	}

	if rawOvID, ok := obj["override_id"]; ok {
		out.OverrideIDSet = true
		if !isJSONNull(rawOvID) {
			id, okUUID := parseRawUUID(rawOvID)
			if !okUUID {
				errs = append(errs, agent.BatchFieldError{
					Field:   prefix + ".override_id",
					Code:    "invalid_format",
					Message: "override_id must be a UUID or null",
				})
			} else {
				out.OverrideID = &id
			}
		}
	}

	if rawOvRev, ok := obj["override_revision"]; ok {
		out.OverrideRevisionSet = true
		if !isJSONNull(rawOvRev) {
			var rev int
			if err := decodeStrictInt(rawOvRev, &rev); err != nil {
				errs = append(errs, agent.BatchFieldError{
					Field:   prefix + ".override_revision",
					Code:    "invalid_format",
					Message: "override_revision must be an integer or null",
				})
			} else {
				out.OverrideRevision = &rev
			}
		}
	}

	if rawConf, ok := obj["confidence"]; ok && !isJSONNull(rawConf) {
		var c float64
		if err := json.Unmarshal(rawConf, &c); err != nil {
			errs = append(errs, agent.BatchFieldError{
				Field:   prefix + ".confidence",
				Code:    "invalid_format",
				Message: "confidence must be a number",
			})
		} else {
			out.Confidence = &c
		}
	}

	if rawReason, ok := obj["reason"]; ok && !isJSONNull(rawReason) {
		var s string
		if err := json.Unmarshal(rawReason, &s); err != nil {
			errs = append(errs, agent.BatchFieldError{
				Field:   prefix + ".reason",
				Code:    "invalid_format",
				Message: "reason must be a string",
			})
		} else {
			out.Reason = &s
		}
	}

	return out, errs
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func parseRawUUID(raw json.RawMessage) (uuid.UUID, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

func decodeStrictInt(raw json.RawMessage, out *int) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var n json.Number
	if err := dec.Decode(&n); err != nil {
		return err
	}
	v, err := n.Int64()
	if err != nil {
		return err
	}
	*out = int(v)
	return nil
}

// EvidenceBatchResponse matches the OpenAPI EvidenceBatchResponse schema.
type EvidenceBatchResponse struct {
	Items []EvidenceBatchResult `json:"items"`
}

// EvidenceBatchResult represents either StoredEvidenceResult or InvalidEvidenceResult.
type EvidenceBatchResult struct {
	ExternalID *string          `json:"external_id"`
	Status     string           `json:"status"`
	EvidenceID *uuid.UUID       `json:"evidence_id,omitempty"`
	Errors     []gen.FieldError `json:"errors,omitempty"`
}
