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
	states    map[string]MatrixState // by matrix key; absent means a new matrix
	skills    map[string]SkillRef
	insertErr error
	inserted  []string
}

func (w *fakeWriter) LockMatrix(_ context.Context, m Matrix) (MatrixState, error) {
	return w.states[m.Key], nil
}

func (w *fakeWriter) SystemSkills(_ context.Context, keys []string) (map[string]SkillRef, error) {
	found := make(map[string]SkillRef)
	for _, k := range keys {
		if ref, ok := w.skills[k]; ok {
			found[k] = ref
		}
	}
	return found, nil
}

func (w *fakeWriter) InsertVersion(_ context.Context, m Matrix, skillIDs map[string]uuid.UUID) error {
	if w.insertErr != nil {
		return w.insertErr
	}
	for _, s := range m.Skills {
		if _, ok := skillIDs[s.SkillKey]; !ok {
			return errors.New("insert got an unresolved skill")
		}
	}
	w.inserted = append(w.inserted, m.Key)
	return nil
}

func active() SkillRef   { return SkillRef{ID: uuid.New(), Active: true} }
func inactive() SkillRef { return SkillRef{ID: uuid.New(), Active: false} }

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
		states: map[string]MatrixState{"old": {LatestVersion: 1}},
		skills: map[string]SkillRef{"sql": active()},
	}

	report, err := apply(context.Background(), fakeStore{writer: w},
		[]Matrix{templateWithKey(t, "new"), templateWithKey(t, "old")})

	require.NoError(t, err)
	assert.Equal(t, Report{Published: []string{"new v1"}, Unchanged: []string{"old v1"}}, report)
	assert.Equal(t, []string{"new"}, w.inserted)
}

// Review of #55: a repeated seed must not depend on the dictionary, otherwise
// deactivating a template skill breaks `make seed` and the app start in compose.
func TestApplyExistingVersionIgnoresDictionaryChanges(t *testing.T) {
	tests := []struct {
		name  string
		state MatrixState
		skill map[string]SkillRef
	}{
		{name: "skill deactivated", state: MatrixState{LatestVersion: 1}, skill: map[string]SkillRef{"sql": inactive()}},
		{name: "skill missing", state: MatrixState{LatestVersion: 1}, skill: map[string]SkillRef{}},
		{name: "matrix archived", state: MatrixState{LatestVersion: 1, Archived: true}, skill: map[string]SkillRef{"sql": active()}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &fakeWriter{states: map[string]MatrixState{"backend": tt.state}, skills: tt.skill}

			report, err := apply(context.Background(), fakeStore{writer: w}, []Matrix{templateWithKey(t, "backend")})

			require.NoError(t, err)
			assert.Equal(t, []string{"backend v1"}, report.Unchanged)
			assert.Empty(t, w.inserted)
		})
	}
}

func TestApplyNewVersionChecksSkills(t *testing.T) {
	w := &fakeWriter{skills: map[string]SkillRef{"sql": active(), "old-skill": inactive(), "beta": inactive()}}

	_, err := apply(context.Background(), fakeStore{writer: w},
		[]Matrix{templateWithKey(t, "backend", "zeta", "sql", "old-skill", "alpha", "beta")})

	require.Error(t, err)
	// Sorted, so the message is stable and easy to compare with the dictionary.
	assert.Contains(t, err.Error(), "skills not found in the dictionary: alpha, zeta")
	assert.Contains(t, err.Error(), "skills deactivated in the dictionary: beta, old-skill")
	assert.Empty(t, w.inserted, "nothing is published when skills are missing or deactivated")
}

func TestApplyRejectsVersionConflicts(t *testing.T) {
	tests := []struct {
		name    string
		state   MatrixState
		wantErr error
	}{
		{name: "older template", state: MatrixState{LatestVersion: 2}, wantErr: ErrOlderVersion},
		{name: "new version of archived matrix", state: MatrixState{Archived: true}, wantErr: ErrArchived},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &fakeWriter{states: map[string]MatrixState{"backend": tt.state}, skills: map[string]SkillRef{"sql": active()}}

			_, err := apply(context.Background(), fakeStore{writer: w}, []Matrix{templateWithKey(t, "backend")})

			require.ErrorIs(t, err, tt.wantErr)
			assert.Contains(t, err.Error(), `matrix "backend" version 1`)
			assert.Empty(t, w.inserted)
		})
	}
}

func TestApplyWrapsWriterError(t *testing.T) {
	insertErr := errors.New("disk full")
	w := &fakeWriter{skills: map[string]SkillRef{"sql": active()}, insertErr: insertErr}

	_, err := apply(context.Background(), fakeStore{writer: w}, []Matrix{templateWithKey(t, "backend")})

	require.ErrorIs(t, err, insertErr)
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
