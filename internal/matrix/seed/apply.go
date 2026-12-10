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

// ErrArchived means a new version was requested for an archived matrix;
// archiving is terminal (matrix-lifecycle.md, § 3).
var ErrArchived = errors.New("matrix is archived")

// Store runs all matrix writes in a single transaction. Returning an error from
// fn must roll back all writes.
type Store interface {
	WithinTransaction(ctx context.Context, fn func(Writer) error) error
}

// MatrixState is what the database knows about a template's matrix.
type MatrixState struct {
	LatestVersion int // 0 when the matrix has no versions yet
	Archived      bool
}

// SkillRef is a system skill of the dictionary.
type SkillRef struct {
	ID     uuid.UUID
	Active bool
}

// Writer reads and writes matrices inside the transaction of Store.
type Writer interface {
	// LockMatrix creates the system matrix with ID MatrixID(m.Key) on first run,
	// refreshes its name and description unless it is archived, locks its row
	// and returns its state.
	LockMatrix(ctx context.Context, m Matrix) (MatrixState, error)
	// SystemSkills returns system skills found by key; unknown keys are absent.
	SystemSkills(ctx context.Context, keys []string) (map[string]SkillRef, error)
	// InsertVersion archives the current published version and publishes m.Version with all content.
	InsertVersion(ctx context.Context, m Matrix, skillIDs map[string]uuid.UUID) error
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
			name := fmt.Sprintf("%s v%d", m.Key, m.Version)

			published, err := publish(ctx, w, m)
			if err != nil {
				return fmt.Errorf("matrix %q version %d: %w", m.Key, m.Version, err)
			}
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

// publish decides whether m is a new version and writes it only then.
func publish(ctx context.Context, w Writer, m Matrix) (bool, error) {
	state, err := w.LockMatrix(ctx, m)
	if err != nil {
		return false, err
	}

	switch {
	case state.LatestVersion == m.Version:
		// Nothing to publish, so the dictionary is not checked: deactivating a skill
		// or archiving the matrix must not break a repeated seed and the app start.
		return false, nil
	case state.LatestVersion > m.Version:
		return false, fmt.Errorf("%w: %d in the database", ErrOlderVersion, state.LatestVersion)
	case state.Archived:
		return false, ErrArchived
	}

	ids, err := resolveSkills(ctx, w, m)
	if err != nil {
		return false, err
	}
	if err := w.InsertVersion(ctx, m, ids); err != nil {
		return false, err
	}
	return true, nil
}

// resolveSkills finds the template's skills for a new version. A deactivated skill
// must not be linked to a new version (matrix-lifecycle.md, § 4).
func resolveSkills(ctx context.Context, w Writer, m Matrix) (map[string]uuid.UUID, error) {
	keys := make([]string, len(m.Skills))
	for i, s := range m.Skills {
		keys[i] = s.SkillKey
	}

	found, err := w.SystemSkills(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("resolve skills: %w", err)
	}

	ids := make(map[string]uuid.UUID, len(keys))
	var missing, inactive []string
	for _, k := range keys {
		ref, ok := found[k]
		switch {
		case !ok:
			missing = append(missing, k)
		case !ref.Active:
			inactive = append(inactive, k)
		default:
			ids[k] = ref.ID
		}
	}

	var errs []error
	if len(missing) > 0 {
		slices.Sort(missing)
		errs = append(errs, fmt.Errorf("skills not found in the dictionary: %s", strings.Join(missing, ", ")))
	}
	if len(inactive) > 0 {
		slices.Sort(inactive)
		errs = append(errs, fmt.Errorf("skills deactivated in the dictionary: %s", strings.Join(inactive, ", ")))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return ids, nil
}
