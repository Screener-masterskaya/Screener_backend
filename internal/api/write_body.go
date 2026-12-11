package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
)

const maxDictionaryBodyBytes = 1 << 20

// validateDictionaryWrite проверяет тело по OpenAPI до вызова сгенерированного обработчика
func validateDictionaryWrite(schemas DictionaryWriteSchemas) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			route := dictionaryWriteRoute{path: chi.RouteContext(r.Context()).RoutePattern(), method: r.Method}
			schema := schemas[route]
			if schema == nil {
				next.ServeHTTP(w, r)
				return
			}

			data, problem := readDictionaryBody(w, r.Body)
			if problem != nil {
				writeProblem(w, r, problem)
				return
			}

			if problem := validateDictionaryBody(schema, r.Method, data); problem != nil {
				writeProblem(w, r, problem)
				return
			}
			// Сохраняем исходный JSON, чтобы обработчик различал описание null и пропущенное поле.
			r.Body = io.NopCloser(bytes.NewReader(data))
			next.ServeHTTP(w, r)
		})
	}
}

func readDictionaryBody(w http.ResponseWriter, body io.ReadCloser) ([]byte, *problemError) {
	limited := http.MaxBytesReader(w, body, maxDictionaryBodyBytes)
	data, err := io.ReadAll(limited)
	_ = limited.Close() // Для проверки тела важен результат чтения.
	if err == nil {
		return data, nil
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, &problemError{
			status: http.StatusRequestEntityTooLarge,
			code:   "payload_too_large",
			title:  "Payload too large",
		}
	}
	return nil, badRequest("could not read request body")
}

func validateDictionaryBody(schema *openapi3.Schema, method string, data []byte) *problemError {
	var values map[string]any
	if !utf8.Valid(data) || json.Unmarshal(data, &values) != nil || values == nil {
		return badRequest("body must be a JSON object encoded in UTF-8")
	}
	if _, hasKey := values["key"]; method == http.MethodPatch && hasKey {
		return badRequest("key cannot be changed")
	}

	if err := schema.VisitJSON(values, openapi3.VisitAsRequest()); err != nil {
		field := "body"
		var schemaErr *openapi3.SchemaError
		if errors.As(err, &schemaErr) {
			if schemaErr.SchemaField == "type" {
				return badRequest("invalid JSON field type")
			}
			if path := schemaErr.JSONPointer(); len(path) != 0 {
				field = strings.Join(path, ".")
			}
			if schemaErr.SchemaField == "required" {
				return validationError(field, "required", "field is required")
			}
		}
		return validationError(field, "invalid_value", "body does not match the OpenAPI schema")
	}
	return nil
}
