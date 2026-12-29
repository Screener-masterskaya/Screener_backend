package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
)

// evidenceRequestLimit is the body limit of api-conventions.md, § 8.
const evidenceRequestLimit = 1 << 20

// EvidenceStore is the owner-scoped evidence repository (#59).
type EvidenceStore interface {
	Create(ctx context.Context, userID uuid.UUID, in evidence.NewEvidence) (evidence.Evidence, bool, error)
	Get(ctx context.Context, userID, id uuid.UUID) (evidence.Evidence, error)
	List(ctx context.Context, userID uuid.UUID, f evidence.Filter) (evidence.Page, error)
	Accept(ctx context.Context, userID, id uuid.UUID) (evidence.Evidence, error)
	EditFunc(ctx context.Context, userID, id uuid.UUID, apply func(evidence.Fields) (evidence.Fields, error)) (evidence.Evidence, error)
	Reject(ctx context.Context, userID, id uuid.UUID, reason string) (evidence.Evidence, error)
	Withdraw(ctx context.Context, userID, id uuid.UUID, reason string) (evidence.Evidence, error)
	AddLinks(ctx context.Context, userID, id uuid.UUID, links []evidence.LinkInput) (evidence.Evidence, error)
	Delete(ctx context.Context, userID, id uuid.UUID) error
}

type evidenceHandler struct {
	store  EvidenceStore
	log    *slog.Logger
	userID func(context.Context) (uuid.UUID, bool)
}

// RegisterEvidenceRoutes mounts the owner's evidence API (tag evidence in
// api/openapi.yaml) under an owner identity supplied by the session middleware.
func RegisterEvidenceRoutes(r chi.Router, store EvidenceStore, log *slog.Logger, userID func(context.Context) (uuid.UUID, bool)) {
	h := evidenceHandler{store: store, log: log, userID: userID}
	writable := r.With(demosession.RequireWritable(demoWriteForbidden))
	r.Get("/api/v1/evidence", h.list)
	writable.Post("/api/v1/evidence", h.create)
	r.Get("/api/v1/evidence/{id}", h.get)
	writable.Patch("/api/v1/evidence/{id}", h.edit)
	writable.Delete("/api/v1/evidence/{id}", h.delete)
	writable.Post("/api/v1/evidence/{id}/accept", h.accept)
	writable.Post("/api/v1/evidence/{id}/reject", h.reject)
	writable.Post("/api/v1/evidence/{id}/withdraw", h.withdraw)
	writable.Post("/api/v1/evidence/{id}/links", h.addLinks)
}

func (h evidenceHandler) list(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}

	query := r.URL.Query()
	var f evidence.Filter
	if raw := query.Get("skill_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeProblem(w, r, badRequest(`invalid value for query parameter "skill_id"`))
			return
		}
		f.SkillID = &id
	}
	if raw := query.Get("status"); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			status := evidence.Status(strings.TrimSpace(s))
			if !slices.Contains(evidenceStatuses, status) {
				writeProblem(w, r, validationError("status", "invalid_value", "status must be suggested, accepted, edited or rejected"))
				return
			}
			if !slices.Contains(f.Statuses, status) {
				f.Statuses = append(f.Statuses, status)
			}
		}
		slices.Sort(f.Statuses)
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeProblem(w, r, badRequest(`invalid value for query parameter "limit"`))
			return
		}
		if limit < 1 {
			writeProblem(w, r, validationError("limit", "invalid_value", "limit must be at least 1"))
			return
		}
		f.Limit = limit
	}

	// The cursor is bound to the filters, so it cannot be replayed with other ones.
	filter := evidenceCursorFilter(f)
	if raw := query.Get("cursor"); raw != "" {
		key, id, err := decodeCursor(raw, filter)
		if err != nil {
			writeProblem(w, r, invalidCursorError())
			return
		}
		at, err := time.Parse(time.RFC3339Nano, key)
		if err != nil {
			writeProblem(w, r, invalidCursorError())
			return
		}
		f.After = &evidence.Cursor{CreatedAt: at, ID: id}
	}

	page, err := h.store.List(r.Context(), owner, f)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	body := gen.OwnerEvidencePage{Items: make([]gen.OwnerEvidence, len(page.Items))}
	for i, ev := range page.Items {
		body.Items[i] = toOwnerEvidence(ev)
	}
	if page.Next != nil {
		next := encodeCursor(filter, page.Next.CreatedAt.Format(time.RFC3339Nano), page.Next.ID)
		body.NextCursor = &next
	}
	writeEvidenceJSON(w, http.StatusOK, body)
}

var evidenceStatuses = []evidence.Status{
	evidence.StatusSuggested, evidence.StatusAccepted, evidence.StatusEdited, evidence.StatusRejected,
}

func evidenceCursorFilter(f evidence.Filter) string {
	skill := ""
	if f.SkillID != nil {
		skill = f.SkillID.String()
	}
	statuses := make([]string, len(f.Statuses))
	for i, s := range f.Statuses {
		statuses[i] = string(s)
	}
	return filterFingerprint("evidence", skill, strings.Join(statuses, ","))
}

// linkInput is EvidenceLinkInput of the spec.
type linkInput struct {
	SkillID          *uuid.UUID `json:"skill_id"`
	RequirementID    *uuid.UUID `json:"requirement_id"`
	UserMatrixID     *uuid.UUID `json:"user_matrix_id"`
	OverrideID       *uuid.UUID `json:"override_id"`
	OverrideRevision *int       `json:"override_revision"`
	Reason           string     `json:"reason"`
}

func (l linkInput) toDomain() evidence.LinkInput {
	return evidence.LinkInput{
		SkillID: l.SkillID, RequirementID: l.RequirementID, TrackID: l.UserMatrixID,
		OverrideID: l.OverrideID, OverrideRevision: l.OverrideRevision, Reason: l.Reason,
	}
}

func toDomainLinks(in []linkInput) []evidence.LinkInput {
	links := make([]evidence.LinkInput, len(in))
	for i, l := range in {
		links[i] = l.toDomain()
	}
	return links
}

func (h evidenceHandler) create(w http.ResponseWriter, r *http.Request) {
	owner, ok := h.owner(w, r)
	if !ok {
		return
	}

	// EvidenceCreate of the spec.
	var input struct {
		Title       string      `json:"title"`
		Description *string     `json:"description"`
		FactTypeID  uuid.UUID   `json:"fact_type_id"`
		Period      string      `json:"period"`
		PeriodFrom  string      `json:"period_from"`
		PeriodTo    string      `json:"period_to"`
		Source      string      `json:"source"`
		SourceURL   *string     `json:"source_url"`
		ExternalID  *string     `json:"external_id"`
		Links       []linkInput `json:"links"`
	}
	if !decodeEvidenceJSON(w, r, &input) {
		return
	}
	if input.Period == "" && input.PeriodFrom == "" && input.PeriodTo == "" {
		writeProblem(w, r, validationError("period", "required", "provide period or period_from and period_to"))
		return
	}
	period, err := assessment.ParsePeriod(input.Period, input.PeriodFrom, input.PeriodTo)
	if err != nil {
		writeProblem(w, r, validationError("period", "invalid_format", err.Error()))
		return
	}

	ev, created, err := h.store.Create(r.Context(), owner, evidence.NewEvidence{
		Fields: evidence.Fields{
			Title: input.Title, Description: input.Description, FactTypeID: input.FactTypeID,
			PeriodFrom: period.From, PeriodTo: period.To, SourceURL: input.SourceURL,
		},
		Source:     input.Source,
		ExternalID: input.ExternalID,
		Links:      toDomainLinks(input.Links),
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
		w.Header().Set("Location", "/api/v1/evidence/"+ev.ID.String())
	}
	writeEvidenceJSON(w, status, toOwnerEvidence(ev))
}

func (h evidenceHandler) get(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}
	h.respond(w, r)(h.store.Get(r.Context(), owner, id))
}

// edit applies a JSON Merge Patch (RFC 7396) to the fact: absent fields stay,
// null clears description and source_url.
func (h evidenceHandler) edit(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}

	var patch map[string]json.RawMessage
	if !decodeEvidenceJSON(w, r, &patch) {
		return
	}
	allowed := []string{"title", "description", "fact_type_id", "period", "period_from", "period_to", "source_url"}
	for field := range patch {
		if !slices.Contains(allowed, field) {
			writeProblem(w, r, validationError(field, "not_editable", "field cannot be changed"))
			return
		}
	}

	// The patch is applied to the current fields under the row lock in the repository.
	h.respond(w, r)(h.store.EditFunc(r.Context(), owner, id, func(cur evidence.Fields) (evidence.Fields, error) {
		if problem := applyEvidencePatch(&cur, patch); problem != nil {
			return evidence.Fields{}, problem
		}
		return cur, nil
	}))
}

func applyEvidencePatch(f *evidence.Fields, patch map[string]json.RawMessage) *problemError {
	isNull := func(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }
	decode := func(field string, target any) *problemError {
		if err := json.Unmarshal(patch[field], target); err != nil {
			return validationError(field, "invalid_format", "invalid value")
		}
		return nil
	}

	// These fields are not nullable in EvidencePatch: null is an error, not "no change".
	for _, field := range []string{"title", "fact_type_id", "period", "period_from", "period_to"} {
		if raw, ok := patch[field]; ok && isNull(raw) {
			return validationError(field, "required", field+" cannot be null")
		}
	}

	if _, ok := patch["title"]; ok {
		if p := decode("title", &f.Title); p != nil {
			return p
		}
	}
	for _, field := range []string{"description", "source_url"} {
		raw, ok := patch[field]
		if !ok {
			continue
		}
		target := &f.Description
		if field == "source_url" {
			target = &f.SourceURL
		}
		if isNull(raw) {
			*target = nil
			continue
		}
		var value string
		if p := decode(field, &value); p != nil {
			return p
		}
		*target = &value
	}
	if _, ok := patch["fact_type_id"]; ok {
		if p := decode("fact_type_id", &f.FactTypeID); p != nil {
			return p
		}
	}

	_, hasQuarter := patch["period"]
	_, hasFrom := patch["period_from"]
	_, hasTo := patch["period_to"]
	if hasQuarter || hasFrom || hasTo {
		var quarter, from, to string
		for field, target := range map[string]*string{"period": &quarter, "period_from": &from, "period_to": &to} {
			if _, ok := patch[field]; ok {
				if p := decode(field, target); p != nil {
					return p
				}
			}
		}
		// A single new boundary keeps the other one.
		if quarter == "" {
			if from == "" {
				from = f.PeriodFrom.Format(time.DateOnly)
			}
			if to == "" {
				to = f.PeriodTo.Format(time.DateOnly)
			}
		}
		period, err := assessment.ParsePeriod(quarter, from, to)
		if err != nil {
			return validationError("period", "invalid_format", err.Error())
		}
		f.PeriodFrom, f.PeriodTo = period.From, period.To
	}
	return nil
}

func (h evidenceHandler) accept(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}
	h.respond(w, r)(h.store.Accept(r.Context(), owner, id))
}

func (h evidenceHandler) reject(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.store.Reject)
}

func (h evidenceHandler) withdraw(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.store.Withdraw)
}

// decide runs reject or withdraw with the optional reason of EvidenceDecision.
func (h evidenceHandler) decide(w http.ResponseWriter, r *http.Request,
	action func(context.Context, uuid.UUID, uuid.UUID, string) (evidence.Evidence, error)) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !decodeEvidenceJSON(w, r, &input) {
		return
	}
	h.respond(w, r)(action(r.Context(), owner, id, input.Reason))
}

func (h evidenceHandler) addLinks(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}
	var input struct {
		Links []linkInput `json:"links"`
	}
	if !decodeEvidenceJSON(w, r, &input) {
		return
	}
	h.respond(w, r)(h.store.AddLinks(r.Context(), owner, id, toDomainLinks(input.Links)))
}

func (h evidenceHandler) delete(w http.ResponseWriter, r *http.Request) {
	owner, id, ok := h.ownerAndID(w, r)
	if !ok {
		return
	}
	if err := h.store.Delete(r.Context(), owner, id); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// respond writes the fact or the error of a store call.
func (h evidenceHandler) respond(w http.ResponseWriter, r *http.Request) func(evidence.Evidence, error) {
	return func(ev evidence.Evidence, err error) {
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		writeEvidenceJSON(w, http.StatusOK, toOwnerEvidence(ev))
	}
}

func (h evidenceHandler) owner(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := h.userID(r.Context())
	if !ok || id == uuid.Nil {
		writeProblem(w, r, &problemError{
			status: http.StatusUnauthorized, code: "unauthenticated", title: "Unauthenticated",
			detail: "owner session is required",
		})
		return uuid.Nil, false
	}
	return id, true
}

func (h evidenceHandler) ownerAndID(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	owner, ok := h.owner(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		writeProblem(w, r, badRequest("invalid path parameter"))
		return uuid.Nil, uuid.Nil, false
	}
	return owner, id, true
}

// writeError maps repository errors to the error catalog of api-conventions.md, § 1.
func (h evidenceHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var problem *problemError
	switch {
	case errors.As(err, &problem):
		writeProblem(w, r, problem)
	case errors.Is(err, evidence.ErrNotFound):
		writeProblem(w, r, &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found", detail: "evidence not found"})
	case errors.Is(err, evidence.ErrInUse):
		writeProblem(w, r, &problemError{status: http.StatusConflict, code: "conflict", title: "Conflict", detail: "evidence is used in a submitted assessment and cannot be deleted"})
	case errors.Is(err, evidence.ErrTransition):
		writeProblem(w, r, &problemError{status: http.StatusConflict, code: "conflict", title: "Conflict", detail: err.Error()})
	case errors.Is(err, evidence.ErrInvalid):
		writeProblem(w, r, &problemError{
			status: http.StatusUnprocessableEntity, code: "validation_failed", title: "Request validation failed",
			detail: strings.TrimPrefix(err.Error(), evidence.ErrInvalid.Error()+": "),
		})
	default:
		// Driver errors may carry fact content; log only the request.
		h.log.ErrorContext(r.Context(), "evidence storage error")
		writeProblem(w, r, &problemError{status: http.StatusInternalServerError, code: "internal", title: "Internal server error"})
	}
}

// decodeEvidenceJSON reads one strict JSON body of at most 1 MiB.
func decodeEvidenceJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, evidenceRequestLimit))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(target)
	if err == nil {
		if err = decoder.Decode(new(any)); errors.Is(err, io.EOF) {
			return true
		}
	}

	var sizeErr *http.MaxBytesError
	if errors.As(err, &sizeErr) {
		writeProblem(w, r, &problemError{status: http.StatusRequestEntityTooLarge, code: "payload_too_large", title: "Payload too large"})
		return false
	}
	writeProblem(w, r, badRequest("expected a single JSON request body"))
	return false
}

func writeEvidenceJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// toOwnerEvidence builds the OwnerEvidence schema of the spec.
func toOwnerEvidence(ev evidence.Evidence) gen.OwnerEvidence {
	out := gen.OwnerEvidence{
		Id: ev.ID, Title: ev.Title, Description: ev.Description, FactTypeId: ev.FactTypeID,
		FactTypeName: ev.FactTypeName,
		Period:       quarterOf(ev.PeriodFrom, ev.PeriodTo),
		PeriodFrom:   openapi_types.Date{Time: ev.PeriodFrom}, PeriodTo: openapi_types.Date{Time: ev.PeriodTo},
		Source: gen.EvidenceSource(ev.Source), SourceUrl: ev.SourceURL, ExternalId: ev.ExternalID,
		Status: gen.EvidenceStatus(ev.Status), CreatedBy: ev.CreatedBy,
		CreatedAt: ev.CreatedAt, UpdatedAt: ev.UpdatedAt,
		Matches:      make([]gen.StoredEvidenceMatch, len(ev.Matches)),
		Skills:       make([]gen.EvidenceSkillLink, len(ev.Skills)),
		Requirements: make([]gen.EvidenceRequirementLink, len(ev.Requirements)),
	}
	for i, m := range ev.Matches {
		var confidence *float32
		if m.Confidence != nil {
			c := float32(*m.Confidence)
			confidence = &c
		}
		out.Matches[i] = gen.StoredEvidenceMatch{
			Id: m.ID, SkillId: m.SkillID, SkillName: m.SkillName, RequirementId: m.RequirementID,
			UserMatrixId: m.TrackID, MatrixVersionId: m.VersionID, CriterionText: m.Criterion,
			OverrideId: m.OverrideID, OverrideRevision: m.OverrideRevision, Confidence: confidence,
			Reason: m.Reason, ProposedBy: m.ProposedBy, CreatedAt: m.CreatedAt,
		}
	}
	for i, l := range ev.Skills {
		out.Skills[i] = gen.EvidenceSkillLink{SkillId: l.SkillID, SkillName: l.SkillName, MatchId: l.MatchID, CreatedBy: l.CreatedBy}
	}
	for i, l := range ev.Requirements {
		out.Requirements[i] = gen.EvidenceRequirementLink{
			RequirementId: l.RequirementID, UserMatrixId: l.TrackID, MatrixVersionId: l.VersionID,
			SkillId: l.SkillID, SkillName: l.SkillName, CriterionText: l.Criterion,
			OverrideId: l.OverrideID, OverrideRevision: l.OverrideRevision,
			MatchId: l.MatchID, CreatedBy: l.CreatedBy,
		}
	}
	return out
}

// quarterOf names the period as "YYYY-Qn" when it is exactly one quarter, else nil.
func quarterOf(from, to time.Time) *string {
	if from.Day() != 1 || (int(from.Month())-1)%3 != 0 {
		return nil
	}
	end := from.AddDate(0, 3, -1)
	if !to.Equal(end) {
		return nil
	}
	q := strconv.Itoa(from.Year()) + "-Q" + strconv.Itoa((int(from.Month())-1)/3+1)
	return &q
}
