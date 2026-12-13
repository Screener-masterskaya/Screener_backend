package seed

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testRequirements строит набор требований как у Backend-матрицы:
// 15 навыков × 4 уровня, по одному требованию на уровень.
func testRequirements() []Requirement {
	var reqs []Requirement
	for skill := 0; skill < 15; skill++ {
		for level := 1; level <= 4; level++ {
			reqs = append(reqs, Requirement{
				ID:            uuid.NewSHA1(uuid.Nil, []byte{byte(skill), byte(level)}),
				Description:   "Проверяемое требование",
				LevelPosition: level,
			})
		}
	}
	return reqs
}

func TestPlanItemsCoverageAndScores(t *testing.T) {
	reqs := testRequirements()
	items := planItems(reqs, 2, 3)
	require.Len(t, items, len(reqs))

	answered, zero, maxScore := 0, 0, 0
	for i, item := range items {
		assert.Equal(t, reqs[i].ID, item.RequirementID)
		assert.NotEmpty(t, item.Criterion)
		if item.Score == nil {
			continue
		}
		answered++
		assert.GreaterOrEqual(t, *item.Score, 0)
		assert.LessOrEqual(t, *item.Score, 4)
		if *item.Score == 0 {
			zero++
		}
		if *item.Score > maxScore {
			maxScore = *item.Score
		}
	}

	// 60–70% требований заполнено, оценки не все нулевые и не все максимальные.
	assert.InDelta(t, 65, 100*answered/len(items), 1)
	assert.Greater(t, answered-zero, 0, "есть ненулевые оценки: ненулевой current на розе ветров")
	assert.Less(t, maxScore, 4, "не все оценки максимальные")
	assert.Greater(t, zero, 0, "есть нулевые оценки: реальные пробелы")
}

func TestPlanItemsSkillsBelowTarget(t *testing.T) {
	items := planItems(testRequirements(), 2, 3)

	// Навык = четыре подряд идущих требования (по одному на уровень).
	belowTarget := 0
	for skill := 0; skill < len(items)/4; skill++ {
		answeredOnTarget := 0
		below := false
		for _, item := range items[skill*4 : skill*4+4] {
			if item.Score == nil {
				continue
			}
			// Требование целевого уровня (третье в группе навыка).
			if item.RequirementID == items[skill*4+2].RequirementID {
				answeredOnTarget++
				if *item.Score < 3 {
					below = true
				}
			}
		}
		if below && answeredOnTarget > 0 {
			belowTarget++
		}
	}
	assert.GreaterOrEqual(t, belowTarget, 3, "минимум 3 навыка ниже target")
}

func TestPlanItemsDeterministic(t *testing.T) {
	first := planItems(testRequirements(), 2, 3)
	second := planItems(testRequirements(), 2, 3)
	require.Equal(t, first, second)
}

// fakeWriter — мок Writer в памяти: проверяет логику Apply без PostgreSQL.
type fakeWriter struct {
	users       map[string]int // user key -> число upsert'ов
	tracks      map[uuid.UUID]int
	assessments map[uuid.UUID]bool
	insertCalls int
	inserted    map[uuid.UUID][]Item
	version     Version
	reqs        []Requirement
	missing     map[string]bool // матрицы без опубликованной версии
}

func newFakeWriter() *fakeWriter {
	return &fakeWriter{
		users:       map[string]int{},
		tracks:      map[uuid.UUID]int{},
		assessments: map[uuid.UUID]bool{},
		inserted:    map[uuid.UUID][]Item{},
		version: Version{
			ID: uuid.NewSHA1(uuid.Nil, []byte("backend-v1")),
			Levels: []Level{
				{ID: uuid.NewSHA1(uuid.Nil, []byte("e1")), Key: "e1", Position: 1},
				{ID: uuid.NewSHA1(uuid.Nil, []byte("e2")), Key: "e2", Position: 2},
				{ID: uuid.NewSHA1(uuid.Nil, []byte("e3")), Key: "e3", Position: 3},
				{ID: uuid.NewSHA1(uuid.Nil, []byte("e4")), Key: "e4", Position: 4},
			},
		},
		reqs:    testRequirements(),
		missing: map[string]bool{},
	}
}

func (f *fakeWriter) UpsertUser(_ context.Context, u User) error {
	f.users[u.Key]++
	return nil
}

func (f *fakeWriter) PublishedVersion(_ context.Context, matrixKey string) (Version, error) {
	if f.missing[matrixKey] {
		return Version{}, ErrNoPublishedVersion
	}
	version := f.version
	version.ID = uuid.NewSHA1(uuid.Nil, []byte(matrixKey+"-v1"))
	return version, nil
}

func (f *fakeWriter) EnsureTrack(_ context.Context, trackID, _, _, _, _ uuid.UUID) error {
	f.tracks[trackID]++
	return nil
}

func (f *fakeWriter) CreateAssessment(_ context.Context, id, _, _, _ uuid.UUID, _, _ time.Time) (bool, error) {
	if f.assessments[id] {
		return false, nil
	}
	f.assessments[id] = true
	return true, nil
}

func (f *fakeWriter) Requirements(_ context.Context, _ uuid.UUID) ([]Requirement, error) {
	return f.reqs, nil
}

func (f *fakeWriter) InsertItems(_ context.Context, assessmentID, _ uuid.UUID, items []Item) error {
	f.insertCalls++
	f.inserted[assessmentID] = items
	return nil
}

// fakeStore — мок Store: выполняет fn синхронно, транзакция не нужна.
type fakeStore struct{ writer *fakeWriter }

func (s fakeStore) WithinTransaction(_ context.Context, fn func(Writer) error) error {
	return fn(s.writer)
}

func TestApplySeedsDemoData(t *testing.T) {
	writer := newFakeWriter()
	require.NoError(t, Apply(t.Context(), fakeStore{writer}))

	// Руководитель + пять сотрудников, треки только там, где заявлено.
	assert.Len(t, writer.users, len(users))
	assert.Len(t, writer.tracks, len(tracks))
	assert.Len(t, writer.assessments, 1)

	assessmentID := AssessmentID("demo-dev", "backend", DemoPeriod().From, DemoPeriod().To)
	items, ok := writer.inserted[assessmentID]
	require.True(t, ok)
	assert.Len(t, items, len(writer.reqs))
}

func TestApplyRepeatedRunKeepsIDsAndNoDuplicates(t *testing.T) {
	writer := newFakeWriter()
	store := fakeStore{writer}

	require.NoError(t, Apply(t.Context(), store))
	firstUsers := map[string]int{}
	for k, v := range writer.users {
		firstUsers[k] = v
	}
	firstItems := writer.insertCalls

	require.NoError(t, Apply(t.Context(), store))

	// Пользователи и треки проходят как upsert с теми же ключами/ID,
	// а assessment и его оценки создаются только один раз.
	for k := range firstUsers {
		assert.Equal(t, firstUsers[k]+1, writer.users[k], "user %s", k)
	}
	assert.Len(t, writer.assessments, 1)
	assert.Equal(t, firstItems, writer.insertCalls, "оценки не вставляются повторно")
}

func TestApplyFailsWithoutPublishedMatrix(t *testing.T) {
	writer := newFakeWriter()
	// Матрица "qa" без опубликованной версии: ошибка должна остановить seed.
	writer.missing["qa"] = true
	err := Apply(t.Context(), fakeStore{writer})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNoPublishedVersion))
}

func TestStableIDs(t *testing.T) {
	assert.Equal(t, UserID("demo-dev"), UserID("demo-dev"))
	assert.NotEqual(t, UserID("demo-dev"), UserID("demo-manager"))
	assert.Equal(t,
		TrackID("demo-dev", "backend"),
		TrackID("demo-dev", "backend"))
	assert.Equal(t,
		AssessmentID("demo-dev", "backend", DemoPeriod().From, DemoPeriod().To),
		AssessmentID("demo-dev", "backend", DemoPeriod().From, DemoPeriod().To))
	assert.NotEqual(t,
		AssessmentID("demo-dev", "backend", DemoPeriod().From, DemoPeriod().To),
		AssessmentID("demo-dev", "backend", DemoPeriod().From.AddDate(0, 3, 0), DemoPeriod().To.AddDate(0, 3, 0)))
}
