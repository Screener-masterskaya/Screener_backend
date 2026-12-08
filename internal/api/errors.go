package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

// problemError — ожидаемая ошибка API, которую нужно отдать как RFC 9457.
type problemError struct {
	status int
	code   string
	title  string
	detail string
	fields []FieldError
}

// invalidQueryParameter сообщает о синтаксически неверном query-параметре.
func invalidQueryParameter(field, message string) *problemError {
	return &problemError{
		status: http.StatusBadRequest,
		code:   "bad_request",
		title:  "Bad request",
		fields: []FieldError{{Field: field, Code: "invalid_format", Message: message}},
	}
}

// validationError сообщает о синтаксически верном, но недопустимом значении.
func validationError(field, code, message string) *problemError {
	return &problemError{
		status: http.StatusUnprocessableEntity,
		code:   "validation_failed",
		title:  "Request validation failed",
		fields: []FieldError{{Field: field, Code: code, Message: message}},
	}
}

// invalidCursorError сообщает, что курсор испорчен или не подходит к фильтрам.
func invalidCursorError() *problemError {
	return &problemError{
		status: http.StatusUnprocessableEntity,
		code:   "invalid_cursor",
		title:  "Invalid cursor",
		detail: "cursor is malformed or does not match the request filters",
	}
}

// writeJSON пишет успешный JSON-ответ с согласованным Content-Type.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// Заголовки уже отправлены; ошибку кодирования остаётся только проигнорировать.
	_ = json.NewEncoder(w).Encode(payload)
}

// writeProblem пишет ошибку в формате RFC 9457.
func writeProblem(w http.ResponseWriter, r *http.Request, problem *problemError) {
	body := Problem{
		Type:      problemType(problem.code),
		Title:     problem.title,
		Status:    problem.status,
		Code:      problem.code,
		RequestID: httpmw.RequestIDFromContext(r.Context()),
	}

	if problem.detail != "" {
		detail := problem.detail
		body.Detail = &detail
	}
	if len(problem.fields) > 0 {
		body.Errors = problem.fields
	}
	instance := r.URL.Path
	body.Instance = &instance

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.status)
	_ = json.NewEncoder(w).Encode(body)
}

// problemType строит URI типа проблемы из стабильного кода.
func problemType(code string) string {
	return "/problems/" + strings.ReplaceAll(code, "_", "-")
}
