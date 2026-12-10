package seed

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// startDatabase runs PostgreSQL in a container with all migrations applied.
func startDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("matrices"),
		tcpostgres.WithUsername("matrices"),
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

func insertSystemSkills(t *testing.T, pool *pgxpool.Pool, keys ...string) {
	t.Helper()

	_, err := pool.Exec(t.Context(), `
		INSERT INTO skill_categories (key, name) VALUES ('databases', 'Databases') ON CONFLICT (key) DO NOTHING`)
	require.NoError(t, err)
	for _, k := range keys {
		_, err := pool.Exec(t.Context(), `
			INSERT INTO skills (key, name, category_id, scope, active)
			VALUES ($1, $1, (SELECT id FROM skill_categories WHERE key = 'databases'), 'system', true)`, k)
		require.NoError(t, err)
	}
}

type versionRow struct {
	ID      uuid.UUID
	No      int
	Status  string
	HasDate bool
}

func versions(t *testing.T, pool *pgxpool.Pool, matrixKey string) []versionRow {
	t.Helper()

	rows, err := pool.Query(t.Context(), `
		SELECT id, version_no, status, published_at IS NOT NULL
		FROM matrix_versions WHERE matrix_id = $1 ORDER BY version_no`, MatrixID(matrixKey))
	require.NoError(t, err)
	defer rows.Close()

	var out []versionRow
	for rows.Next() {
		var v versionRow
		require.NoError(t, rows.Scan(&v.ID, &v.No, &v.Status, &v.HasDate))
		out = append(out, v)
	}
	require.NoError(t, rows.Err())
	return out
}

// requirementIDs maps logical_id to record id for one version.
func requirementIDs(t *testing.T, pool *pgxpool.Pool, versionID uuid.UUID) map[uuid.UUID]uuid.UUID {
	t.Helper()

	rows, err := pool.Query(t.Context(), `SELECT logical_id, id FROM level_requirements WHERE matrix_version_id = $1`, versionID)
	require.NoError(t, err)
	defer rows.Close()

	out := make(map[uuid.UUID]uuid.UUID)
	for rows.Next() {
		var logical, id uuid.UUID
		require.NoError(t, rows.Scan(&logical, &id))
		out[logical] = id
	}
	require.NoError(t, rows.Err())
	return out
}

func count(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()

	var n int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n))
	return n
}

// TestPostgresStore runs its steps in order on one database: each step builds on the previous.
func TestPostgresStore(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}

	pool := startDatabase(t)
	store := PostgresStore{Pool: pool}
	ctx := context.Background()

	insertSystemSkills(t, pool, "sql", "caching")
	v1 := templateWithKey(t, "lib", "sql", "caching")

	t.Run("first run publishes a system matrix", func(t *testing.T) {
		report, err := apply(ctx, store, []Matrix{v1})
		require.NoError(t, err)
		assert.Equal(t, []string{"lib v1"}, report.Published)

		var scope, visibility string
		var ownerUser, ownerOrg *uuid.UUID
		err = pool.QueryRow(ctx, `
			SELECT scope, visibility, owner_user_id, owner_organization_id FROM matrices WHERE id = $1`,
			MatrixID("lib")).Scan(&scope, &visibility, &ownerUser, &ownerOrg)
		require.NoError(t, err)
		assert.Equal(t, "system", scope)
		assert.Equal(t, "public", visibility)
		assert.Nil(t, ownerUser)
		assert.Nil(t, ownerOrg)

		vs := versions(t, pool, "lib")
		require.Len(t, vs, 1)
		assert.Equal(t, "published", vs[0].Status)
		assert.True(t, vs[0].HasDate)

		assert.Equal(t, 4, count(t, pool, "levels"))
		assert.Equal(t, 1, count(t, pool, "competency_groups"))
		assert.Equal(t, 2, count(t, pool, "matrix_skills"))
		assert.Equal(t, 8, count(t, pool, "level_requirements"))
	})

	t.Run("repeated run changes nothing", func(t *testing.T) {
		before := versions(t, pool, "lib")
		beforeReqs := requirementIDs(t, pool, before[0].ID)

		report, err := apply(ctx, store, []Matrix{v1})
		require.NoError(t, err)
		assert.Equal(t, []string{"lib v1"}, report.Unchanged)
		assert.Empty(t, report.Published)

		assert.Equal(t, before, versions(t, pool, "lib"))
		assert.Equal(t, beforeReqs, requirementIDs(t, pool, before[0].ID))
		assert.Equal(t, 1, count(t, pool, "matrices"))
		assert.Equal(t, 8, count(t, pool, "level_requirements"))
	})

	t.Run("new version archives the previous one and keeps logical ids", func(t *testing.T) {
		v2 := v1
		v2.Version = 2
		oldReqs := requirementIDs(t, pool, versions(t, pool, "lib")[0].ID)

		report, err := apply(ctx, store, []Matrix{v2})
		require.NoError(t, err)
		assert.Equal(t, []string{"lib v2"}, report.Published)

		vs := versions(t, pool, "lib")
		require.Len(t, vs, 2)
		assert.Equal(t, "archived", vs[0].Status)
		assert.Equal(t, "published", vs[1].Status)

		newReqs := requirementIDs(t, pool, vs[1].ID)
		require.Len(t, newReqs, len(oldReqs))
		for logical, oldID := range oldReqs {
			newID, ok := newReqs[logical]
			require.True(t, ok, "logical id %s must survive the new version", logical)
			assert.NotEqual(t, oldID, newID, "record ids are new in every version")
		}
	})

	t.Run("older version in the template is rejected", func(t *testing.T) {
		_, err := apply(ctx, store, []Matrix{v1})
		require.ErrorIs(t, err, ErrOlderVersion)
		assert.Len(t, versions(t, pool, "lib"), 2)
	})

	t.Run("missing skill rolls back the whole run", func(t *testing.T) {
		good := templateWithKey(t, "good", "sql")
		bad := templateWithKey(t, "bad", "sql", "unknown-skill")

		_, err := apply(ctx, store, []Matrix{good, bad})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown-skill")
		assert.Empty(t, versions(t, pool, "good"), "matrices published earlier in the run are rolled back")
	})

	t.Run("deactivated skill blocks only a new version", func(t *testing.T) {
		_, err := pool.Exec(ctx, `UPDATE skills SET active = false WHERE key = 'caching'`)
		require.NoError(t, err)
		t.Cleanup(func() {
			_, err := pool.Exec(context.Background(), `UPDATE skills SET active = true WHERE key = 'caching'`)
			assert.NoError(t, err)
		})

		// Review of #55: the published version is already there, so a repeated seed
		// (and the app start in compose) must keep working.
		v2 := v1
		v2.Version = 2
		report, err := apply(ctx, store, []Matrix{v2})
		require.NoError(t, err)
		assert.Equal(t, []string{"lib v2"}, report.Unchanged)

		v3 := v1
		v3.Version = 3
		_, err = apply(ctx, store, []Matrix{v3})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "skills deactivated in the dictionary: caching")
		assert.Len(t, versions(t, pool, "lib"), 2, "nothing is published")
	})

	t.Run("positions can be swapped in one statement", func(t *testing.T) {
		// DEFERRABLE unique constraints are checked at the end of the statement, so a
		// future draft editor can reorder items. A plain UNIQUE fails on the first row.
		archived := versions(t, pool, "lib")[0]
		for _, table := range []string{"levels", "matrix_skills"} {
			_, err := pool.Exec(ctx, `
				UPDATE `+table+` SET position = CASE position WHEN 1 THEN 2 WHEN 2 THEN 1 END
				WHERE matrix_version_id = $1 AND position IN (1, 2)`, archived.ID)
			assert.NoError(t, err, table)
		}
	})

	t.Run("two skills cannot share a position in one version", func(t *testing.T) {
		insertSystemSkills(t, pool, "extra-skill")
		published := versions(t, pool, "lib")[1]

		_, err := pool.Exec(ctx, `
			INSERT INTO matrix_skills (matrix_version_id, skill_id, group_id, position)
			SELECT $1, (SELECT id FROM skills WHERE key = 'extra-skill'),
			       (SELECT id FROM competency_groups WHERE matrix_version_id = $1 LIMIT 1), 1`, published.ID)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "matrix_skills_version_position_unique")
	})

	t.Run("archived matrix is not republished", func(t *testing.T) {
		_, err := pool.Exec(ctx, `UPDATE matrices SET archived_at = CURRENT_TIMESTAMP WHERE id = $1`, MatrixID("lib"))
		require.NoError(t, err)

		// The same version keeps the seed working and leaves the archived matrix untouched.
		v2 := v1
		v2.Version = 2
		v2.Name = "Renamed after archiving"
		report, err := apply(ctx, store, []Matrix{v2})
		require.NoError(t, err)
		assert.Equal(t, []string{"lib v2"}, report.Unchanged)

		var name string
		require.NoError(t, pool.QueryRow(ctx, `SELECT name FROM matrices WHERE id = $1`, MatrixID("lib")).Scan(&name))
		assert.Equal(t, v1.Name, name, "an archived matrix keeps its metadata")

		v3 := v1
		v3.Version = 3
		_, err = apply(ctx, store, []Matrix{v3})
		require.ErrorIs(t, err, ErrArchived)
		assert.Len(t, versions(t, pool, "lib"), 2)
	})
}
