package seed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeStore struct {
	writer *fakeWriter
	err    error
}

func (s fakeStore) WithinTransaction(_ context.Context, fn func(Writer) error) error {
	if s.err != nil {
		return s.err
	}
	return fn(s.writer)
}

type fakeWriter struct {
	skills     map[string]uuid.UUID
	existing   map[string]bool // matrix keys whose version is already published
	publishErr error
	published  []string
}

func (w *fakeWriter) SystemSkillIDs(_ context.Context, keys []string) (map[string]uuid.UUID, error) {
	found := make(map[string]uuid.UUID)
	for _, k := range keys {
		if id, ok := w.skills[k]; ok {
			found[k] = id
		}
	}
	return found, nil
}

func (w *fakeWriter) Publish(_ context.Context, m Matrix, skillIDs map[string]uuid.UUID) (bool, error) {
	if w.publishErr != nil {
		return false, w.publishErr
	}
	for _, s := range m.Skills {
		if _, ok := skillIDs[s.SkillKey]; !ok {
			return false, errors.New("publish got an unresolved skill")
		}
	}
	if w.existing[m.Key] {
		return false, nil
	}
	w.published = append(w.published, m.Key)
	return true, nil
}

func templateWithKey(t *testing.T, key string, skills ...string) Matrix {
	t.Helper()

	m := mustParse(t, strings.Replace(validTemplate, `"key": "test-matrix"`, `"key": "`+key+`"`, 1))
	if len(skills) > 0 {
		base := m.Skills[0]
		m.Skills = nil
		for _, s := range skills {
			copied := base
			copied.SkillKey = s
			m.Skills = append(m.Skills, copied)
		}
	}
	return m
}

func TestApplyReportsPublishedAndUnchanged(t *testing.T) {
	w := &fakeWriter{
		skills:   map[string]uuid.UUID{"sql": uuid.New()},
		existing: map[string]bool{"old": true},
	}

	report, err := apply(context.Background(), fakeStore{writer: w},
		[]Matrix{templateWithKey(t, "new"), templateWithKey(t, "old")})

	require.NoError(t, err)
	assert.Equal(t, Report{Published: []string{"new v1"}, Unchanged: []string{"old v1"}}, report)
	assert.Equal(t, []string{"new"}, w.published)
}

func TestApplyFailsOnMissingSkills(t *testing.T) {
	w := &fakeWriter{skills: map[string]uuid.UUID{"sql": uuid.New()}}

	_, err := apply(context.Background(), fakeStore{writer: w},
		[]Matrix{templateWithKey(t, "backend", "zeta", "sql", "alpha")})

	require.Error(t, err)
	// Sorted, so the message is stable and easy to compare with the dictionary.
	assert.Contains(t, err.Error(), `matrix "backend": skills not found or inactive in the dictionary: alpha, zeta`)
	assert.Empty(t, w.published, "nothing is published when skills are missing")
}

func TestApplyWrapsPublishError(t *testing.T) {
	w := &fakeWriter{skills: map[string]uuid.UUID{"sql": uuid.New()}, publishErr: ErrArchived}

	_, err := apply(context.Background(), fakeStore{writer: w}, []Matrix{templateWithKey(t, "backend")})

	require.ErrorIs(t, err, ErrArchived)
	assert.Contains(t, err.Error(), `matrix "backend" version 1`)
}

func TestApplyReturnsStoreError(t *testing.T) {
	storeErr := errors.New("connection lost")

	report, err := apply(context.Background(), fakeStore{err: storeErr}, []Matrix{templateWithKey(t, "backend")})

	require.ErrorIs(t, err, storeErr)
	assert.Equal(t, Report{}, report)
}

func TestIDsAreStable(t *testing.T) {
	// Pinned: a changed namespace or format would orphan already seeded matrices.
	// The value is UUID v5 computed independently (Python uuid.uuid5).
	assert.Equal(t, "8ce9ed58-abe8-5484-946d-e87ca663254e", MatrixID("backend").String())

	assert.Equal(t, MatrixID("backend"), MatrixID("backend"))
	assert.NotEqual(t, MatrixID("backend"), MatrixID("qa"))
	assert.NotEqual(t, groupLogicalID("backend", "data"), groupLogicalID("qa", "data"))
	assert.NotEqual(t,
		requirementLogicalID("backend", "sql", "e1", 0),
		requirementLogicalID("backend", "sql", "e1", 1))
	assert.NotEqual(t,
		requirementLogicalID("backend", "sql", "e1", 0),
		requirementLogicalID("backend", "sql", "e2", 0))
}
