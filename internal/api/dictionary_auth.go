package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"

	"github.com/go-chi/chi/v5"
)

const dictionaryTokenHeader = "X-Dictionary-Token"

// Register this before the generated handlers, which bind path parameters before
// running their operation middleware.
func requireDictionaryWriteToken(token string) func(http.Handler) http.Handler {
	expected := sha256.Sum256([]byte(token))
	enabled := token != ""
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route := dictionaryWriteRoute{path: chi.RouteContext(r.Context()).RoutePattern(), method: r.Method}
			switch route {
			case dictionaryWriteRoute{path: "/api/v1/skills", method: http.MethodPost},
				dictionaryWriteRoute{path: "/api/v1/skills/{id}", method: http.MethodPatch},
				dictionaryWriteRoute{path: "/api/v1/skill-categories", method: http.MethodPost},
				dictionaryWriteRoute{path: "/api/v1/skill-categories/{id}", method: http.MethodPatch}:
				if !enabled {
					writeProblem(w, r, &problemError{
						status: http.StatusForbidden,
						title:  "Dictionary write is disabled",
						code:   "dictionary_write_disabled",
					})
					return
				}
				values := r.Header.Values(dictionaryTokenHeader)
				if len(values) != 1 || !matchesDictionaryToken(values[0], expected) {
					writeProblem(w, r, &problemError{
						status: http.StatusForbidden,
						title:  "Invalid dictionary token",
						code:   "dictionary_token_invalid",
					})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func matchesDictionaryToken(token string, expected [sha256.Size]byte) bool {
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], expected[:]) == 1
}
