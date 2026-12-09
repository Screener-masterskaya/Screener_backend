package seed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// ErrOlderVersion means the database already has a newer version of a template
// than the file: the seed never goes back.
var ErrOlderVersion = errors.New("database has a newer version than the template")

// ErrArchived means the matrix was archived; archiving is terminal (matrix-lifecycle.md, § 3).
var ErrArchived = errors.New("matrix is archived")

// Store runs all matrix writes in a single transaction. Returning an error from
// fn must roll back all writes.
type Store interface {
	WithinTransaction(ctx context.Context, fn func(Writer) error) error
}

// Writer resolves dictionary skills and publishes template versions.
type Writer interface {
	// SystemSkillIDs returns IDs of active system skills found by key;
	// unknown and deactivated keys are absent.
	SystemSkillIDs(ctx context.Context, keys []string) (map[string]uuid.UUID, error)
	// Publish makes m.Version the published version of the matrix with ID MatrixID(m.Key).
	// It returns false when that version already exists and nothing was changed.
	Publish(ctx context.Context, m Matrix, skillIDs map[string]uuid.UUID) (bool, error)
}

// Report tells which templates got a new version.
type Report struct {
	Published []string // "backend v1"
	Unchanged []string
}

// Apply validates the embedded templates and publishes them in one transaction.
// Dictionary skills must be seeded first.
func Apply(ctx context.Context, store Store) (Report, error) {
	matrices, err := Load()
	if err != nil {
		return Report{}, err
	}
	return apply(ctx, store, matrices)
}

func apply(ctx context.Context, store Store, matrices []Matrix) (Report, error) {
	var report Report

	err := store.WithinTransaction(ctx, func(w Writer) error {
		report = Report{}

		for _, m := range matrices {
			keys := skillKeys(m)
			ids, err := w.SystemSkillIDs(ctx, keys)
			if err != nil {
				return fmt.Errorf("matrix %q: resolve skills: %w", m.Key, err)
			}
			if missing := missingKeys(keys, ids); len(missing) > 0 {
				return fmt.Errorf("matrix %q: skills not found or inactive in the dictionary: %s", m.Key, strings.Join(missing, ", "))
			}

			published, err := w.Publish(ctx, m, ids)
			if err != nil {
				return fmt.Errorf("matrix %q version %d: %w", m.Key, m.Version, err)
			}

			name := fmt.Sprintf("%s v%d", m.Key, m.Version)
			if published {
				report.Published = append(report.Published, name)
			} else {
				report.Unchanged = append(report.Unchanged, name)
			}
		}
		return nil
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

func skillKeys(m Matrix) []string {
	keys := make([]string, len(m.Skills))
	for i, s := range m.Skills {
		keys[i] = s.SkillKey
	}
	return keys
}

func missingKeys(keys []string, found map[string]uuid.UUID) []string {
	var missing []string
	for _, k := range keys {
		if _, ok := found[k]; !ok {
			missing = append(missing, k)
		}
	}
	slices.Sort(missing)
	return missing
}
