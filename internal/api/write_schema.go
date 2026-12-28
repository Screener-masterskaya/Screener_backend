package api

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/getkin/kin-openapi/openapi3"
)

type dictionaryWriteRoute struct {
	path   string
	method string
}

const dictionaryWriteSecurityScheme = "DictionaryWriteToken"

// DictionaryWriteSchemas хранит защищённые маршруты записи и схемы их тел запросов.
type DictionaryWriteSchemas map[dictionaryWriteRoute]*openapi3.Schema

// LoadDictionaryWriteSchemas загружает и проверяет схемы при запуске сервера.
func LoadDictionaryWriteSchemas(filename string) (DictionaryWriteSchemas, error) {
	spec, err := openapi3.NewLoader().LoadFromFile(filename)
	if err != nil {
		return nil, fmt.Errorf("load dictionary OpenAPI specification: %w", err)
	}

	schemas := make(DictionaryWriteSchemas)
	for path, item := range spec.Paths.Map() {
		if item == nil {
			continue
		}
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			operation := item.GetOperation(method)
			if operation == nil || !slices.Contains(operation.Tags, "dictionaries") {
				continue
			}

			mediaType := "application/json"
			if method == http.MethodPatch {
				mediaType = "application/merge-patch+json"
			}
			var content *openapi3.MediaType
			if body := operation.RequestBody; body != nil && body.Value != nil {
				content = body.Value.Content[mediaType]
			}
			if content == nil || content.Schema == nil || content.Schema.Value == nil {
				return nil, fmt.Errorf("dictionary OpenAPI schema missing for %s %s (%s)", method, path, mediaType)
			}
			if !requiresDictionaryWriteToken(operation.Security) {
				return nil, fmt.Errorf("dictionary OpenAPI %s security must be required for %s %s", dictionaryWriteSecurityScheme, method, path)
			}
			schemas[dictionaryWriteRoute{path: path, method: method}] = content.Schema.Value
		}
	}
	return schemas, nil
}

func requiresDictionaryWriteToken(security *openapi3.SecurityRequirements) bool {
	if security == nil || len(*security) == 0 {
		return false
	}
	// OpenAPI treats each entry as an alternative, so every entry must require the token.
	for _, requirement := range *security {
		if _, ok := requirement[dictionaryWriteSecurityScheme]; !ok {
			return false
		}
	}
	return true
}
