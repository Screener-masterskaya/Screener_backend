package postgres_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog/postgres"
)

func TestReader(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}

	pool := startDatabase(t)
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *pgxpool.Pool)
	}{
		{"availability", testAvailability},
		{"published_version_contents", testPublishedVersionContents},
		{"cursor_pagination", testCursorPagination},
		{"concurrent_publication", testConcurrentPublication},
		{"read_errors", testReadErrors},
	} {
		t.Run(tc.name, func(t *testing.T) {
			execSQL(t, pool, `TRUNCATE matrices, users, organizations, skill_categories CASCADE`)
			tc.run(t, pool)
		})
	}
}

func startDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("matrix_catalog"),
		tcpostgres.WithUsername("matrix_catalog"),
		tcpostgres.WithPassword("test-password"),
		tcpostgres.BasicWaitStrategies(),
	)
	if container != nil {
		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := container.Terminate(cleanupCtx); err != nil {
				t.Errorf("terminate test PostgreSQL: %v", err)
			}
		})
	}
	require.NoError(t, err, "start test PostgreSQL")
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close migration connection: %v", err)
		}
	})
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../../../migrations"))
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err, "apply migrations")

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func testAvailability(t *testing.T, pool *pgxpool.Pool) {
	reader := postgres.New(pool)
	page, err := reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixPage{Items: []catalog.MatrixSummary{}}, page)

	available := uuid.New()
	insertMatrix(t, pool, available, time.Now())
	published := insertVersion(t, pool, available, 1, "published")
	userID, organizationID := uuid.New(), uuid.New()
	execSQL(t, pool, `INSERT INTO users (id, display_name) VALUES ($1, 'Owner')`, userID)
	execSQL(t, pool, `INSERT INTO organizations (id, name) VALUES ($1, 'Owner')`, organizationID)

	for _, tc := range []struct {
		name, scope, visibility, status string
		archived                        bool
	}{
		{name: "archived matrix", scope: "system", visibility: "public", status: "published", archived: true},
		{name: "private system matrix", scope: "system", visibility: "private", status: "published"},
		{name: "public personal matrix", scope: "personal", visibility: "public", status: "published"},
		{name: "public organization matrix", scope: "organization", visibility: "public", status: "published"},
		{name: "draft only", scope: "system", visibility: "public", status: "draft"},
		{name: "archived version only", scope: "system", visibility: "public", status: "archived"},
		{name: "no version", scope: "system", visibility: "public"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.New()
			execSQL(t, pool, `
				INSERT INTO matrices (id, name, scope, visibility, archived_at, owner_user_id, owner_organization_id)
				VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN CURRENT_TIMESTAMP END,
				        CASE WHEN $3 = 'personal' THEN $6::uuid END,
				        CASE WHEN $3 = 'organization' THEN $7::uuid END)`,
				id, tc.name, tc.scope, tc.visibility, tc.archived, userID, organizationID)
			if tc.status != "" {
				insertVersion(t, pool, id, 1, tc.status)
			}
			detail, err := reader.GetMatrix(t.Context(), id)
			require.ErrorIs(t, err, catalog.ErrMatrixNotFound)
			require.Zero(t, detail)
		})
	}

	detail, err := reader.GetMatrix(t.Context(), uuid.New())
	require.ErrorIs(t, err, catalog.ErrMatrixNotFound)
	require.Zero(t, detail)

	page, err = reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 10})
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixPage{Items: []catalog.MatrixSummary{{
		ID: available, Name: "Matrix", Levels: []catalog.LevelSummary{},
	}}}, page)
	detail, err = reader.GetMatrix(t.Context(), available)
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixDetail{
		MatrixSummary: page.Items[0], MatrixVersionID: published, Groups: []catalog.GroupSummary{},
	}, detail)
}

func testPublishedVersionContents(t *testing.T, pool *pgxpool.Pool) {
	reader := postgres.New(pool)
	id := uuid.New()
	insertMatrix(t, pool, id, time.Now())
	matrixDescription, levelDescription := "  Matrix description  ", "  Level description  "
	execSQL(t, pool, `UPDATE matrices SET description = $2 WHERE id = $1`, id, matrixDescription)
	activeSkill, laterDeactivatedSkill := insertSkills(t, pool)

	archived := insertVersion(t, pool, id, 1, "archived")
	published := insertVersion(t, pool, id, 2, "published")
	draft := insertVersion(t, pool, id, 3, "draft")
	for _, versionID := range []uuid.UUID{archived, draft} {
		level := insertLevel(t, pool, versionID, "other", "Other", "", 1)
		group := insertGroup(t, pool, versionID, "Other", 1, 1)
		binding := insertBinding(t, pool, versionID, activeSkill, group, 1, true)
		insertRequirement(t, pool, versionID, binding, level, true, true)
	}

	advanced := insertLevel(t, pool, published, "advanced", "Advanced", levelDescription, 9)
	basic := insertLevel(t, pool, published, "basic", "Basic", "", 2)
	design := insertGroup(t, pool, published, "Design", 0.75, 4)
	implementation := insertGroup(t, pool, published, "Implementation", 0.25, 1)
	inactiveBinding := insertBinding(t, pool, published, activeSkill, design, 1, false)
	activeBinding := insertBinding(t, pool, published, laterDeactivatedSkill, implementation, 2, true)
	insertRequirement(t, pool, published, inactiveBinding, advanced, true, true)
	insertRequirement(t, pool, published, inactiveBinding, advanced, false, false)
	insertRequirement(t, pool, published, activeBinding, basic, true, false)
	// An existing binding remains readable after the dictionary skill is deactivated.
	execSQL(t, pool, `UPDATE skills SET active = false WHERE id = $1`, laterDeactivatedSkill)

	want := catalog.MatrixSummary{
		ID: id, Name: "Matrix", Description: &matrixDescription, RequirementsCount: 3,
		Levels: []catalog.LevelSummary{
			{ID: basic, Key: "basic", Name: "Basic", Order: 2},
			{ID: advanced, Key: "advanced", Name: "Advanced", Description: &levelDescription, Order: 9},
		},
	}
	page, err := reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 1})
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixPage{Items: []catalog.MatrixSummary{want}}, page)
	detail, err := reader.GetMatrix(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixDetail{
		MatrixSummary: want, MatrixVersionID: published,
		Groups: []catalog.GroupSummary{
			{ID: implementation, Name: "Implementation", Weight: 0.25, Order: 1},
			{ID: design, Name: "Design", Weight: 0.75, Order: 4},
		},
	}, detail)
}

func testCursorPagination(t *testing.T, pool *pgxpool.Pool) {
	reader := postgres.New(pool)
	older := time.Date(2026, 12, 8, 15, 0, 0, 123456000, time.UTC)
	newer := older.Add(time.Microsecond)
	lowest := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	middle := uuid.MustParse("00000000-0000-0000-0000-000000000002")
	highest := uuid.MustParse("00000000-0000-0000-0000-000000000003")
	latest := uuid.MustParse("00000000-0000-0000-0000-000000000004")
	for _, position := range []catalog.Position{
		{CreatedAt: newer, MatrixID: lowest},
		{CreatedAt: older, MatrixID: middle},
		{CreatedAt: newer, MatrixID: highest},
		{CreatedAt: newer.Add(time.Microsecond), MatrixID: latest},
	} {
		insertMatrix(t, pool, position.MatrixID, position.CreatedAt)
		insertVersion(t, pool, position.MatrixID, 1, "published")
	}

	first, err := reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 2})
	require.NoError(t, err)
	require.Len(t, first.Items, 2)
	require.Equal(t, latest, first.Items[0].ID)
	require.Equal(t, highest, first.Items[1].ID)
	require.NotNil(t, first.Next)
	require.Equal(t, highest, first.Next.MatrixID)
	require.True(t, newer.Equal(first.Next.CreatedAt))

	execSQL(t, pool, `UPDATE matrices SET visibility = 'private' WHERE id = $1`, highest)
	second, err := reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 1, After: first.Next})
	require.NoError(t, err)
	require.Len(t, second.Items, 1)
	require.Equal(t, lowest, second.Items[0].ID)
	require.NotNil(t, second.Next)
	require.Equal(t, lowest, second.Next.MatrixID)
	require.True(t, newer.Equal(second.Next.CreatedAt))

	last, err := reader.ListMatrices(t.Context(), catalog.ListParams{Limit: 1, After: second.Next})
	require.NoError(t, err)
	require.Len(t, last.Items, 1)
	require.Equal(t, middle, last.Items[0].ID)
	require.Nil(t, last.Next)

	empty, err := reader.ListMatrices(t.Context(), catalog.ListParams{
		Limit: 1, After: &catalog.Position{CreatedAt: older, MatrixID: middle},
	})
	require.NoError(t, err)
	require.Equal(t, catalog.MatrixPage{Items: []catalog.MatrixSummary{}}, empty)
}

func testConcurrentPublication(t *testing.T, pool *pgxpool.Pool) {
	reader := postgres.New(pool)
	id := uuid.New()
	insertMatrix(t, pool, id, time.Now())
	v1 := insertVersion(t, pool, id, 1, "published")
	v2 := insertVersion(t, pool, id, 2, "draft")
	skill, _ := insertSkills(t, pool)
	oldGroup := insertGroup(t, pool, v1, "Old group", 0.25, 1)
	oldLevel := insertLevel(t, pool, v1, "old", "Old level", "", 1)
	oldBinding := insertBinding(t, pool, v1, skill, oldGroup, 1, true)
	insertRequirement(t, pool, v1, oldBinding, oldLevel, true, false)
	newGroup := insertGroup(t, pool, v2, "New group", 0.75, 2)
	newLevel := insertLevel(t, pool, v2, "new", "New level", "", 2)
	newBinding := insertBinding(t, pool, v2, skill, newGroup, 1, true)
	insertRequirement(t, pool, v2, newBinding, newLevel, true, true)
	insertRequirement(t, pool, v2, newBinding, newLevel, false, false)

	old := catalog.MatrixDetail{
		MatrixSummary: catalog.MatrixSummary{
			ID: id, Name: "Matrix", RequirementsCount: 1,
			Levels: []catalog.LevelSummary{{ID: oldLevel, Key: "old", Name: "Old level", Order: 1}},
		},
		MatrixVersionID: v1,
		Groups:          []catalog.GroupSummary{{ID: oldGroup, Name: "Old group", Weight: 0.25, Order: 1}},
	}
	current := catalog.MatrixDetail{
		MatrixSummary: catalog.MatrixSummary{
			ID: id, Name: "Updated matrix", RequirementsCount: 2,
			Levels: []catalog.LevelSummary{{ID: newLevel, Key: "new", Name: "New level", Order: 2}},
		},
		MatrixVersionID: v2,
		Groups:          []catalog.GroupSummary{{ID: newGroup, Name: "New group", Weight: 0.75, Order: 2}},
	}
	check := func(want catalog.MatrixDetail) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		page, err := reader.ListMatrices(ctx, catalog.ListParams{Limit: 1})
		require.NoError(t, err)
		require.Equal(t, catalog.MatrixPage{Items: []catalog.MatrixSummary{want.MatrixSummary}}, page)
		detail, err := reader.GetMatrix(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, detail)
	}

	tx, err := pool.Begin(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(ctx)
	})
	execSQL(t, tx, `UPDATE matrices SET name = 'Updated matrix' WHERE id = $1`, id)
	execSQL(t, tx, `UPDATE matrix_versions SET status = 'archived' WHERE id = $1`, v1)
	check(old)
	execSQL(t, tx, `UPDATE matrix_versions SET status = 'published', published_at = CURRENT_TIMESTAMP WHERE id = $1`, v2)
	check(old)
	require.NoError(t, tx.Commit(t.Context()))
	check(current)
}

func testReadErrors(t *testing.T, pool *pgxpool.Pool) {
	reader := postgres.New(pool)
	id := uuid.New()
	insertMatrix(t, pool, id, time.Now())
	insertVersion(t, pool, id, 1, "published")
	params := catalog.ListParams{Limit: 1}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	page, err := reader.ListMatrices(ctx, params)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, page)
	detail, err := reader.GetMatrix(ctx, id)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, detail)

	execSQL(t, pool, `CREATE ROLE matrix_reader_no_select NOLOGIN`)
	config := pool.Config()
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET ROLE matrix_reader_no_select`)
		return err
	}
	restrictedPool, err := pgxpool.NewWithConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(restrictedPool.Close)
	restrictedReader := postgres.New(restrictedPool)

	page, err = restrictedReader.ListMatrices(t.Context(), params)
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pgerrcode.InsufficientPrivilege, pgErr.Code)
	require.Zero(t, page)
	detail, err = restrictedReader.GetMatrix(t.Context(), id)
	require.NotErrorIs(t, err, catalog.ErrMatrixNotFound)
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pgerrcode.InsufficientPrivilege, pgErr.Code)
	require.Zero(t, detail)
}

type sqlExecutor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func execSQL(t *testing.T, db sqlExecutor, query string, args ...any) {
	t.Helper()
	_, err := db.Exec(t.Context(), query, args...)
	require.NoError(t, err)
}

func insertMatrix(t *testing.T, pool *pgxpool.Pool, id uuid.UUID, createdAt time.Time) {
	t.Helper()
	execSQL(t, pool, `INSERT INTO matrices (id, name, scope, visibility, created_at)
		VALUES ($1, 'Matrix', 'system', 'public', $2)`, id, createdAt)
}

func insertVersion(t *testing.T, pool *pgxpool.Pool, matrixID uuid.UUID, number int, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQL(t, pool, `INSERT INTO matrix_versions (id, matrix_id, version_no, status, published_at)
		VALUES ($1, $2, $3, $4, CASE WHEN $4 <> 'draft' THEN CURRENT_TIMESTAMP END)`,
		id, matrixID, number, status)
	return id
}

func insertLevel(t *testing.T, pool *pgxpool.Pool, versionID uuid.UUID, key, name, description string, position int) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQL(t, pool, `INSERT INTO levels (id, matrix_version_id, key, name, description, position)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, versionID, key, name, description, position)
	return id
}

func insertGroup(t *testing.T, pool *pgxpool.Pool, versionID uuid.UUID, name string, weight float64, position int) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQL(t, pool, `INSERT INTO competency_groups (id, matrix_version_id, logical_id, name, weight, position)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, versionID, uuid.New(), name, weight, position)
	return id
}

func insertSkills(t *testing.T, pool *pgxpool.Pool) (uuid.UUID, uuid.UUID) {
	t.Helper()
	category := uuid.New()
	first, second := uuid.New(), uuid.New()
	execSQL(t, pool, `INSERT INTO skill_categories (id, key, name) VALUES ($1, 'test', 'Test')`, category)
	execSQL(t, pool, `INSERT INTO skills (id, key, name, category_id, scope, active)
		VALUES ($1, 'first-skill', 'First skill', $3, 'system', true),
		       ($2, 'second-skill', 'Second skill', $3, 'system', true)`, first, second, category)
	return first, second
}

func insertBinding(t *testing.T, pool *pgxpool.Pool, versionID, skillID, groupID uuid.UUID, position int, active bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	execSQL(t, pool, `INSERT INTO matrix_skills (id, matrix_version_id, skill_id, group_id, active, position)
		VALUES ($1, $2, $3, $4, $5, $6)`, id, versionID, skillID, groupID, active, position)
	return id
}

func insertRequirement(t *testing.T, pool *pgxpool.Pool, versionID, bindingID, levelID uuid.UUID, required, critical bool) {
	t.Helper()
	execSQL(t, pool, `INSERT INTO level_requirements
		(matrix_version_id, logical_id, matrix_skill_id, level_id, description, required, critical)
		VALUES ($1, $2, $3, $4, 'Test requirement', $5, $6)`,
		versionID, uuid.New(), bindingID, levelID, required, critical)
}
