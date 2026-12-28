package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
)

const assessmentRequestLimit = 1 << 20

type AssessmentStore interface {
	ListTeam(context.Context, uuid.UUID, assessment.TeamFilter) ([]assessment.TeamMember, error)
	CreateTrack(context.Context, uuid.UUID, assessment.Track) (assessment.Track, error)
	ListTracks(context.Context, uuid.UUID) ([]assessment.Track, error)
	Get(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error)
	GetForProfile(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error)
	GetReadiness(context.Context, uuid.UUID, uuid.UUID, assessment.Period, *int) (assessment.ReadinessReport, error)
	Save(context.Context, uuid.UUID, uuid.UUID, assessment.Period, []assessment.Answer) (assessment.Report, error)
	AttachEvidence(ctx context.Context, userID, trackID uuid.UUID, period assessment.Period, requirementID, evidenceID uuid.UUID) (assessment.Report, error)
	DetachEvidence(ctx context.Context, userID, trackID uuid.UUID, period assessment.Period, requirementID, evidenceID uuid.UUID) (assessment.Report, error)
	Submit(ctx context.Context, userID, trackID uuid.UUID, period assessment.Period) (assessment.Report, error)
}

type assessmentHandler struct {
	store  AssessmentStore
	log    *slog.Logger
	userID func(context.Context) (uuid.UUID, bool)
}

// RegisterAssessmentRoutes mounts the report API under an owner identity supplied
// by the caller's session middleware.
func RegisterAssessmentRoutes(r chi.Router, store AssessmentStore, log *slog.Logger, userID func(context.Context) (uuid.UUID, bool)) {
	h := assessmentHandler{store: store, log: log, userID: userID}
	writable := r.With(demosession.RequireWritable(demoWriteForbidden))
	r.Get("/api/v1/manager/team", h.team)
	r.Get("/api/v1/me/profile", h.profile)
	r.Get("/api/v1/me/readiness", h.readiness)
	r.Get("/api/v1/me/user-matrices", h.tracks)
	writable.Post("/api/v1/me/user-matrices", h.tracks)
	r.Get("/api/v1/me/user-matrices/{trackID}/self-assessment", h.report)
	writable.Patch("/api/v1/me/user-matrices/{trackID}/self-assessment", h.report)
	writable.Post("/api/v1/me/user-matrices/{trackID}/self-assessment/submit", h.submit)
	writable.Post("/api/v1/me/user-matrices/{trackID}/self-assessment/items/{requirementID}/evidence", h.attachEvidence)
	writable.Delete("/api/v1/me/user-matrices/{trackID}/self-assessment/items/{requirementID}/evidence/{evidenceID}", h.detachEvidence)
}

func (h assessmentHandler) tracks(w http.ResponseWriter, r *http.Request) {
	owner, err := h.owner(w, r)
	if err != nil {
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		tracks, err := h.store.ListTracks(ctx, owner)
		if err != nil {
			h.writeError(w, r, err)
			return
		}
		writeAssessmentJSON(w, http.StatusOK, tracks)
		return
	}

	var input struct {
		VersionID      uuid.UUID `json:"matrix_version_id"`
		CurrentLevelID uuid.UUID `json:"current_level_id"`
		TargetLevelID  uuid.UUID `json:"target_level_id"`
	}
	if !decodeAssessmentJSON(w, r, &input) {
		return
	}
	track, err := h.store.CreateTrack(ctx, owner, assessment.Track{
		VersionID: input.VersionID, CurrentLevelID: input.CurrentLevelID, TargetLevelID: input.TargetLevelID,
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusCreated, track)
}

func (h assessmentHandler) report(w http.ResponseWriter, r *http.Request) {
	owner, err := h.owner(w, r)
	if err != nil {
		return
	}
	trackID, err := uuid.Parse(chi.URLParam(r, "trackID"))
	if err != nil || trackID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_track_id", "track ID must be a UUID")
		return
	}
	query := r.URL.Query()
	period, err := assessment.ParsePeriod(query.Get("period"), query.Get("period_from"), query.Get("period_to"))
	if err != nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_period", err.Error())
		return
	}
	var report assessment.Report
	if r.Method == http.MethodPatch {
		var input struct {
			Items []assessment.Answer `json:"items"`
		}
		if !decodeAssessmentJSON(w, r, &input) {
			return
		}
		if input.Items == nil {
			writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_items", "items must be an array")
			return
		}
		report, err = h.store.Save(r.Context(), owner, trackID, period, input.Items)
	} else {
		report, err = h.store.Get(r.Context(), owner, trackID, period)
	}
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusOK, report)
}

func (h assessmentHandler) submit(w http.ResponseWriter, r *http.Request) {
	owner, trackID, period, ok := h.reportParams(w, r)
	if !ok {
		return
	}
	report, err := h.store.Submit(r.Context(), owner, trackID, period)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusOK, report)
}

func (h assessmentHandler) attachEvidence(w http.ResponseWriter, r *http.Request) {
	owner, trackID, period, ok := h.reportParams(w, r)
	if !ok {
		return
	}
	requirementID, err := uuid.Parse(chi.URLParam(r, "requirementID"))
	if err != nil || requirementID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_requirement_id", "requirement ID must be a UUID")
		return
	}
	var input struct {
		EvidenceID uuid.UUID `json:"evidence_id"`
	}
	if !decodeAssessmentJSON(w, r, &input) {
		return
	}
	if input.EvidenceID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_evidence_id", "evidence_id is required")
		return
	}
	report, err := h.store.AttachEvidence(r.Context(), owner, trackID, period, requirementID, input.EvidenceID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusOK, report)
}

func (h assessmentHandler) detachEvidence(w http.ResponseWriter, r *http.Request) {
	owner, trackID, period, ok := h.reportParams(w, r)
	if !ok {
		return
	}
	requirementID, err := uuid.Parse(chi.URLParam(r, "requirementID"))
	if err != nil || requirementID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_requirement_id", "requirement ID must be a UUID")
		return
	}
	evidenceID, err := uuid.Parse(chi.URLParam(r, "evidenceID"))
	if err != nil || evidenceID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_evidence_id", "evidence ID must be a UUID")
		return
	}
	report, err := h.store.DetachEvidence(r.Context(), owner, trackID, period, requirementID, evidenceID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeAssessmentJSON(w, http.StatusOK, report)
}

func (h assessmentHandler) reportParams(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, assessment.Period, bool) {
	owner, err := h.owner(w, r)
	if err != nil {
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	trackID, err := uuid.Parse(chi.URLParam(r, "trackID"))
	if err != nil || trackID == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_track_id", "track ID must be a UUID")
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	query := r.URL.Query()
	period, err := assessment.ParsePeriod(query.Get("period"), query.Get("period_from"), query.Get("period_to"))
	if err != nil {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_period", err.Error())
		return uuid.Nil, uuid.Nil, assessment.Period{}, false
	}
	return owner, trackID, period, true
}

func (h assessmentHandler) owner(w http.ResponseWriter, r *http.Request) (uuid.UUID, error) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := h.userID(r.Context())
	if !ok || id == uuid.Nil {
		writeAssessmentProblem(w, r, http.StatusUnauthorized, "session_required", "owner session is required")
		return uuid.Nil, assessment.ErrNotFound
	}
	return id, nil
}

func (h assessmentHandler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, assessment.ErrNotFound):
		writeAssessmentProblem(w, r, http.StatusNotFound, "assessment_not_found", "track or assessment not found")
	case errors.Is(err, assessment.ErrEvidenceNotFound):
		writeAssessmentProblem(w, r, http.StatusNotFound, "evidence_not_found", "evidence not found")
	case errors.Is(err, assessment.ErrInvalidTrack), errors.Is(err, assessment.ErrInvalidItems):
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_assessment", err.Error())
	case errors.Is(err, assessment.ErrNotDraft):
		writeAssessmentProblem(w, r, http.StatusConflict, "assessment_not_draft", "submitted assessment cannot be modified")
	case errors.Is(err, assessment.ErrIncomplete):
		writeAssessmentProblem(w, r, http.StatusConflict, "assessment_incomplete", err.Error())
	case errors.Is(err, assessment.ErrEvidenceNotUsable):
		writeAssessmentProblem(w, r, http.StatusUnprocessableEntity, "evidence_not_usable", err.Error())
	default:
		// Avoid logging assessment content from driver error details.
		h.log.ErrorContext(r.Context(), "skill report storage error")
		writeAssessmentProblem(w, r, http.StatusInternalServerError, "internal", "")
	}
}

func decodeAssessmentJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, assessmentRequestLimit))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(target)
	if err == nil {
		err = decoder.Decode(new(any))
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var sizeErr *http.MaxBytesError
	if errors.As(err, &sizeErr) {
		writeAssessmentProblem(w, r, http.StatusRequestEntityTooLarge, "request_too_large", "")
	} else {
		writeAssessmentProblem(w, r, http.StatusBadRequest, "invalid_json", "expected a single JSON request body")
	}
	return false
}

func writeAssessmentProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	writeProblem(w, r, &problemError{status: status, title: http.StatusText(status), code: code, detail: detail})
}

func writeAssessmentJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
