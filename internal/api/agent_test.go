package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/agent"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

type memoryAgentStore struct {
	mu           sync.Mutex
	ownerID      uuid.UUID
	tracks       []agent.TrackChoice
	contexts     map[uuid.UUID]agent.GrowthContext
	factTypes    map[string]bool
	evidences    []agent.Evidence
	byExternalID map[string]uuid.UUID
	createCalls  int
	failNext     error
}

func newMemoryAgentStore() *memoryAgentStore {
	ownerID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000001")
	trackID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000002")
	matrixID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000003")
	verID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000004")
	curLvlID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000005")
	tgtLvlID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000006")
	groupID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000007")
	skill1ID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000008")
	skill2ID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000009")
	reqID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000010")
	sigID := uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000011")

	ctxData := agent.GrowthContext{
		User:          agent.User{ID: ownerID, DisplayName: "Test User"},
		UserMatrixID:  trackID,
		Matrix:        agent.Matrix{ID: matrixID, Name: "Backend Engineer"},
		MatrixVersion: agent.MatrixVersion{ID: verID, VersionNo: 1, Status: "published"},
		CurrentLevel:  agent.Level{ID: curLvlID, Key: "e3", Name: "E3", Order: 3},
		TargetLevel:   agent.Level{ID: tgtLvlID, Key: "e4", Name: "E4", Order: 4},
		Competencies:  []agent.Competency{{ID: groupID, Name: "Architecture", Weight: 1, Order: 1}},
		Skills: []agent.Skill{
			{ID: skill1ID, Key: "go", Name: "Go", Scope: "system", GroupID: groupID, Active: true},
			{ID: skill2ID, Key: "dup-key", Name: "Dup 1", Scope: "system", GroupID: groupID, Active: true},
			{ID: uuid.MustParse("0193b1d0-6f4e-7c2a-9b31-000000000012"), Key: "dup-key", Name: "Dup 2", Scope: "personal", GroupID: groupID, Active: true},
		},
		Requirements: []agent.Requirement{
			{
				ID:            reqID,
				SkillID:       skill1ID,
				LevelID:       tgtLvlID,
				Description:   "Design resilient services",
				CriterionText: "Design resilient services",
				Required:      true,
				Critical:      false,
				Weight:        1,
			},
		},
		Signals:   []agent.Signal{{ID: sigID, SkillID: skill1ID, Description: "Service design doc"}},
		FactTypes: []agent.FactType{{Key: "pull-request", Name: "Pull Request"}},
	}

	return &memoryAgentStore{
		ownerID: ownerID,
		tracks: []agent.TrackChoice{
			{ID: trackID, MatrixName: "Backend Engineer", CurrentLevelName: "E3", TargetLevelName: "E4"},
		},
		contexts:     map[uuid.UUID]agent.GrowthContext{trackID: ctxData},
		factTypes:    map[string]bool{"pull-request": true},
		byExternalID: make(map[string]uuid.UUID),
	}
}

func (m *memoryAgentStore) ResolveOwner(_ context.Context, configured uuid.UUID) (uuid.UUID, error) {
	if configured == uuid.Nil {
		return uuid.Nil, agent.ErrAgentOwnerNotFound
	}
	return configured, nil
}

func (m *memoryAgentStore) ListActiveTracks(_ context.Context, _ uuid.UUID) ([]agent.TrackChoice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failNext != nil {
		err := m.failNext
		m.failNext = nil
		return nil, err
	}
	return append([]agent.TrackChoice(nil), m.tracks...), nil
}

func (m *memoryAgentStore) LoadGrowthContext(_ context.Context, q agent.GrowthContextQuery) (agent.GrowthContext, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.failNext != nil {
		err := m.failNext
		m.failNext = nil
		return agent.GrowthContext{}, err
	}
	if q.UserMatrixID == nil {
		return agent.GrowthContext{}, agent.ErrTrackNotFound
	}
	ctxData, ok := m.contexts[*q.UserMatrixID]
	if !ok {
		return agent.GrowthContext{}, agent.ErrTrackNotFound
	}

	var filtered []agent.Evidence
	for _, ev := range m.evidences {
		if q.Period != nil && (ev.PeriodFrom.After(q.Period.To) || ev.PeriodTo.Before(q.Period.From)) {
			continue
		}
		if q.Cursor != nil {
			if ev.CreatedAt.After(q.Cursor.CreatedAt) {
				continue
			}
			if ev.CreatedAt.Equal(q.Cursor.CreatedAt) && ev.ID.String() >= q.Cursor.ID.String() {
				continue
			}
		}
		filtered = append(filtered, ev)
	}

	var next *agent.EvidenceCursor
	if len(filtered) > q.Limit {
		filtered = filtered[:q.Limit]
		last := filtered[len(filtered)-1]
		next = &agent.EvidenceCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if filtered == nil {
		filtered = []agent.Evidence{}
	}
	ctxData.Evidence = agent.EvidencePage{Items: filtered, NextCursor: next}
	return ctxData, nil
}

func (m *memoryAgentStore) LoadTrackValidationContext(_ context.Context, _ uuid.UUID, trackID uuid.UUID) (agent.TrackValidationContext, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ctxData, ok := m.contexts[trackID]
	if !ok {
		return agent.TrackValidationContext{}, agent.ErrTrackNotFound
	}
	out := agent.TrackValidationContext{
		UserMatrixID:    trackID,
		MatrixVersionID: ctxData.MatrixVersion.ID,
		SkillsByID:      make(map[uuid.UUID]agent.Skill),
		SkillsByKey:     make(map[string][]agent.Skill),
		Requirements:    make(map[uuid.UUID]agent.Requirement),
	}
	for _, s := range ctxData.Skills {
		out.SkillsByID[s.ID] = s
		out.SkillsByKey[s.Key] = append(out.SkillsByKey[s.Key], s)
	}
	for _, r := range ctxData.Requirements {
		out.Requirements[r.ID] = r
	}
	return out, nil
}

func (m *memoryAgentStore) FactTypeExists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.factTypes[key], nil
}

func (m *memoryAgentStore) FindEvidenceByExternalID(_ context.Context, _ uuid.UUID, externalID string) (uuid.UUID, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failNext != nil {
		err := m.failNext
		m.failNext = nil
		return uuid.Nil, false, err
	}
	id, ok := m.byExternalID[externalID]
	return id, ok, nil
}

func (m *memoryAgentStore) CreateEvidence(_ context.Context, input agent.CreateEvidenceInput) (uuid.UUID, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.byExternalID[input.ExternalID]; ok {
		return existing, false, nil
	}
	m.createCalls++
	id := uuid.New()
	ext := input.ExternalID
	m.byExternalID[ext] = id
	m.evidences = append([]agent.Evidence{{
		ID:          id,
		ExternalID:  &ext,
		Title:       input.Title,
		Description: input.Description,
		FactType:    input.FactType,
		Period:      agent.FormatQuarter(input.PeriodFrom, input.PeriodTo),
		PeriodFrom:  input.PeriodFrom,
		PeriodTo:    input.PeriodTo,
		Source:      input.Source,
		SourceURL:   input.SourceURL,
		Status:      "suggested",
		CreatedAt:   time.Now().UTC(),
	}}, m.evidences...)
	return id, true, nil
}

type idemRecord struct {
	fingerprint string
	status      string
	respStatus  int
	respBody    []byte
}

type memoryIdempotencyStore struct {
	mu   sync.Mutex
	keys map[string]idemRecord
}

func newMemoryIdempotencyStore() *memoryIdempotencyStore {
	return &memoryIdempotencyStore{keys: make(map[string]idemRecord)}
}

func (m *memoryIdempotencyStore) Acquire(_ context.Context, ownerID uuid.UUID, key, fingerprint string, _ time.Duration) (agent.IdempotencyAcquireResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := ownerID.String() + ":" + key
	if rec, ok := m.keys[k]; ok {
		if rec.fingerprint != fingerprint {
			return agent.IdempotencyAcquireResult{}, agent.ErrIdempotencyKeyReused
		}
		if rec.status == "in_progress" {
			return agent.IdempotencyAcquireResult{}, agent.ErrIdempotencyInProgress
		}
		return agent.IdempotencyAcquireResult{
			State:          agent.IdempotencyReplay,
			ResponseStatus: rec.respStatus,
			ResponseBody:   rec.respBody,
		}, nil
	}
	m.keys[k] = idemRecord{fingerprint: fingerprint, status: "in_progress"}
	return agent.IdempotencyAcquireResult{State: agent.IdempotencyAcquired}, nil
}

func (m *memoryIdempotencyStore) Complete(_ context.Context, ownerID uuid.UUID, key string, status int, body []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := ownerID.String() + ":" + key
	rec := m.keys[k]
	rec.status = "completed"
	rec.respStatus = status
	rec.respBody = append([]byte(nil), body...)
	m.keys[k] = rec
	return nil
}

func (m *memoryIdempotencyStore) Release(_ context.Context, ownerID uuid.UUID, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := ownerID.String() + ":" + key
	if rec, ok := m.keys[k]; ok && rec.status == "in_progress" {
		delete(m.keys, k)
	}
	return nil
}

func newTestAgentRouterWithLog(store *memoryAgentStore, idem *memoryIdempotencyStore, log *slog.Logger, scopes ...string) http.Handler {
	r := chi.NewRouter()
	r.Use(httpmw.RequestID)
	if log != nil {
		r.Use(httpmw.AccessLog(log))
	}
	svc := agent.NewService(store, idem, store.ownerID)
	RegisterAgentRoutes(r, svc, AgentAuthConfig{
		Token:  "scr_test_token_secret_777",
		Scopes: scopes,
	}, log)
	return r
}

func newTestAgentRouter(store *memoryAgentStore, idem *memoryIdempotencyStore, scopes ...string) http.Handler {
	return newTestAgentRouterWithLog(store, idem, nil, scopes...)
}

func TestGetGrowthContext_LimitCapCursorAndAutoTrackConsistency(t *testing.T) {
	store := newMemoryAgentStore()
	base := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 205; i++ {
		ext := fmt.Sprintf("github:org/repo:pr:%d", i)
		store.evidences = append(store.evidences, agent.Evidence{
			ID:         uuid.New(),
			ExternalID: &ext,
			Title:      fmt.Sprintf("PR %d", i),
			FactType:   "pull-request",
			PeriodFrom: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			PeriodTo:   time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
			Source:     "github",
			Status:     "suggested",
			CreatedAt:  base.Add(-time.Duration(i) * time.Minute),
		})
	}

	router := newTestAgentRouter(store, newMemoryIdempotencyStore(), "matrix:read", "evidence:read")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/growth-context?limit=500", nil)
	req.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"readiness", "gaps", "assessments"} {
		if _, exists := raw[forbidden]; exists {
			t.Fatalf("growth-context must not contain %q", forbidden)
		}
	}

	var resp GrowthContext
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Evidence.Items) != 200 {
		t.Fatalf("evidence count = %d, want 200", len(resp.Evidence.Items))
	}
	if resp.Evidence.NextCursor == nil || *resp.Evidence.NextCursor == "" {
		t.Fatal("expected non-empty next_cursor")
	}

	// Fetch second page via cursor WITH explicit user_matrix_id from page 1 response (auto-selected on page 1).
	req2 := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/api/v1/me/growth-context?user_matrix_id=%s&limit=500&cursor=%s", resp.UserMatrixID, *resp.Evidence.NextCursor),
		nil)
	req2.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("page 2 status = %d, want 200; body=%s", rec2.Code, rec2.Body.String())
	}
	var resp2 GrowthContext
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if len(resp2.Evidence.Items) != 5 {
		t.Fatalf("page 2 evidence count = %d, want 5", len(resp2.Evidence.Items))
	}

	// Changing period filter while reusing cursor -> 422 invalid_cursor.
	reqBadFilter := httptest.NewRequest(http.MethodGet,
		"/api/v1/me/growth-context?period=2026-Q3&cursor="+*resp.Evidence.NextCursor, nil)
	reqBadFilter.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	recBadFilter := httptest.NewRecorder()
	router.ServeHTTP(recBadFilter, reqBadFilter)
	if recBadFilter.Code != http.StatusUnprocessableEntity {
		t.Fatalf("changed period cursor status = %d, want 422", recBadFilter.Code)
	}
	var badCurProb agentProblemBody
	_ = json.Unmarshal(recBadFilter.Body.Bytes(), &badCurProb)
	if badCurProb.Code != "invalid_cursor" {
		t.Fatalf("code = %q, want invalid_cursor", badCurProb.Code)
	}
}

func TestGetGrowthContext_MultipleTracks422AndMissingTrack404(t *testing.T) {
	store := newMemoryAgentStore()
	store.tracks = append(store.tracks, agent.TrackChoice{
		ID: uuid.New(), MatrixName: "SRE", CurrentLevelName: "Middle", TargetLevelName: "Senior",
	})
	router := newTestAgentRouter(store, newMemoryIdempotencyStore(), "matrix:read", "evidence:read")

	// Multiple tracks without user_matrix_id -> 422 with available_tracks.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/growth-context", nil)
	req.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422; body=%s", rec.Code, rec.Body.String())
	}
	var prob agentProblemBody
	if err := json.Unmarshal(rec.Body.Bytes(), &prob); err != nil {
		t.Fatal(err)
	}
	if len(prob.AvailableTracks) != 2 {
		t.Fatalf("available_tracks len = %d, want 2", len(prob.AvailableTracks))
	}

	// Unknown track -> 404 with OpenAPI code "not_found".
	req404 := httptest.NewRequest(http.MethodGet, "/api/v1/me/growth-context?user_matrix_id=0193b1d0-6f4e-7c2a-9b31-999999999999", nil)
	req404.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404; body=%s", rec404.Code, rec404.Body.String())
	}
	var prob404 agentProblemBody
	if err := json.Unmarshal(rec404.Body.Bytes(), &prob404); err != nil {
		t.Fatal(err)
	}
	if prob404.Code != "not_found" {
		t.Fatalf("404 code = %q, want not_found", prob404.Code)
	}
}

func TestImportEvidenceBatch_IdempotencyPerItemIsolationAndValidation(t *testing.T) {
	store := newMemoryAgentStore()
	idem := newMemoryIdempotencyStore()
	router := newTestAgentRouter(store, idem, "evidence:write")

	trackID := "0193b1d0-6f4e-7c2a-9b31-000000000002"
	reqID := "0193b1d0-6f4e-7c2a-9b31-000000000010"

	// Mix of:
	// [0] valid item -> created
	// [1] ambiguous skill_key -> invalid (items[1].matches[0].skill_key = ambiguous_skill_key)
	// [2] stale criterion (non-null override on base criterion) -> invalid (items[2].matches[0] = stale_criterion)
	// [3] missing override_revision with requirement_id -> invalid (items[3].matches[0] = required)
	// [4] malformed type inside item (external_id: 12345, requirement_id: "bad-uuid") -> invalid with external_id: null (does NOT 400 the batch!)
	// [5] unknown fact_type -> invalid (items[5].fact_type = unknown_key)
	payload := fmt.Sprintf(`{
		"period": "2026-Q3",
		"user_matrix_id": "%s",
		"items": [
			{
				"external_id": "github:org/repo:pr:1",
				"title": "Implemented service",
				"fact_type": "pull-request",
				"source": "github",
				"matches": [
					{
						"requirement_id": "%s",
						"override_id": null,
						"override_revision": null,
						"confidence": 0.9,
						"reason": "Direct match"
					}
				]
			},
			{
				"external_id": "github:org/repo:pr:2",
				"title": "Ambiguous skill",
				"fact_type": "pull-request",
				"source": "github",
				"matches": [
					{
						"skill_key": "dup-key",
						"confidence": 0.7,
						"reason": "Ambiguous"
					}
				]
			},
			{
				"external_id": "github:org/repo:pr:3",
				"title": "Stale override",
				"fact_type": "pull-request",
				"source": "github",
				"matches": [
					{
						"requirement_id": "%s",
						"override_id": "0193b1d0-6f4e-7c2a-9b31-000000000099",
						"override_revision": 2,
						"confidence": 0.8,
						"reason": "Stale"
					}
				]
			},
			{
				"external_id": "github:org/repo:pr:4",
				"title": "Missing override fields",
				"fact_type": "pull-request",
				"source": "github",
				"matches": [
					{
						"requirement_id": "%s",
						"confidence": 0.8,
						"reason": "Missing override pair"
					}
				]
			},
			{
				"external_id": 12345,
				"title": "Type error in item",
				"fact_type": "pull-request",
				"source": "github",
				"matches": [
					{
						"requirement_id": "not-a-uuid",
						"confidence": 0.8,
						"reason": "Bad uuid"
					}
				]
			},
			{
				"external_id": "github:org/repo:pr:6",
				"title": "Unknown fact type",
				"fact_type": "speedup",
				"source": "github",
				"matches": []
			}
		]
	}`, trackID, reqID, reqID, reqID)

	// 1. Missing Idempotency-Key -> 400 idempotency_key_required.
	reqNoKey := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(payload))
	reqNoKey.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	recNoKey := httptest.NewRecorder()
	router.ServeHTTP(recNoKey, reqNoKey)
	if recNoKey.Code != http.StatusBadRequest {
		t.Fatalf("missing key status = %d, want 400", recNoKey.Code)
	}

	// 2. First valid request -> 200 (item 0 created, items 1..5 invalid with full indexed field paths).
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(payload))
	req1.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	req1.Header.Set("Idempotency-Key", "key-1")
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("first batch status = %d, want 200; body=%s", rec1.Code, rec1.Body.String())
	}
	if rec1.Header().Get("Idempotent-Replayed") != "" {
		t.Fatal("first request must not set Idempotent-Replayed")
	}
	var resp1 EvidenceBatchResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if len(resp1.Items) != 6 || resp1.Items[0].Status != "created" {
		t.Fatalf("unexpected batch response: %+v", resp1)
	}
	createdID := *resp1.Items[0].EvidenceID

	if got := resp1.Items[1].Errors[0]; got.Code != "ambiguous_skill_key" || got.Field != "items[1].matches[0].skill_key" {
		t.Fatalf("item[1] error = %+v, want items[1].matches[0].skill_key ambiguous_skill_key", got)
	}
	if got := resp1.Items[2].Errors[0]; got.Code != "stale_criterion" || got.Field != "items[2].matches[0]" {
		t.Fatalf("item[2] error = %+v, want items[2].matches[0] stale_criterion", got)
	}
	if got := resp1.Items[3].Errors[0]; got.Code != "required" || got.Field != "items[3].matches[0]" {
		t.Fatalf("item[3] error = %+v, want items[3].matches[0] required", got)
	}
	if resp1.Items[4].Status != "invalid" || resp1.Items[4].ExternalID != nil {
		t.Fatalf("item[4] = %+v, want status=invalid and external_id=nil", resp1.Items[4])
	}
	if got := resp1.Items[5].Errors[0]; got.Code != "unknown_key" || got.Field != "items[5].fact_type" {
		t.Fatalf("item[5] error = %+v, want items[5].fact_type unknown_key", got)
	}

	// 3. Replay with same key & body -> Idempotent-Replayed: true, no extra createCalls.
	reqReplay := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(payload))
	reqReplay.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqReplay.Header.Set("Idempotency-Key", "key-1")
	recReplay := httptest.NewRecorder()
	router.ServeHTTP(recReplay, reqReplay)
	if recReplay.Code != http.StatusOK || recReplay.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay failed: status=%d header=%q", recReplay.Code, recReplay.Header().Get("Idempotent-Replayed"))
	}
	if store.createCalls != 1 {
		t.Fatalf("createCalls = %d, want 1", store.createCalls)
	}

	// 4. Same key with different body -> 422 idempotency_key_reused.
	reqReused := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(`{"period":"2026-Q4","items":[]}`))
	reqReused.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqReused.Header.Set("Idempotency-Key", "key-1")
	recReused := httptest.NewRecorder()
	router.ServeHTTP(recReused, reqReused)
	if recReused.Code != http.StatusUnprocessableEntity {
		t.Fatalf("reused key status = %d, want 422; body=%s", recReused.Code, recReused.Body.String())
	}

	// 5. New key with same external_id -> duplicate with existing evidence_id.
	dupPayload := `{"period":"2026-Q3","items":[{"external_id":"github:org/repo:pr:1","title":"Changed","fact_type":"pull-request","source":"github","matches":[]}]}`
	reqDup := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(dupPayload))
	reqDup.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqDup.Header.Set("Idempotency-Key", "key-2")
	recDup := httptest.NewRecorder()
	router.ServeHTTP(recDup, reqDup)
	if recDup.Code != http.StatusOK {
		t.Fatalf("dup status = %d, want 200; body=%s", recDup.Code, recDup.Body.String())
	}
	var respDup EvidenceBatchResponse
	if err := json.Unmarshal(recDup.Body.Bytes(), &respDup); err != nil {
		t.Fatal(err)
	}
	if respDup.Items[0].Status != "duplicate" || *respDup.Items[0].EvidenceID != createdID {
		t.Fatalf("expected duplicate with %s, got %+v", createdID, respDup.Items[0])
	}

	// 6. 5xx error is NOT cached under Idempotency-Key (subsequent retry succeeds).
	store.failNext = errors.New("transient db error")
	retryPayload := `{"period":"2026-Q3","items":[{"external_id":"github:org/repo:pr:77","title":"Retryable","fact_type":"pull-request","source":"github","matches":[]}]}`
	req500 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(retryPayload))
	req500.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	req500.Header.Set("Idempotency-Key", "key-500")
	rec500 := httptest.NewRecorder()
	router.ServeHTTP(rec500, req500)
	if rec500.Code != http.StatusInternalServerError {
		t.Fatalf("5xx status = %d, want 500", rec500.Code)
	}

	reqRetryAfter500 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(retryPayload))
	reqRetryAfter500.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqRetryAfter500.Header.Set("Idempotency-Key", "key-500")
	recRetryAfter500 := httptest.NewRecorder()
	router.ServeHTTP(recRetryAfter500, reqRetryAfter500)
	if recRetryAfter500.Code != http.StatusOK || recRetryAfter500.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("retry after 500 status = %d replayed=%q, want fresh 200", recRetryAfter500.Code, recRetryAfter500.Header().Get("Idempotent-Replayed"))
	}

	// 7. 101 items -> 422 validation_failed.
	items101 := make([]map[string]any, 101)
	for i := range items101 {
		items101[i] = map[string]any{
			"external_id": fmt.Sprintf("github:org/repo:pr:%d", i+100),
			"title":       "Item",
			"fact_type":   "pull-request",
			"source":      "github",
			"matches":     []any{},
		}
	}
	body101, _ := json.Marshal(map[string]any{"period": "2026-Q3", "items": items101})
	req101 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", bytes.NewReader(body101))
	req101.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	req101.Header.Set("Idempotency-Key", "key-101")
	rec101 := httptest.NewRecorder()
	router.ServeHTTP(rec101, req101)
	if rec101.Code != http.StatusUnprocessableEntity {
		t.Fatalf("101 items status = %d, want 422", rec101.Code)
	}

	// 8. Body > 1 MiB -> 413 payload_too_large.
	oversized := bytes.Repeat([]byte("a"), (1<<20)+100)
	reqBig := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", bytes.NewReader(oversized))
	reqBig.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqBig.Header.Set("Idempotency-Key", "key-big")
	recBig := httptest.NewRecorder()
	router.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", recBig.Code)
	}

	// 9. In-progress conflict -> 409 with Retry-After.
	idem.keys[store.ownerID.String()+":key-busy"] = idemRecord{
		fingerprint: requestFingerprint(http.MethodPost, "/api/v1/evidence/batch", []byte(dupPayload)),
		status:      "in_progress",
	}
	reqBusy := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(dupPayload))
	reqBusy.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	reqBusy.Header.Set("Idempotency-Key", "key-busy")
	recBusy := httptest.NewRecorder()
	router.ServeHTTP(recBusy, reqBusy)
	if recBusy.Code != http.StatusConflict || recBusy.Header().Get("Retry-After") == "" {
		t.Fatalf("in_progress failed: status=%d Retry-After=%q", recBusy.Code, recBusy.Header().Get("Retry-After"))
	}
}

func TestAgentAPI_NoTokenOrBodyLeakInLogs(t *testing.T) {
	store := newMemoryAgentStore()
	idem := newMemoryIdempotencyStore()
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	router := newTestAgentRouterWithLog(store, idem, log, "evidence:write")

	const secretBodyMarker = "SUPER_SECRET_BODY_PAYLOAD_MARKER_999"
	const wrongToken = "scr_leaked_candidate_token_888"

	// 401 with wrong token
	req401 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(secretBodyMarker))
	req401.Header.Set("Authorization", "Bearer "+wrongToken)
	req401.Header.Set("Idempotency-Key", "leak-1")
	router.ServeHTTP(httptest.NewRecorder(), req401)

	// 500 internal error with valid token and sensitive body
	store.failNext = errors.New("simulated database failure")
	body500 := fmt.Sprintf(`{"period":"2026-Q3","items":[{"external_id":"github:a:1","title":"%s","fact_type":"pull-request","source":"github","matches":[]}]}`, secretBodyMarker)
	req500 := httptest.NewRequest(http.MethodPost, "/api/v1/evidence/batch", strings.NewReader(body500))
	req500.Header.Set("Authorization", "Bearer scr_test_token_secret_777")
	req500.Header.Set("Idempotency-Key", "leak-2")
	router.ServeHTTP(httptest.NewRecorder(), req500)

	logged := logBuf.String()
	for _, secret := range []string{"scr_test_token_secret_777", wrongToken, secretBodyMarker} {
		if strings.Contains(logged, secret) {
			t.Fatalf("log output leaked sensitive value %q:\n%s", secret, logged)
		}
	}
}
