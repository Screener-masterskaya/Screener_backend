package seed

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	dictionaryseed "github.com/Screener-masterskaya/Screener_backend/internal/dictionary/seed"
	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// startDatabase поднимает PostgreSQL в контейнере и применяет все миграции.
func startDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("demo"),
		tcpostgres.WithUsername("demo"),
		tcpostgres.WithPassword("test-password"),
		tcpostgres.BasicWaitStrategies(),
	)
	if container != nil {
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			assert.NoError(t, container.Terminate(cleanupCtx))
		})
	}
	require.NoError(t, err, "start test postgres")

	databaseURL, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	db, err := sql.Open("pgx", databaseURL)
	require.NoError(t, err)
	defer func() { assert.NoError(t, db.Close()) }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../../migrations"))
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err, "apply migrations")

	pool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// applyAll прогоняет базовые seed'ы и демо-seed, как cmd/seed --demo.
func applyAll(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	require.NoError(t, dictionaryseed.Apply(t.Context(), dictionaryseed.PostgresStore{Pool: pool}))
	_, err := matrixseed.Apply(t.Context(), matrixseed.PostgresStore{Pool: pool})
	require.NoError(t, err)
	require.NoError(t, Apply(t.Context(), PostgresStore{Pool: pool}))
}

func scalar(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(t.Context(), query, args...).Scan(&n))
	return n
}

// itemsSnapshot фиксирует оценки assessment'а для сравнения между прогонами.
func itemsSnapshot(t *testing.T, pool *pgxpool.Pool, assessmentID uuid.UUID) map[uuid.UUID]string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT requirement_id, COALESCE(score::text, 'null') FROM assessment_items
		WHERE assessment_id = $1 ORDER BY requirement_id`, assessmentID)
	require.NoError(t, err)
	defer rows.Close()

	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var score string
		require.NoError(t, rows.Scan(&id, &score))
		out[id] = score
	}
	require.NoError(t, rows.Err())
	return out
}

func TestDemoSeedOverview(t *testing.T) {
	pool := startDatabase(t)
	applyAll(t, pool)
	repo := assessment.NewRepository(pool)
	period := assessment.Period(DemoPeriod(time.Now()))
	ctx := t.Context()
	devID := UserID("demo-dev")

	dev, err := repo.DemoOverview(ctx, devID, period)
	require.NoError(t, err)
	require.Empty(t, dev.Team)
	require.Len(t, dev.Tracks, 1)
	track := dev.Tracks[0]
	require.Equal(t, TrackID("demo-dev", "backend"), track.ID)
	require.NotEmpty(t, track.Name)
	require.NotEmpty(t, track.CurrentLevel)
	require.NotEmpty(t, track.TargetLevel)
	require.True(t, track.HasReport)
	report, err := repo.Get(ctx, devID, track.ID, period)
	require.NoError(t, err)
	require.Equal(t, report.Answered, track.Answered)
	require.Equal(t, report.Total, track.Total)

	managerID := UserID("demo-manager")
	manager, err := repo.DemoOverview(ctx, managerID, period)
	require.NoError(t, err)
	require.Empty(t, manager.Tracks)
	require.Len(t, manager.Team, 5)
	counts := make([]int, 0, len(manager.Team))
	for _, member := range manager.Team {
		require.NotEmpty(t, member.Name)
		counts = append(counts, member.ActiveTracks)
	}
	require.ElementsMatch(t, []int{1, 1, 1, 0, 0}, counts)
	_, err = repo.Get(ctx, managerID, track.ID, period)
	require.ErrorIs(t, err, assessment.ErrNotFound)

	later, err := repo.DemoOverview(ctx, devID, assessment.Period(DemoPeriod(period.To.AddDate(0, 0, 1))))
	require.NoError(t, err)
	require.Len(t, later.Tracks, 1)
	require.False(t, later.Tracks[0].HasReport)
	require.Equal(t, 1, scalar(t, pool, "SELECT count(*) FROM assessments"))
}

func TestDemoSeedAcceptance(t *testing.T) {
	pool := startDatabase(t)
	applyAll(t, pool)

	managerID := UserID("demo-manager")
	devID := UserID("demo-dev")
	period := DemoPeriod(time.Now())

	// Все сид-пользователи помечены is_demo — по этому признаку их найдёт #50.
	assert.Equal(t, len(users), scalar(t, pool, `SELECT count(*) FROM users WHERE is_demo`))

	// Команда руководителя: demo-dev и ещё четверо, у всех manager_id заполнен.
	assert.Equal(t, 5, scalar(t, pool, `SELECT count(*) FROM users WHERE manager_id = $1`, managerID))
	assert.Equal(t, 1, scalar(t, pool, `SELECT count(*) FROM users WHERE id = $1 AND manager_id = $2`, devID, managerID))
	assert.Equal(t, 1, scalar(t, pool, `SELECT count(*) FROM users WHERE id = $1 AND role = 'manager' AND manager_id IS NULL`, managerID))
	assert.Equal(t, len(users), scalar(t, pool, `SELECT count(*) FROM users`))

	// У demo-dev есть трек backend с current e2 и target e3.
	trackID := TrackID("demo-dev", "backend")
	assert.Equal(t, 1, scalar(t, pool, `
		SELECT count(*) FROM user_matrices um
		JOIN levels cur ON cur.id = um.current_level_id AND cur.key = 'e2'
		JOIN levels tgt ON tgt.id = um.target_level_id AND tgt.key = 'e3'
		WHERE um.id = $1 AND um.user_id = $2`, trackID, devID))

	// Заполненный self-assessment за демо-период: 60–70% требований с оценками.
	assessmentID := AssessmentID("demo-dev", "backend", period.From, period.To)
	total := scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1`, assessmentID)
	answered := scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1 AND score IS NOT NULL`, assessmentID)
	require.Greater(t, total, 0)
	assert.GreaterOrEqual(t, 100*answered/total, 60)
	assert.LessOrEqual(t, 100*answered/total, 70)

	// Ненулевой current: есть положительные оценки; не все максимальные и не все нулевые.
	assert.Greater(t, scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1 AND score > 0`, assessmentID), 0)
	assert.Greater(t, scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1 AND score = 0`, assessmentID), 0)
	assert.Equal(t, 0, scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1 AND score = 4`, assessmentID))

	// Минимум 3 навыка ниже target (уровень e3).
	belowTarget := scalar(t, pool, `
		SELECT count(*) FROM (
			SELECT ms.skill_id
			FROM assessment_items ai
			JOIN level_requirements r ON r.matrix_version_id = ai.matrix_version_id AND r.id = ai.requirement_id
			JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
			JOIN levels l ON l.matrix_version_id = r.matrix_version_id AND l.id = r.level_id
			WHERE ai.assessment_id = $1 AND l.key = 'e3' AND ai.score IS NOT NULL
			GROUP BY ms.skill_id
			HAVING avg(ai.score) < 3
		) gaps`, assessmentID)
	assert.GreaterOrEqual(t, belowTarget, 3)

	// Повторный seed: те же ID, ни одной новой строки, оценки не изменились.
	before := itemsSnapshot(t, pool, assessmentID)
	applyAll(t, pool)

	assert.Equal(t, len(users), scalar(t, pool, `SELECT count(*) FROM users`))
	assert.Equal(t, len(tracks), scalar(t, pool, `SELECT count(*) FROM user_matrices`))
	assert.Equal(t, 1, scalar(t, pool, `SELECT count(*) FROM assessments`))
	assert.Equal(t, 1, scalar(t, pool, `SELECT count(*) FROM assessments WHERE id = $1`, assessmentID))
	assert.Equal(t, total, scalar(t, pool, `SELECT count(*) FROM assessment_items WHERE assessment_id = $1`, assessmentID))
	assert.Equal(t, before, itemsSnapshot(t, pool, assessmentID))
}

// TestDemoSeedWithExistingAPIDraft: черновик за тот же период уже создан через
// API (случайный ID). Частичный уникальный индекс assessments_one_draft_per_period
// не должен ронять seed: вставка пропускается, второй черновик не создаётся.
func TestDemoSeedWithExistingAPIDraft(t *testing.T) {
	pool := startDatabase(t)
	applyAll(t, pool)

	period := DemoPeriod(time.Now())
	trackID := TrackID("demo-dev", "backend")
	var trackVersionID uuid.UUID
	require.NoError(t, pool.QueryRow(t.Context(),
		`SELECT matrix_version_id FROM user_matrices WHERE id = $1`, trackID).Scan(&trackVersionID))

	// Удаляем сидированный assessment и создаём "пользовательский" черновик
	// за тот же период, как это сделал бы API (случайный uuidv7).
	// Сначала items: assessment_items ссылаются на assessments без CASCADE.
	_, err := pool.Exec(t.Context(), `DELETE FROM assessment_items WHERE assessment_id = $1`,
		AssessmentID("demo-dev", "backend", period.From, period.To))
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `DELETE FROM assessments WHERE id = $1`,
		AssessmentID("demo-dev", "backend", period.From, period.To))
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `
		INSERT INTO assessments (user_matrix_id, matrix_version_id, created_by, type, period_from, period_to, status)
		VALUES ($1, $2, $3, 'self', $4, $5, 'draft')`,
		trackID, trackVersionID, UserID("demo-dev"), period.From, period.To)
	require.NoError(t, err)

	// Повторный seed не падает на уникальном индексе и не создаёт дубль.
	require.NoError(t, Apply(t.Context(), PostgresStore{Pool: pool}))
	assert.Equal(t, 1, scalar(t, pool, `SELECT count(*) FROM assessments`))
}

// TestDemoSeedAfterNewTemplateVersion: после публикации v2 шаблона трек demo-dev
// остаётся закреплён за v1. Новый assessment должен создаваться для версии трека,
// иначе вставка упадёт на составном FK (matrix_version_id, user_matrix_id).
func TestDemoSeedAfterNewTemplateVersion(t *testing.T) {
	pool := startDatabase(t)
	applyAll(t, pool)

	trackID := TrackID("demo-dev", "backend")
	var trackVersionID uuid.UUID
	require.NoError(t, pool.QueryRow(t.Context(),
		`SELECT matrix_version_id FROM user_matrices WHERE id = $1`, trackID).Scan(&trackVersionID))

	// Публикуем v2 Backend-матрицы через тот же writer, что и matrix seed.
	matrices, err := matrixseed.Load()
	require.NoError(t, err)
	store := matrixseed.PostgresStore{Pool: pool}
	for _, m := range matrices {
		if m.Key != "backend" {
			continue
		}
		m.Version = 2
		require.NoError(t, store.WithinTransaction(t.Context(), func(w matrixseed.Writer) error {
			keys := make([]string, len(m.Skills))
			for i, s := range m.Skills {
				keys[i] = s.SkillKey
			}
			refs, err := w.SystemSkills(t.Context(), keys)
			if err != nil {
				return err
			}
			ids := make(map[string]uuid.UUID, len(refs))
			for key, ref := range refs {
				ids[key] = ref.ID
			}
			return w.InsertVersion(t.Context(), m, ids)
		}))
	}
	// Контроль: опубликованная версия сменилась на v2, версия трека осталась v1.
	assert.Equal(t, 1, scalar(t, pool, `
		SELECT count(*) FROM matrix_versions
		WHERE matrix_id = $1 AND status = 'published' AND version_no = 2`, matrixseed.MatrixID("backend")))
	assert.Equal(t, 1, scalar(t, pool, `
		SELECT count(*) FROM user_matrices WHERE id = $1 AND matrix_version_id = $2`,
		trackID, trackVersionID))

	// Удаляем assessment: следующий seed должен создать его заново для версии трека.
	// Сначала items: assessment_items ссылаются на assessments без CASCADE.
	period := DemoPeriod(time.Now())
	_, err = pool.Exec(t.Context(), `DELETE FROM assessment_items WHERE assessment_id = $1`,
		AssessmentID("demo-dev", "backend", period.From, period.To))
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `DELETE FROM assessments WHERE id = $1`,
		AssessmentID("demo-dev", "backend", period.From, period.To))
	require.NoError(t, err)

	require.NoError(t, Apply(t.Context(), PostgresStore{Pool: pool}))

	assessmentID := AssessmentID("demo-dev", "backend", period.From, period.To)
	assert.Equal(t, 1, scalar(t, pool, `
		SELECT count(*) FROM assessments WHERE id = $1 AND matrix_version_id = $2`,
		assessmentID, trackVersionID))
	assert.Greater(t, scalar(t, pool,
		`SELECT count(*) FROM assessment_items WHERE assessment_id = $1`, assessmentID), 0)
}
