package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestOpenAPIDictionaryWritesRequireToken(t *testing.T) {
	const filename = "../../api/openapi.yaml"
	spec, err := openapi3.NewLoader().LoadFromFile(filename)
	require.NoError(t, err)
	schemas, err := LoadDictionaryWriteSchemas(filename)
	require.NoError(t, err)
	require.NotEmpty(t, schemas)

	for route := range schemas {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			operation := spec.Paths.Value(route.path).GetOperation(route.method)
			require.NotNil(t, operation.Security)
			require.NotEmpty(t, *operation.Security)
			// Each entry is an alternative that must still require the token.
			for _, requirement := range *operation.Security {
				require.Contains(t, requirement, "DictionaryWriteToken")
			}
		})
	}
}

func TestDictionaryWriteRoutesFollowOpenAPI(t *testing.T) {
	const path = "/api/v1/example-dictionary"
	// Even with security omitted, the write route is loaded and protected at runtime.
	const spec = `openapi: 3.0.3
info:
  title: Dictionary API
  version: 1.0.0
paths:
  /api/v1/example-dictionary:
    post:
      tags: [dictionaries]
      requestBody:
        content:
          application/json:
            schema:
              type: object
      responses:
        '204':
          description: Updated
`

	t.Run("new write requires a token", func(t *testing.T) {
		filename := filepath.Join(t.TempDir(), "openapi.yaml")
		require.NoError(t, os.WriteFile(filename, []byte(spec), 0o600))
		schemas, err := LoadDictionaryWriteSchemas(filename)
		require.NoError(t, err)

		const token = "test-dictionary-token"
		router := chi.NewRouter()
		ok := func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}
		router.Group(func(r chi.Router) {
			r.Use(requireDictionaryWriteToken(schemas, token))
			r.Get(path, ok)
			r.Post(path, ok)
		})

		for _, test := range []struct {
			method string
			token  string
			status int
		}{
			{http.MethodGet, "", http.StatusNoContent},
			{http.MethodPost, "", http.StatusForbidden},
			{http.MethodPost, token, http.StatusNoContent},
		} {
			req := httptest.NewRequest(test.method, path, nil)
			if test.token != "" {
				req.Header.Set(dictionaryTokenHeader, test.token)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, test.status, rec.Code, rec.Body.String())
		}
	})
}
