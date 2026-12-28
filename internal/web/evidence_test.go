package web

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
)

type evidenceTestSession struct {
	demosession.Store
}

func (evidenceTestSession) CreateUser(context.Context, [sha256.Size]byte, time.Time) (uuid.UUID, error) {
	return uuid.New(), nil
}

type evidenceTestStore struct {
	items      []evidence.Evidence
	next       *evidence.Cursor
	accepted   bool
	rejected   bool
	edited     bool
	acceptID   uuid.UUID
	rejectID   uuid.UUID
	editID     uuid.UUID
	editFields evidence.Fields
	lastFilter evidence.Filter
}

func (s *evidenceTestStore) List(_ context.Context, _ uuid.UUID, f evidence.Filter) (evidence.Page, error) {
	s.lastFilter = f
	items := make([]evidence.Evidence, 0, len(s.items))
	for _, item := range s.items {
		if len(f.Statuses) == 0 {
			items = append(items, item)
			continue
		}
		for _, status := range f.Statuses {
			if item.Status == status {
				items = append(items, item)
				break
			}
		}
	}
	page := evidence.Page{Items: items}
	if f.After == nil {
		page.Next = s.next
	}
	return page, nil
}

func (s *evidenceTestStore) find(id uuid.UUID) *evidence.Evidence {
	for i := range s.items {
		if s.items[i].ID == id {
			return &s.items[i]
		}
	}
	return nil
}

func (s *evidenceTestStore) Accept(_ context.Context, _ uuid.UUID, id uuid.UUID) (evidence.Evidence, error) {
	s.accepted = true
	s.acceptID = id
	item := s.find(id)
	if item == nil {
		return evidence.Evidence{}, evidence.ErrNotFound
	}
	item.Status = evidence.StatusAccepted
	return *item, nil
}

func (s *evidenceTestStore) Reject(_ context.Context, _ uuid.UUID, id uuid.UUID, _ string) (evidence.Evidence, error) {
	s.rejected = true
	s.rejectID = id
	item := s.find(id)
	if item == nil {
		return evidence.Evidence{}, evidence.ErrNotFound
	}
	item.Status = evidence.StatusRejected
	return *item, nil
}

func (s *evidenceTestStore) EditFunc(_ context.Context, _ uuid.UUID, id uuid.UUID, apply func(evidence.Fields) (evidence.Fields, error)) (evidence.Evidence, error) {
	s.edited = true
	s.editID = id
	item := s.find(id)
	if item == nil {
		return evidence.Evidence{}, evidence.ErrNotFound
	}
	fields, err := apply(item.Fields)
	if err != nil {
		return evidence.Evidence{}, err
	}
	item.Fields = fields
	item.Status = evidence.StatusEdited
	s.editFields = fields
	return *item, nil
}

type evidenceFactTypeStub []model.FactType

func (s evidenceFactTypeStub) ListFactTypes(context.Context, model.ListFactTypesParams) (model.FactTypePage, error) {
	return model.FactTypePage{Items: s}, nil
}

func testEvidence(id, factTypeID uuid.UUID, status evidence.Status) evidence.Evidence {
	description := "Спроектировал схему взаимодействия сервисов"
	sourceURL := "https://github.com/example/repo/pull/1"
	skillSQL, skillCache := "SQL", "Caching"
	confidenceHigh, confidenceLow := 0.94, 0.4
	proposedBy := uuid.MustParse("0193a1f0-6f4e-7c2a-9b31-2e6d0b8f4c13")
	return evidence.Evidence{
		ID: id,
		Fields: evidence.Fields{
			Title:       "Спроектировал event-driven migration",
			Description: &description,
			FactTypeID:  factTypeID,
			PeriodFrom:  time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
			PeriodTo:    time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			SourceURL:   &sourceURL,
		},
		FactTypeName: "Code Review",
		Source:       "github",
		Status:       status,
		Matches: []evidence.Match{
			{ID: uuid.New(), SkillName: &skillSQL, Confidence: &confidenceHigh, Reason: "Показал понимание SQL", ProposedBy: proposedBy},
			{ID: uuid.New(), SkillName: &skillCache, Confidence: &confidenceLow, Reason: "Добавил кэш", ProposedBy: proposedBy},
		},
	}
}

func newEvidenceTestRouter(t *testing.T, store EvidenceStore, factTypes []model.FactType) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	h, err := New(log, Options{
		EvidenceStore:  store,
		FactTypes:      evidenceFactTypeStub(factTypes),
		HomeMiddleware: demosession.Middleware(evidenceTestSession{}, log, false),
	})
	require.NoError(t, err)
	r := chi.NewRouter()
	h.Routes(r)
	return r
}

func TestEvidenceQueueShowsCardAndPrimarySkill(t *testing.T) {
	factTypeID := uuid.New()
	store := &evidenceTestStore{items: []evidence.Evidence{testEvidence(uuid.New(), factTypeID, evidence.StatusSuggested)}}
	router := newEvidenceTestRouter(t, store, []model.FactType{{ID: factTypeID, Key: "code-review", Name: "Code Review"}})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/evidence?status=suggested", nil))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	require.Contains(t, body, "Очередь подтверждений")
	require.Contains(t, body, "Спроектировал event-driven migration")
	require.Contains(t, body, "Code Review")
	require.Contains(t, body, "SQL")
	require.Contains(t, body, "94%")
	require.Contains(t, body, "и ещё 1")
	require.Contains(t, body, "Все предложенные компетенции (2)")
	require.Contains(t, body, "Caching")
	require.Contains(t, body, "Принять")
	require.Contains(t, body, "Отклонить")
	require.Contains(t, body, "Исправить")
	require.Contains(t, body, `hx-post="/evidence/`)
	require.Contains(t, body, "предложено: агент")
	require.NotContains(t, body, "0193a1f0-6f4e-7c2a-9b31-2e6d0b8f4c13")
	require.Len(t, store.lastFilter.Statuses, 1)
	require.Equal(t, evidence.StatusSuggested, store.lastFilter.Statuses[0])
}

func TestEvidenceAchievementsPage(t *testing.T) {
	factTypeID := uuid.New()
	accepted := testEvidence(uuid.New(), factTypeID, evidence.StatusAccepted)
	accepted.Title = "Принятое достижение"
	edited := testEvidence(uuid.New(), factTypeID, evidence.StatusEdited)
	edited.Title = "Исправленное достижение"
	store := &evidenceTestStore{items: []evidence.Evidence{accepted, edited}}
	router := newEvidenceTestRouter(t, store, []model.FactType{{ID: factTypeID, Key: "code-review", Name: "Code Review"}})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/evidence?status=accepted", nil))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	require.Contains(t, body, "Мои достижения")
	require.Contains(t, body, "Принятое достижение")
	require.Contains(t, body, "Исправленное достижение")
	require.Contains(t, body, "accepted")
	require.Contains(t, body, "edited")
	require.NotContains(t, body, "Принять")
	require.ElementsMatch(t, []evidence.Status{evidence.StatusAccepted, evidence.StatusEdited}, store.lastFilter.Statuses)
}

func TestEvidenceEmptyQueueShowsMessage(t *testing.T) {
	router := newEvidenceTestRouter(t, &evidenceTestStore{}, nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/evidence?status=suggested", nil))

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	body := rec.Body.String()
	require.Contains(t, body, "Очередь пуста")
	require.Contains(t, body, "Предложений от AI-агента пока нет")
}

func TestEvidenceActionsUpdateQueueWithHTMX(t *testing.T) {
	factTypeID := uuid.New()
	itemID := uuid.New()
	newFactTypeID := uuid.New()
	store := &evidenceTestStore{items: []evidence.Evidence{testEvidence(itemID, factTypeID, evidence.StatusSuggested)}}
	router := newEvidenceTestRouter(t, store, []model.FactType{
		{ID: factTypeID, Key: "code-review", Name: "Code Review"},
		{ID: newFactTypeID, Key: "migration", Name: "Migration"},
	})

	post := func(path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	accept := post("/evidence/"+itemID.String()+"/accept?status=suggested", url.Values{})
	require.Equal(t, http.StatusOK, accept.Code, accept.Body.String())
	require.True(t, store.accepted)
	require.Equal(t, itemID, store.acceptID)
	require.Contains(t, accept.Body.String(), "Очередь пуста")

	// A fresh suggested item exercises reject and edit independently.
	store.items = []evidence.Evidence{testEvidence(itemID, factTypeID, evidence.StatusSuggested)}
	reject := post("/evidence/"+itemID.String()+"/reject?status=suggested", url.Values{})
	require.Equal(t, http.StatusOK, reject.Code, reject.Body.String())
	require.True(t, store.rejected)
	require.Contains(t, reject.Body.String(), "Очередь пуста")

	store.items = []evidence.Evidence{testEvidence(itemID, factTypeID, evidence.StatusSuggested)}
	form := url.Values{
		"title":        {"  Исправленное достижение  "},
		"description":  {"  Новое описание  "},
		"fact_type_id": {newFactTypeID.String()},
		"period_from":  {"2026-10-01"},
		"period_to":    {"2026-12-31"},
		"source_url":   {"  https://example.com/pr/2  "},
	}
	edit := post("/evidence/"+itemID.String()+"/edit?status=suggested", form)
	require.Equal(t, http.StatusOK, edit.Code, edit.Body.String())
	require.True(t, store.edited)
	require.Equal(t, itemID, store.editID)
	require.Equal(t, "Исправленное достижение", store.editFields.Title)
	require.Equal(t, "Новое описание", *store.editFields.Description)
	require.Equal(t, newFactTypeID, store.editFields.FactTypeID)
	require.Equal(t, "https://example.com/pr/2", *store.editFields.SourceURL)
	require.Contains(t, edit.Body.String(), "Очередь пуста")

	// An edited fact is an accepted one and must be visible on the achievements page.
	achievements := httptest.NewRecorder()
	router.ServeHTTP(achievements, httptest.NewRequest(http.MethodGet, "/evidence?status=accepted", nil))
	require.Equal(t, http.StatusOK, achievements.Code, achievements.Body.String())
	require.Contains(t, achievements.Body.String(), "Исправленное достижение")
	require.Contains(t, achievements.Body.String(), "edited")
}

func TestEvidencePaginationUsesCursor(t *testing.T) {
	factTypeID := uuid.New()
	cursor := &evidence.Cursor{
		CreatedAt: time.Date(2026, 12, 10, 12, 30, 0, 0, time.UTC),
		ID:        uuid.New(),
	}
	store := &evidenceTestStore{
		items: []evidence.Evidence{testEvidence(uuid.New(), factTypeID, evidence.StatusSuggested)},
		next:  cursor,
	}
	router := newEvidenceTestRouter(t, store, []model.FactType{{ID: factTypeID, Key: "code-review", Name: "Code Review"}})

	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/evidence?status=suggested", nil))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Contains(t, first.Body.String(), "Показать ещё")

	nextURL := evidenceNextHref(evidence.StatusSuggested, cursor)
	second := httptest.NewRecorder()
	router.ServeHTTP(second, httptest.NewRequest(http.MethodGet, nextURL, nil))
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	require.NotNil(t, store.lastFilter.After)
	require.Equal(t, cursor.ID, store.lastFilter.After.ID)
	require.Equal(t, cursor.CreatedAt, store.lastFilter.After.CreatedAt)

	bad := httptest.NewRecorder()
	router.ServeHTTP(bad, httptest.NewRequest(http.MethodGet, "/evidence?status=suggested&cursor=not-a-cursor", nil))
	require.Equal(t, http.StatusBadRequest, bad.Code, bad.Body.String())
}

func TestEvidenceProposerLabel(t *testing.T) {
	owner := uuid.New()
	other := uuid.New()
	skill := "SQL"
	confidence := 0.9
	views, _ := evidenceMatchViews([]evidence.Match{
		{SkillName: &skill, Confidence: &confidence, ProposedBy: owner},
		{SkillName: &skill, Confidence: &confidence, ProposedBy: other},
	}, owner)
	require.Equal(t, "вы", views[0].ProposedBy)
	require.Equal(t, "агент", views[1].ProposedBy)
}
