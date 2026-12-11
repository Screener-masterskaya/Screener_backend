package seed

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dictseed "github.com/Screener-masterskaya/Screener_backend/internal/dictionary/seed"
)

// Every template skill must exist in the system dictionary catalog, otherwise
// `make seed` fails at runtime. This test catches it before a database is involved.
func TestTemplateSkillsExistInDictionaryCatalog(t *testing.T) {
	catalog, err := dictseed.Load()
	require.NoError(t, err)

	known := make(map[string]bool, len(catalog.Skills))
	for _, s := range catalog.Skills {
		known[s.Key] = true
	}

	matrices, err := Load()
	require.NoError(t, err)

	for _, m := range matrices {
		var missing []string
		for _, s := range m.Skills {
			if !known[s.SkillKey] {
				missing = append(missing, s.SkillKey)
			}
		}
		assert.Empty(t, missing, "matrix %q uses skills missing from the dictionary catalog", m.Key)
	}
}
