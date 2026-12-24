package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/agent"
	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const (
	agentBatchMaxBodyBytes  = 1 << 20 // 1 MiB
	agentIdempotencyTTL     = 24 * time.Hour
	agentIdempotencyTimeout = 5 * time.Second
	agentIdempotencyHeader  = "Idempotency-Key"
	agentReplayedHeader     = "Idempotent-Replayed"
)

type agentHandler struct {
	service *agent.Service
	log     *slog.Logger
}

// RegisterAgentRoutes mounts the external Agent API endpoints with AgentBearer auth.
func RegisterAgentRoutes(r chi.Router, service *agent.Service, authCfg AgentAuthConfig, log *slog.Logger) {
	h := agentHandler{service: service, log: log}

	r.With(agentAuthMiddleware(authCfg, "matrix:read", "evidence:read")).
		Get("/api/v1/me/growth-context", h.getGrowthContext)

	r.With(agentAuthMiddleware(authCfg, "evidence:write")).
		Post("/api/v1/evidence/batch", h.importEvidenceBatch)
}

func (h agentHandler) getGrowthContext(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusServiceUnavailable,
			code:   "unavailable",
			title:  "Service unavailable",
			detail: "agent API storage is not configured",
		})
		return
	}
	q := r.URL.Query()
	for _, param := range []string{"user_matrix_id", "period", "limit", "cursor"} {
		if len(q[param]) > 1 {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusBadRequest,
				code:   "bad_request",
				title:  "Bad request",
				detail: "duplicate query parameter " + strconv.Quote(param),
				fields: []gen.FieldError{{
					Field:   param,
					Code:    "invalid_value",
					Message: "query parameter must have at most one value",
				}},
			})
			return
		}
	}

	var query agent.GrowthContextQuery

	if q.Has("user_matrix_id") {
		rawID := q.Get("user_matrix_id")
		id, err := uuid.Parse(rawID)
		if err != nil || id == uuid.Nil {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusBadRequest,
				code:   "bad_request",
				title:  "Bad request",
				detail: `invalid value for query parameter "user_matrix_id"`,
				fields: []gen.FieldError{{
					Field:   "user_matrix_id",
					Code:    "invalid_format",
					Message: "user_matrix_id must be a UUID",
				}},
			})
			return
		}
		query.UserMatrixID = &id
	}

	var periodStr string
	if q.Has("period") {
		periodStr = q.Get("period")
		p, err := assessment.ParsePeriod(periodStr, "", "")
		if err != nil {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusUnprocessableEntity,
				code:   "validation_failed",
				title:  "Request validation failed",
				fields: []gen.FieldError{{
					Field:   "period",
					Code:    "invalid_format",
					Message: "period must match YYYY-Q[1-4]",
				}},
			})
			return
		}
		query.Period = &agent.Period{
			Quarter: periodStr,
			From:    p.From,
			To:      p.To,
		}
	}

	query.Limit = agent.DefaultLimit
	if q.Has("limit") {
		rawLimit := q.Get("limit")
		n, err := strconv.Atoi(rawLimit)
		if err != nil {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusBadRequest,
				code:   "bad_request",
				title:  "Bad request",
				detail: `invalid value for query parameter "limit"`,
				fields: []gen.FieldError{{
					Field:   "limit",
					Code:    "invalid_format",
					Message: "limit must be an integer",
				}},
			})
			return
		}
		if n < 1 {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusUnprocessableEntity,
				code:   "validation_failed",
				title:  "Request validation failed",
				fields: []gen.FieldError{{
					Field:   "limit",
					Code:    "invalid_value",
					Message: "limit must be at least 1",
				}},
			})
			return
		}
		if n > agent.MaxLimit {
			n = agent.MaxLimit
		}
		query.Limit = n
	}

	if q.Has("cursor") {
		rawCursor := q.Get("cursor")
		if rawCursor == "" {
			writeAgentProblem(w, r, agentInvalidCursorProblem())
			return
		}
		// Cursor is bound to the resolved UserMatrixID and period filter so auto-selected
		// single-track requests and explicit user_matrix_id requests share the same cursor.
		query.ResolveCursor = func(resolvedTrackID uuid.UUID) (*agent.EvidenceCursor, error) {
			expectedFilter := agentEvidenceCursorFilter(resolvedTrackID, periodStr)
			key, id, err := decodeCursor(rawCursor, expectedFilter)
			if err != nil {
				return nil, agent.ErrInvalidCursor
			}
			createdAt, err := time.Parse(time.RFC3339Nano, key)
			if err != nil {
				return nil, agent.ErrInvalidCursor
			}
			canonical := encodeCursor(expectedFilter, createdAt.UTC().Format(time.RFC3339Nano), id)
			if canonical != rawCursor {
				return nil, agent.ErrInvalidCursor
			}
			return &agent.EvidenceCursor{
				CreatedAt: createdAt.UTC(),
				ID:        id,
			}, nil
		}
	}

	ctxData, err := h.service.GetGrowthContext(r.Context(), query)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	resp := toAPIGrowthContext(ctxData, periodStr)
	writeAgentJSON(w, http.StatusOK, resp)
}

func (h agentHandler) importEvidenceBatch(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusServiceUnavailable,
			code:   "unavailable",
			title:  "Service unavailable",
			detail: "agent API storage is not configured",
		})
		return
	}

	keyVals := r.Header.Values(agentIdempotencyHeader)
	if len(keyVals) == 0 || keyVals[0] == "" {
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusBadRequest,
			code:   "idempotency_key_required",
			title:  "Idempotency key required",
			detail: "Idempotency-Key header is required",
		})
		return
	}
	if len(keyVals) > 1 {
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusBadRequest,
			code:   "bad_request",
			title:  "Bad request",
			detail: "multiple Idempotency-Key headers are not allowed",
		})
		return
	}
	key := keyVals[0]
	if !utf8.ValidString(key) || utf8.RuneCountInString(key) > 255 {
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusBadRequest,
			code:   "bad_request",
			title:  "Bad request",
			detail: "Idempotency-Key must be valid UTF-8 and not exceed 255 characters",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, agentBatchMaxBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeAgentProblem(w, r, agentProblemError{
				status: http.StatusRequestEntityTooLarge,
				code:   "payload_too_large",
				title:  "Payload too large",
				detail: "request body must not exceed 1 MiB",
			})
			return
		}
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusBadRequest,
			code:   "bad_request",
			title:  "Bad request",
			detail: "failed to read request body",
		})
		return
	}

	ownerID, err := h.service.ResolveOwner(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	fingerprint := requestFingerprint(r.Method, r.URL.Path, rawBody)
	idemStore := h.service.Idempotency()
	acq, err := idemStore.Acquire(r.Context(), ownerID, key, fingerprint, agentIdempotencyTTL)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}

	if acq.State == agent.IdempotencyReplay {
		w.Header().Set(agentReplayedHeader, "true")
		if acq.ResponseStatus >= 400 {
			w.Header().Set("Content-Type", "application/problem+json")
		} else {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		}
		w.WriteHeader(acq.ResponseStatus)
		_, _ = w.Write(acq.ResponseBody)
		return
	}

	// Use an independent bounded context for Complete / Release so a client timeout mid-flight
	// never strands the key in in_progress for 24h (which is the exact retry case Idempotency-Key serves).
	completed := false
	defer func() {
		if !completed {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), agentIdempotencyTimeout)
			defer cancel()
			if relErr := idemStore.Release(cleanupCtx, ownerID, key); relErr != nil {
				h.logError(r, relErr)
			}
		}
	}()

	completeAndWriteProblem := func(problem agentProblemError) {
		body := buildAgentProblemBody(w, r, problem)
		encoded, marshalErr := json.Marshal(body)
		if marshalErr == nil {
			completeCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), agentIdempotencyTimeout)
			cErr := idemStore.Complete(completeCtx, ownerID, key, problem.status, encoded)
			cancel()
			if cErr != nil {
				h.logError(r, cErr)
			} else {
				completed = true
			}
		}
		for k, v := range problem.headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(problem.status)
		_, _ = w.Write(encoded)
	}

	batchInput, envelopeErrs, syntaxErr := parseAgentBatchRequest(ownerID, rawBody)
	if syntaxErr {
		completeAndWriteProblem(agentProblemError{
			status: http.StatusBadRequest,
			code:   "bad_request",
			title:  "Bad request",
			detail: "invalid JSON request body",
		})
		return
	}
	if len(envelopeErrs) > 0 {
		completeAndWriteProblem(agentProblemError{
			status: http.StatusUnprocessableEntity,
			code:   "validation_failed",
			title:  "Request validation failed",
			fields: envelopeErrs,
		})
		return
	}

	// Detach batch execution from client socket cancellation once the idempotency key is acquired,
	// bounded by a reasonable server timeout so retries after client timeout see the completed response.
	execCtx, execCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer execCancel()

	results, err := h.service.ImportEvidenceBatch(execCtx, batchInput)
	if err != nil {
		var valErr *agent.BatchValidationError
		if errors.As(err, &valErr) {
			fields := make([]gen.FieldError, 0, len(valErr.Fields))
			for _, f := range valErr.Fields {
				fields = append(fields, gen.FieldError{
					Field:   f.Field,
					Code:    f.Code,
					Message: f.Message,
				})
			}
			completeAndWriteProblem(agentProblemError{
				status: http.StatusUnprocessableEntity,
				code:   "validation_failed",
				title:  "Request validation failed",
				fields: fields,
			})
			return
		}
		// 5xx responses are intentionally NOT completed in the idempotency store; defer releases the key.
		h.writeServiceError(w, r, err)
		return
	}

	resp := toAPIBatchResponse(results)
	encoded, err := json.Marshal(resp)
	if err != nil {
		h.logError(r, err)
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusInternalServerError,
			code:   "internal",
			title:  "Internal server error",
		})
		return
	}

	completeCtx, completeCancel := context.WithTimeout(context.WithoutCancel(r.Context()), agentIdempotencyTimeout)
	err = idemStore.Complete(completeCtx, ownerID, key, http.StatusOK, encoded)
	completeCancel()
	if err != nil {
		h.logError(r, err)
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusInternalServerError,
			code:   "internal",
			title:  "Internal server error",
		})
		return
	}
	completed = true

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(encoded)
}

func (h agentHandler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var multi *agent.MultipleTracksError
	if errors.As(err, &multi) {
		choices := make([]TrackChoice, 0, len(multi.Tracks))
		for _, t := range multi.Tracks {
			choices = append(choices, TrackChoice{
				ID:               t.ID.String(),
				MatrixName:       t.MatrixName,
				CurrentLevelName: t.CurrentLevelName,
				TargetLevelName:  t.TargetLevelName,
			})
		}
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusUnprocessableEntity,
			code:   "validation_failed",
			title:  "Request validation failed",
			fields: []gen.FieldError{{
				Field:   "user_matrix_id",
				Code:    "required",
				Message: "Select one of the available tracks.",
			}},
			availableTracks: choices,
		})
		return
	}

	switch {
	case errors.Is(err, agent.ErrInvalidCursor):
		writeAgentProblem(w, r, agentInvalidCursorProblem())
	case errors.Is(err, agent.ErrTrackNotFound), errors.Is(err, agent.ErrAgentOwnerNotFound):
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusNotFound,
			code:   "not_found",
			title:  "Not found",
			detail: "active track was not found for the agent owner",
		})
	case errors.Is(err, agent.ErrIdempotencyKeyReused):
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusUnprocessableEntity,
			code:   "idempotency_key_reused",
			title:  "Idempotency key reused",
			detail: "Idempotency-Key was already used with a different request payload",
		})
	case errors.Is(err, agent.ErrIdempotencyInProgress):
		writeAgentProblem(w, r, agentProblemError{
			status:  http.StatusConflict,
			code:    "idempotency_in_progress",
			title:   "Request in progress",
			detail:  "a request with the same Idempotency-Key and payload is currently in progress",
			headers: map[string]string{"Retry-After": "1"},
		})
	case errors.Is(err, agent.ErrEvidenceStorageNotReady):
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusServiceUnavailable,
			code:   "unavailable",
			title:  "Service unavailable",
			detail: "evidence storage is not available yet",
		})
	default:
		h.logError(r, err)
		writeAgentProblem(w, r, agentProblemError{
			status: http.StatusInternalServerError,
			code:   "internal",
			title:  "Internal server error",
		})
	}
}

func (h agentHandler) logError(r *http.Request, err error) {
	if h.log == nil {
		return
	}
	h.log.ErrorContext(r.Context(), "agent api request failed",
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpmw.RequestIDFromContext(r.Context()),
	)
}

func agentInvalidCursorProblem() agentProblemError {
	return agentProblemError{
		status: http.StatusUnprocessableEntity,
		code:   "invalid_cursor",
		title:  "Invalid cursor",
		detail: "cursor is malformed or does not match the request filters",
	}
}

func agentEvidenceCursorFilter(trackID uuid.UUID, period string) string {
	return filterFingerprint("agent-evidence", trackID.String(), period)
}

func requestFingerprint(method, path string, body []byte) string {
	sum := sha256.Sum256(body)
	return method + "\n" + path + "\n" + hex.EncodeToString(sum[:])
}

func toAPIGrowthContext(src agent.GrowthContext, periodFilter string) GrowthContext {
	out := GrowthContext{
		User: ContextUser{
			ID:          src.User.ID,
			DisplayName: src.User.DisplayName,
		},
		UserMatrixID: src.UserMatrixID,
		Matrix: ContextMatrix{
			ID:          src.Matrix.ID,
			Name:        src.Matrix.Name,
			Description: src.Matrix.Description,
		},
		MatrixVersion: ContextMatrixVersion{
			ID:        src.MatrixVersion.ID,
			VersionNo: src.MatrixVersion.VersionNo,
			Status:    src.MatrixVersion.Status,
		},
		CurrentLevel: ContextLevel{
			ID:          src.CurrentLevel.ID,
			Key:         src.CurrentLevel.Key,
			Name:        src.CurrentLevel.Name,
			Description: src.CurrentLevel.Description,
			Order:       src.CurrentLevel.Order,
		},
		TargetLevel: ContextLevel{
			ID:          src.TargetLevel.ID,
			Key:         src.TargetLevel.Key,
			Name:        src.TargetLevel.Name,
			Description: src.TargetLevel.Description,
			Order:       src.TargetLevel.Order,
		},
		Competencies: make([]Competency, 0, len(src.Competencies)),
		Requirements: make([]ContextRequirement, 0, len(src.Requirements)),
		Skills:       make([]ContextSkill, 0, len(src.Skills)),
		Signals:      make([]ContextSignal, 0, len(src.Signals)),
		FactTypes:    make([]ContextFactType, 0, len(src.FactTypes)),
		Evidence: EvidencePage{
			Items: make([]ContextEvidence, 0, len(src.Evidence.Items)),
		},
	}

	for _, c := range src.Competencies {
		out.Competencies = append(out.Competencies, Competency{
			ID:     c.ID,
			Name:   c.Name,
			Weight: c.Weight,
			Order:  c.Order,
		})
	}
	for _, r := range src.Requirements {
		out.Requirements = append(out.Requirements, ContextRequirement{
			ID:               r.ID,
			SkillID:          r.SkillID,
			LevelID:          r.LevelID,
			Description:      r.Description,
			CriterionText:    r.CriterionText,
			OverrideID:       r.OverrideID,
			OverrideRevision: r.OverrideRevision,
			Required:         r.Required,
			Critical:         r.Critical,
			Weight:           r.Weight,
		})
	}
	for _, s := range src.Skills {
		out.Skills = append(out.Skills, ContextSkill{
			ID:          s.ID,
			Key:         s.Key,
			Name:        s.Name,
			Description: s.Description,
			Scope:       s.Scope,
			GroupID:     s.GroupID,
			Active:      s.Active,
		})
	}
	for _, sig := range src.Signals {
		out.Signals = append(out.Signals, ContextSignal{
			ID:          sig.ID,
			SkillID:     sig.SkillID,
			Description: sig.Description,
		})
	}
	for _, ft := range src.FactTypes {
		out.FactTypes = append(out.FactTypes, ContextFactType{
			Key:  ft.Key,
			Name: ft.Name,
		})
	}
	for _, ev := range src.Evidence.Items {
		out.Evidence.Items = append(out.Evidence.Items, ContextEvidence{
			ID:          ev.ID,
			ExternalID:  ev.ExternalID,
			Title:       ev.Title,
			Description: ev.Description,
			FactType:    ev.FactType,
			Period:      ev.Period,
			PeriodFrom:  ev.PeriodFrom.UTC().Format(time.DateOnly),
			PeriodTo:    ev.PeriodTo.UTC().Format(time.DateOnly),
			Source:      ev.Source,
			SourceURL:   ev.SourceURL,
			Status:      ev.Status,
		})
	}
	if src.Evidence.NextCursor != nil {
		cur := encodeCursor(
			agentEvidenceCursorFilter(src.UserMatrixID, periodFilter),
			src.Evidence.NextCursor.CreatedAt.UTC().Format(time.RFC3339Nano),
			src.Evidence.NextCursor.ID,
		)
		out.Evidence.NextCursor = &cur
	}
	return out
}

func toAPIBatchResponse(results []agent.BatchItemResult) EvidenceBatchResponse {
	out := EvidenceBatchResponse{
		Items: make([]EvidenceBatchResult, 0, len(results)),
	}
	for _, r := range results {
		item := EvidenceBatchResult{
			ExternalID: r.ExternalID,
			Status:     r.Status,
			EvidenceID: r.EvidenceID,
		}
		if len(r.Errors) > 0 {
			item.Errors = make([]gen.FieldError, 0, len(r.Errors))
			for _, e := range r.Errors {
				item.Errors = append(item.Errors, gen.FieldError{
					Field:   e.Field,
					Code:    e.Code,
					Message: e.Message,
				})
			}
		}
		out.Items = append(out.Items, item)
	}
	return out
}
