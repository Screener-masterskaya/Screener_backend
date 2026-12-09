package seed

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validTemplate is the smallest template that passes validation.
const validTemplate = `{
  "key": "test-matrix",
  "version": 1,
  "name": "Тестовая матрица",
  "levels": [
    {"key": "e1", "name": "Один"},
    {"key": "e2", "name": "Два"},
    {"key": "e3", "name": "Три"},
    {"key": "e4", "name": "Четыре"}
  ],
  "groups": [
    {"key": "core", "name": "Основа"}
  ],
  "skills": [
    {
      "skill": "sql",
      "group": "core",
      "requirements": {
        "e1": ["Пишет запрос"],
        "e2": ["Проектирует таблицу"],
        "e3": ["Разбирает план запроса"],
        "e4": ["Внедряет правила"]
      }
    }
  ]
}`

func TestLoadEmbeddedTemplates(t *testing.T) {
	matrices, err := Load()
	require.NoError(t, err)
	assert.NotEmpty(t, matrices)
}

// publishedVersions pins the content of every template version. A repeated seed skips
// a version that already exists, so an edit without a new version would never reach
// the database. When you change a template: bump its "version" and update the hash here.
var publishedVersions = map[string]struct {
	version int
	hash    string
}{
	"backend": {1, "c50394a74cbc04337e1b8dd21bdd588891269139e999c868550fceadf5636951"},
	"qa":      {1, "170c782af171ba675488a8d721dd448800decc8684c690a289d6d633dd46e312"},
}

func TestTemplateEditsBumpVersion(t *testing.T) {
	matrices, err := Load()
	require.NoError(t, err)

	for _, m := range matrices {
		t.Run(m.Key, func(t *testing.T) {
			hash, err := versionContentHash(m)
			require.NoError(t, err)

			pinned, ok := publishedVersions[m.Key]
			require.True(t, ok, "new template %q: add it to publishedVersions with version %d and hash %s", m.Key, m.Version, hash)
			require.Equal(t, pinned.version, m.Version,
				"template %q has a new version: set publishedVersions to version %d and hash %s", m.Key, m.Version, hash)
			assert.Equal(t, pinned.hash, hash,
				"template %q changed but its version is still %d: bump \"version\" in the file, then update publishedVersions", m.Key, m.Version)
		})
	}
}

func TestVersionContentHashIgnoresNameAndDescription(t *testing.T) {
	m := mustParse(t, validTemplate)
	before, err := versionContentHash(m)
	require.NoError(t, err)

	m.Name, m.Description = "Другое имя", "Другое описание"
	same, err := versionContentHash(m)
	require.NoError(t, err)
	assert.Equal(t, before, same, "name and description may change without a new version")

	m.Skills[0].Requirements["e1"][0].Description = "Другой текст"
	changed, err := versionContentHash(m)
	require.NoError(t, err)
	assert.NotEqual(t, before, changed, "a requirement edit is a content change")
}

// The library criterion of #34: at least two matrices.
func TestLibraryHasAtLeastTwoMatrices(t *testing.T) {
	matrices, err := Load()
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(matrices), 2)
}

func TestTemplateContent(t *testing.T) {
	// Content criteria: 15 skills x 4 levels, one requirement per cell (#39 for Backend).
	for _, key := range []string{"backend", "qa"} {
		t.Run(key, func(t *testing.T) {
			m := findMatrix(t, key)

			assert.Equal(t, 1, m.Version)
			assert.Equal(t, []string{"e1", "e2", "e3", "e4"}, levelKeys(m))
			assert.Len(t, m.Skills, 15)
			assert.Len(t, m.Groups, 5)

			total := 0
			for _, s := range m.Skills {
				for _, l := range m.Levels {
					reqs := s.Requirements[l.Key]
					require.Len(t, reqs, 1, "skill %s, level %s", s.SkillKey, l.Key)
					total += len(reqs)

					// Defaults from README.md until weights and flags are agreed.
					assert.Equal(t, Requirement{Description: reqs[0].Description, Weight: 1, Required: true, Critical: false}, reqs[0])
				}
				assert.Equal(t, 1.0, s.Weight, s.SkillKey)
			}
			assert.Equal(t, 60, total)

			for _, g := range m.Groups {
				assert.Equal(t, 1.0, g.Weight, g.Key)
			}
		})
	}
}

func TestParseValidTemplate(t *testing.T) {
	m, err := Parse([]byte(validTemplate))
	require.NoError(t, err)

	assert.Equal(t, "test-matrix", m.Key)
	assert.Equal(t, []string{"e1", "e2", "e3", "e4"}, levelKeys(m))
	assert.Equal(t, "Пишет запрос", m.Skills[0].Requirements["e1"][0].Description)
}

func TestParseDefaultsApplyOnlyToOmittedFields(t *testing.T) {
	src := strings.Replace(validTemplate, `"e1": ["Пишет запрос"]`,
		`"e1": [{"description": "Пишет запрос", "weight": 0, "required": false, "critical": true}]`, 1)
	src = strings.Replace(src, `{"key": "core", "name": "Основа"}`, `{"key": "core", "name": "Основа", "weight": 0.35}`, 1)

	m, err := Parse([]byte(src))
	require.NoError(t, err)

	// An explicit zero weight is kept: it means "does not affect the percent".
	assert.Equal(t, Requirement{Description: "Пишет запрос", Weight: 0, Required: false, Critical: true}, m.Skills[0].Requirements["e1"][0])
	assert.Equal(t, Requirement{Description: "Проектирует таблицу", Weight: 1, Required: true, Critical: false}, m.Skills[0].Requirements["e2"][0])
	assert.Equal(t, 0.35, m.Groups[0].Weight)
	assert.Equal(t, 1.0, m.Skills[0].Weight)
}

func TestParseRejectsInvalidTemplates(t *testing.T) {
	tests := []struct {
		name    string
		old     string
		new     string
		wantErr string
	}{
		{name: "unknown top-level field", old: `"version": 1,`, new: `"version": 1, "owner": "me",`, wantErr: `unknown field "owner"`},
		{name: "unknown requirement field", old: `"e1": ["Пишет запрос"]`, new: `"e1": [{"description": "Пишет запрос", "wieght": 1}]`, wantErr: `unknown field "wieght"`},
		{name: "requirement of wrong kind", old: `"e1": ["Пишет запрос"]`, new: `"e1": [["Пишет запрос"]]`, wantErr: "must be a string or an object"},
		{name: "matrix key not kebab-case", old: `"key": "test-matrix"`, new: `"key": "Test_Matrix"`, wantErr: `key "Test_Matrix" is not kebab-case`},
		{name: "version below 1", old: `"version": 1`, new: `"version": 0`, wantErr: "version must be at least 1"},
		{name: "empty name", old: `"name": "Тестовая матрица"`, new: `"name": ""`, wantErr: "name is empty"},
		{name: "too few levels", old: `,
    {"key": "e4", "name": "Четыре"}`, new: "", wantErr: "expected 4-5 levels, got 3"},
		{name: "duplicate level key", old: `{"key": "e4", "name": "Четыре"}`, new: `{"key": "e3", "name": "Четыре"}`, wantErr: `duplicate key "e3"`},
		{name: "unknown group", old: `"group": "core"`, new: `"group": "data"`, wantErr: `unknown group "data"`},
		{name: "skill key not kebab-case", old: `"skill": "sql"`, new: `"skill": "SQL"`, wantErr: `key "SQL" is not kebab-case`},
		{name: "empty cell", old: `,
        "e4": ["Внедряет правила"]`, new: "", wantErr: "level e4: expected 1-3 requirements, got 0"},
		{name: "too many requirements", old: `"e4": ["Внедряет правила"]`, new: `"e4": ["a", "b", "c", "d"]`, wantErr: "level e4: expected 1-3 requirements, got 4"},
		{name: "requirement for unknown level", old: `"e4": ["Внедряет правила"]`, new: `"e4": ["Внедряет правила"], "e9": ["Лишний"]`, wantErr: `requirements for unknown level "e9"`},
		{name: "empty requirement", old: `"e1": ["Пишет запрос"]`, new: `"e1": [""]`, wantErr: "description is empty"},
		{name: "weight above 1", old: `{"key": "core", "name": "Основа"}`, new: `{"key": "core", "name": "Основа", "weight": 1.5}`, wantErr: "weight 1.5 is outside 0..1"},
		{name: "negative weight", old: `"group": "core"`, new: `"group": "core", "weight": -0.1`, wantErr: "weight -0.1 is outside 0..1"},
		{name: "two JSON values", old: "", new: "", wantErr: "exactly one JSON value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := validTemplate + " {}"
			if tt.old != "" {
				require.Contains(t, validTemplate, tt.old, "test case must change the template")
				src = strings.Replace(validTemplate, tt.old, tt.new, 1)
			}

			_, err := Parse([]byte(src))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestParseReportsAllProblems(t *testing.T) {
	src := strings.Replace(validTemplate, `"key": "test-matrix"`, `"key": "Bad Key"`, 1)
	src = strings.Replace(src, `"group": "core"`, `"group": "missing"`, 1)

	_, err := Parse([]byte(src))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not kebab-case")
	assert.Contains(t, err.Error(), `unknown group "missing"`)
}

func TestLoadRejectsDuplicateMatrixKeys(t *testing.T) {
	fsys := fstest.MapFS{
		"matrices/a.json": {Data: []byte(validTemplate)},
		"matrices/b.json": {Data: []byte(validTemplate)},
	}

	_, err := load(fsys)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `b.json: matrix key "test-matrix" is already used in a.json`)
}

func TestLoadNamesTheBrokenFile(t *testing.T) {
	fsys := fstest.MapFS{
		"matrices/ok.json":     {Data: []byte(validTemplate)},
		"matrices/broken.json": {Data: []byte(`{"key": `)},
	}

	_, err := load(fsys)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broken.json")
}

func TestLoadRequiresTemplates(t *testing.T) {
	_, err := load(fstest.MapFS{})
	require.Error(t, err)
}

func findMatrix(t *testing.T, key string) Matrix {
	t.Helper()

	matrices, err := Load()
	require.NoError(t, err)
	for _, m := range matrices {
		if m.Key == key {
			return m
		}
	}
	t.Fatalf("matrix %q not found", key)
	return Matrix{}
}

func levelKeys(m Matrix) []string {
	keys := make([]string, len(m.Levels))
	for i, l := range m.Levels {
		keys[i] = l.Key
	}
	return keys
}

func mustParse(t *testing.T, src string) Matrix {
	t.Helper()

	m, err := Parse([]byte(src))
	require.NoError(t, err)
	return m
}
