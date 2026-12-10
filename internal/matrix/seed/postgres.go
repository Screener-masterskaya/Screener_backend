package seed

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore publishes templates to the migrated database.
type PostgresStore struct {
	Pool *pgxpool.Pool
}

// WithinTransaction runs fn in one transaction and rolls back if it returns an error.
func (s PostgresStore) WithinTransaction(ctx context.Context, fn func(Writer) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		return fn(postgresWriter{tx: tx})
	})
}

type postgresWriter struct {
	tx pgx.Tx
}

// SystemSkills returns every matching system skill with its activity; apply decides
// what an inactive skill means.
func (w postgresWriter) SystemSkills(ctx context.Context, keys []string) (map[string]SkillRef, error) {
	rows, err := w.tx.Query(ctx, `SELECT key, id, active FROM skills WHERE scope = 'system' AND key = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	skills := make(map[string]SkillRef, len(keys))
	for rows.Next() {
		var key string
		var ref SkillRef
		if err := rows.Scan(&key, &ref.ID, &ref.Active); err != nil {
			return nil, err
		}
		skills[key] = ref
	}
	return skills, rows.Err()
}

// LockMatrix creates the matrix on first run and locks its row: the row is the
// synchronization point for version changes (matrix-lifecycle.md, § 10).
func (w postgresWriter) LockMatrix(ctx context.Context, m Matrix) (MatrixState, error) {
	matrixID := MatrixID(m.Key)

	// Name and description may change without a new version, but not on an archived
	// matrix (matrix-lifecycle.md, § 3).
	_, err := w.tx.Exec(ctx, `
		INSERT INTO matrices (id, name, description, scope, visibility)
		VALUES ($1, $2, $3, 'system', 'public')
		ON CONFLICT (id) DO UPDATE
		SET name = EXCLUDED.name, description = EXCLUDED.description, updated_at = CURRENT_TIMESTAMP
		WHERE matrices.archived_at IS NULL
		  AND (matrices.name, matrices.description) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.description)`,
		matrixID, m.Name, m.Description)
	if err != nil {
		return MatrixState{}, fmt.Errorf("upsert matrix: %w", err)
	}

	var state MatrixState
	err = w.tx.QueryRow(ctx, `
		SELECT m.archived_at IS NOT NULL,
		       COALESCE((SELECT max(v.version_no) FROM matrix_versions v WHERE v.matrix_id = m.id), 0)
		FROM matrices m WHERE m.id = $1 FOR UPDATE`, matrixID).Scan(&state.Archived, &state.LatestVersion)
	if err != nil {
		return MatrixState{}, fmt.Errorf("lock matrix: %w", err)
	}
	return state, nil
}

// InsertVersion archives the previous published version and publishes m.Version
// with all content (matrix-lifecycle.md, § 3). Call it under LockMatrix.
func (w postgresWriter) InsertVersion(ctx context.Context, m Matrix, skillIDs map[string]uuid.UUID) error {
	matrixID := MatrixID(m.Key)

	if _, err := w.tx.Exec(ctx, `
		UPDATE matrix_versions SET status = 'archived'
		WHERE matrix_id = $1 AND status = 'published'`, matrixID); err != nil {
		return fmt.Errorf("archive previous version: %w", err)
	}

	var versionID uuid.UUID
	err := w.tx.QueryRow(ctx, `
		INSERT INTO matrix_versions (matrix_id, version_no, status, published_at)
		VALUES ($1, $2, 'published', CURRENT_TIMESTAMP)
		RETURNING id`, matrixID, m.Version).Scan(&versionID)
	if err != nil {
		return fmt.Errorf("insert version: %w", err)
	}

	return w.insertContent(ctx, versionID, m, skillIDs)
}

func (w postgresWriter) insertContent(ctx context.Context, versionID uuid.UUID, m Matrix, skillIDs map[string]uuid.UUID) error {
	levelIDs := make(map[string]uuid.UUID, len(m.Levels))
	for i, l := range m.Levels {
		var id uuid.UUID
		err := w.tx.QueryRow(ctx, `
			INSERT INTO levels (matrix_version_id, key, name, description, position)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			versionID, l.Key, l.Name, l.Description, i+1).Scan(&id)
		if err != nil {
			return fmt.Errorf("insert level %q: %w", l.Key, err)
		}
		levelIDs[l.Key] = id
	}

	groupIDs := make(map[string]uuid.UUID, len(m.Groups))
	for i, g := range m.Groups {
		var id uuid.UUID
		err := w.tx.QueryRow(ctx, `
			INSERT INTO competency_groups (matrix_version_id, logical_id, name, weight, position)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			versionID, groupLogicalID(m.Key, g.Key), g.Name, g.Weight, i+1).Scan(&id)
		if err != nil {
			return fmt.Errorf("insert group %q: %w", g.Key, err)
		}
		groupIDs[g.Key] = id
	}

	for i, s := range m.Skills {
		var matrixSkillID uuid.UUID
		err := w.tx.QueryRow(ctx, `
			INSERT INTO matrix_skills (matrix_version_id, skill_id, group_id, weight, position)
			VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			versionID, skillIDs[s.SkillKey], groupIDs[s.Group], s.Weight, i+1).Scan(&matrixSkillID)
		if err != nil {
			return fmt.Errorf("insert skill %q: %w", s.SkillKey, err)
		}

		for _, l := range m.Levels {
			for n, r := range s.Requirements[l.Key] {
				_, err := w.tx.Exec(ctx, `
					INSERT INTO level_requirements
						(matrix_version_id, logical_id, matrix_skill_id, level_id, description, required, critical, weight)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
					versionID, requirementLogicalID(m.Key, s.SkillKey, l.Key, n), matrixSkillID, levelIDs[l.Key],
					r.Description, r.Required, r.Critical, r.Weight)
				if err != nil {
					return fmt.Errorf("insert requirement %s/%s/%d: %w", s.SkillKey, l.Key, n, err)
				}
			}
		}
	}
	return nil
}

// compile-time check that the writer satisfies the interface.
var _ Writer = postgresWriter{}
