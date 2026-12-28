package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestDictionaryWriteRoutesFollowOpenAPI(t *testing.T) {
	const path = "/api/v1/example-dictionary"
	const security = "      security:\n        - DictionaryWriteToken: []\n"
	const spec = `openapi: 3.0.3
info:
  title: Dictionary API
  version: 1.0.0
paths:
  /api/v1/example-dictionary:
    post:
      tags: [dictionaries]
` + security + `      requestBody:
        content:
          application/json:
            schema:
              type: object
      responses:
        '204':
          description: Updated
components:
  securitySchemes:
    DictionaryWriteToken:
      type: apiKey
      in: header
      name: X-Dictionary-Token
`

	for _, test := range []struct {
		name     string
		security string
	}{
		{name: "missing"},
		{name: "optional", security: security + "        - {}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "openapi.yaml")
			withoutRequiredToken := strings.Replace(spec, security, test.security, 1)
			require.NoError(t, os.WriteFile(filename, []byte(withoutRequiredToken), 0o600))
			_, err := LoadDictionaryWriteSchemas(filename)
			require.ErrorContains(t, err, "dictionary OpenAPI DictionaryWriteToken security must be required for POST "+path)
		})
	}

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
