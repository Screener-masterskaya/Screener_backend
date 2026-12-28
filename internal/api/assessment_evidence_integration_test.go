package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
)

func TestAssessmentItemEvidenceLifecycle(t *testing.T) {
	pool, w := evidenceDatabase(t)

	type userKey struct{}
	router := chi.NewRouter()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	getUser := func(ctx context.Context) (uuid.UUID, bool) {
		id, ok := ctx.Value(userKey{}).(uuid.UUID)
		return id, ok
	}
	RegisterAssessmentRoutes(router, assessment.NewRepository(pool), log, getUser)
	RegisterEvidenceRoutes(router, evidence.NewRepository(pool), log, getUser)

	doJSON := func(t *testing.T, who uuid.UUID, method, path string, input any, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		if input != nil {
			require.NoError(t, json.NewEncoder(&body).Encode(input))
		}
		req := httptest.NewRequest(method, path, &body)
		req.Header.Set("Content-Type", "application/json")
		if who != uuid.Nil {
			req = req.WithContext(context.WithValue(req.Context(), userKey{}, who))
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, wantStatus, rec.Code, rec.Body.String())
		return rec
	}

	// Create an accepted manual fact and an unused suggested fact.
	desc := "Original description"
	createRec := doJSON(t, w.owner, http.MethodPost, "/api/v1/evidence", map[string]any{
		"title":        "Original title",
		"description":  desc,
		"fact_type_id": w.factType,
		"period":       "2026-Q4",
		"links": []map[string]any{
			{"skill_id": w.sqlSkill, "reason": "Used SQL joins"},
		},
	}, http.StatusCreated)
	var accepted gen.OwnerEvidence
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &accepted))
	require.Equal(t, gen.EvidenceStatusAccepted, accepted.Status)

	unusedSuggestedID := insertSuggestion(t, pool, w, "Unused suggestion")
	rejectedID := insertSuggestion(t, pool, w, "Rejected suggestion")
	doJSON(t, w.owner, http.MethodPost, "/api/v1/evidence/"+rejectedID.String()+"/reject", map[string]any{}, http.StatusOK)

	// Start a draft report without scoring yet.
	reportBase := "/api/v1/me/user-matrices/" + w.track.String() + "/self-assessment"
	periodQuery := "?period=2026-Q4"
	doJSON(t, w.owner, http.MethodPatch, reportBase+periodQuery, map[string]any{
		"items": []assessment.Answer{},
	}, http.StatusOK)

	attachPath := reportBase + "/items/" + w.sqlReq.String() + "/evidence" + periodQuery
	detachPath := reportBase + "/items/" + w.sqlReq.String() + "/evidence/" + accepted.Id.String() + periodQuery
	submitPath := reportBase + "/submit" + periodQuery

	// Suggested, rejected, and foreign facts cannot be attached.
	doJSON(t, w.owner, http.MethodPost, attachPath, map[string]any{"evidence_id": unusedSuggestedID}, http.StatusUnprocessableEntity)
	doJSON(t, w.owner, http.MethodPost, attachPath, map[string]any{"evidence_id": rejectedID}, http.StatusUnprocessableEntity)
	doJSON(t, w.stranger, http.MethodPost, attachPath, map[string]any{"evidence_id": accepted.Id}, http.StatusNotFound)

	// Attach and detach in draft without changing evidence status or deleting it.
	rec := doJSON(t, w.owner, http.MethodPost, attachPath, map[string]any{"evidence_id": accepted.Id}, http.StatusOK)
	var report assessment.Report
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Len(t, report.Items, 1)
	require.Len(t, report.Items[0].Evidence, 1)
	require.Equal(t, accepted.Id, report.Items[0].Evidence[0].EvidenceID)
	require.Nil(t, report.Items[0].Evidence[0].RevisionID)

	rec = doJSON(t, w.owner, http.MethodDelete, detachPath, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Empty(t, report.Items[0].Evidence)

	// Fact still exists and remains accepted.
	rec = doJSON(t, w.owner, http.MethodGet, "/api/v1/evidence/"+accepted.Id.String(), nil, http.StatusOK)
	var afterDetach gen.OwnerEvidence
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &afterDetach))
	require.Equal(t, gen.EvidenceStatusAccepted, afterDetach.Status)

	// Re-attach the fact and try submitting before scoring -> 409.
	doJSON(t, w.owner, http.MethodPost, attachPath, map[string]any{"evidence_id": accepted.Id}, http.StatusOK)
	doJSON(t, w.owner, http.MethodPost, submitPath, nil, http.StatusConflict)

	// Score the item and submit the assessment.
	score := 1
	doJSON(t, w.owner, http.MethodPatch, reportBase+periodQuery, map[string]any{
		"items": []assessment.Answer{{RequirementID: w.sqlReq, Score: &score, Comment: "Backed by fact"}},
	}, http.StatusOK)
	rec = doJSON(t, w.owner, http.MethodPost, submitPath, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Equal(t, "submitted", report.Status)
	require.NotNil(t, report.SubmittedAt)
	require.Len(t, report.Items[0].Evidence, 1)
	require.NotNil(t, report.Items[0].Evidence[0].RevisionID)
	require.NotNil(t, report.Items[0].Evidence[0].Revision)
	require.Equal(t, 1, *report.Items[0].Evidence[0].Revision)
	require.Equal(t, "Original title", report.Items[0].Evidence[0].Title)
	pinnedRevID := *report.Items[0].Evidence[0].RevisionID

	// Edit the evidence after submit; submitted report must keep the original snapshot.
	doJSON(t, w.owner, http.MethodPatch, "/api/v1/evidence/"+accepted.Id.String(), map[string]any{
		"title":       "Updated title",
		"description": "Updated description",
	}, http.StatusOK)

	rec = doJSON(t, w.owner, http.MethodGet, reportBase+periodQuery, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Len(t, report.Items[0].Evidence, 1)
	require.Equal(t, pinnedRevID, *report.Items[0].Evidence[0].RevisionID)
	require.Equal(t, "Original title", report.Items[0].Evidence[0].Title)
	require.NotNil(t, report.Items[0].Evidence[0].Description)
	require.Equal(t, "Original description", *report.Items[0].Evidence[0].Description)
	require.Equal(t, "accepted", report.Items[0].Evidence[0].Status)

	// Deleting a fact used in a submitted assessment is rejected with 409 conflict.
	delRec := doJSON(t, w.owner, http.MethodDelete, "/api/v1/evidence/"+accepted.Id.String(), nil, http.StatusConflict)
	require.Contains(t, delRec.Body.String(), `"code":"conflict"`)
	require.Contains(t, delRec.Body.String(), "submitted assessment")

	// Unused suggested fact is deleted as before.
	doJSON(t, w.owner, http.MethodDelete, "/api/v1/evidence/"+unusedSuggestedID.String(), nil, http.StatusNoContent)

	// Submitted assessment is immutable.
	doJSON(t, w.owner, http.MethodPatch, reportBase+periodQuery, map[string]any{
		"items": []assessment.Answer{{RequirementID: w.sqlReq, Score: &score}},
	}, http.StatusConflict)
	doJSON(t, w.owner, http.MethodPost, attachPath, map[string]any{"evidence_id": accepted.Id}, http.StatusConflict)
	doJSON(t, w.owner, http.MethodDelete, detachPath, nil, http.StatusConflict)
	doJSON(t, w.owner, http.MethodPost, submitPath, nil, http.StatusConflict)

	// Submitting a second period after editing the fact pins revision 2 without touching 2026-Q4.
	q1Query := "?period=2027-Q1"
	doJSON(t, w.owner, http.MethodPatch, reportBase+q1Query, map[string]any{
		"items": []assessment.Answer{{RequirementID: w.sqlReq, Score: &score}},
	}, http.StatusOK)
	doJSON(t, w.owner, http.MethodPost, reportBase+"/items/"+w.sqlReq.String()+"/evidence"+q1Query,
		map[string]any{"evidence_id": accepted.Id}, http.StatusOK)
	rec = doJSON(t, w.owner, http.MethodPost, reportBase+"/submit"+q1Query, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Len(t, report.Items[0].Evidence, 1)
	require.Equal(t, 2, *report.Items[0].Evidence[0].Revision)
	require.Equal(t, "Updated title", report.Items[0].Evidence[0].Title)
	require.Equal(t, "edited", report.Items[0].Evidence[0].Status)

	rec = doJSON(t, w.owner, http.MethodGet, reportBase+periodQuery, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Equal(t, 1, *report.Items[0].Evidence[0].Revision)
	require.Equal(t, "Original title", report.Items[0].Evidence[0].Title)
	require.Equal(t, "accepted", report.Items[0].Evidence[0].Status)

	// Attach the fact to a third period draft, then withdraw it:
	// - withdrawing is allowed and does not mutate past submitted snapshots;
	// - submitting the draft with a now-rejected fact is rejected with 422.
	q2Query := "?period=2027-Q2"
	doJSON(t, w.owner, http.MethodPatch, reportBase+q2Query, map[string]any{
		"items": []assessment.Answer{{RequirementID: w.sqlReq, Score: &score}},
	}, http.StatusOK)
	doJSON(t, w.owner, http.MethodPost, reportBase+"/items/"+w.sqlReq.String()+"/evidence"+q2Query,
		map[string]any{"evidence_id": accepted.Id}, http.StatusOK)

	doJSON(t, w.owner, http.MethodPost, "/api/v1/evidence/"+accepted.Id.String()+"/withdraw", map[string]any{"reason": "outdated"}, http.StatusOK)

	rec = doJSON(t, w.owner, http.MethodGet, reportBase+periodQuery, nil, http.StatusOK)
	report = assessment.Report{}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))
	require.Equal(t, "accepted", report.Items[0].Evidence[0].Status)

	doJSON(t, w.owner, http.MethodPost, reportBase+"/submit"+q2Query, nil, http.StatusUnprocessableEntity)
}
