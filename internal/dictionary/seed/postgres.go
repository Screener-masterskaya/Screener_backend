package seed

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore writes the system catalog to the migrated database.
type PostgresStore struct {
	Pool *pgxpool.Pool
}

func (s PostgresStore) WithinTransaction(ctx context.Context, fn func(Writer) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		return fn(postgresWriter{tx: tx})
	})
}

type postgresWriter struct {
	tx pgx.Tx
}

func (w postgresWriter) UpsertEntries(ctx context.Context, categories, factTypes []Entry) error {
	for _, entry := range categories {
		_, err := w.tx.Exec(ctx, `
			INSERT INTO skill_categories (key, name) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name
			WHERE skill_categories.name IS DISTINCT FROM EXCLUDED.name`, entry.Key, entry.Name)
		if err != nil {
			return fmt.Errorf("category %q: %w", entry.Key, err)
		}
	}
	for _, entry := range factTypes {
		_, err := w.tx.Exec(ctx, `
			INSERT INTO fact_types (key, name) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name
			WHERE fact_types.name IS DISTINCT FROM EXCLUDED.name`, entry.Key, entry.Name)
		if err != nil {
			return fmt.Errorf("fact type %q: %w", entry.Key, err)
		}
	}
	return nil
}

func (w postgresWriter) UpsertSkill(ctx context.Context, skill Entry, categoryKey string) error {
	_, err := w.tx.Exec(ctx, `
		INSERT INTO skills (key, name, category_id, scope, active)
		VALUES ($1, $2, (SELECT id FROM skill_categories WHERE key = $3), 'system', true)
		ON CONFLICT (key) WHERE scope = 'system' DO UPDATE
		SET name = EXCLUDED.name, category_id = EXCLUDED.category_id, updated_at = CURRENT_TIMESTAMP
		WHERE (skills.name, skills.category_id) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.category_id)`,
		skill.Key, skill.Name, categoryKey)
	return err
}

func (w postgresWriter) UpsertSignals(ctx context.Context, skillKey string, signals []Entry) error {
	for _, signal := range signals {
		_, err := w.tx.Exec(ctx, `
			INSERT INTO evidence_signals (skill_id, description)
			VALUES ((SELECT id FROM skills WHERE scope = 'system' AND key = $1), $2)
			ON CONFLICT (skill_id, md5(description)) DO NOTHING`, skillKey, signal.Name)
		if err != nil {
			return fmt.Errorf("signal %q: %w", signal.Key, err)
		}
	}
	return nil
}
