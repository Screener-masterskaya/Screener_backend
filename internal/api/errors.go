package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

// problemError — ожидаемая ошибка API, которую нужно отдать как RFC 9457.
type problemError struct {
	status int
	code   string
	title  string
	detail string
	fields []gen.FieldError
}

func (e *problemError) Error() string {
	if e.detail != "" {
		return e.detail
	}
	return e.code
}

// validationError сообщает о синтаксически верном, но недопустимом значении.
func validationError(field, code, message string) *problemError {
	return &problemError{
		status: http.StatusUnprocessableEntity,
		code:   "validation_failed",
		title:  "Request validation failed",
		fields: []gen.FieldError{{Field: field, Code: code, Message: message}},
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

// handleRequestError отвечает на ошибки разбора query-параметров.
func (h *Handler) handleRequestError(w http.ResponseWriter, r *http.Request, err error) {
	problem := &problemError{
		status: http.StatusBadRequest,
		code:   "bad_request",
		title:  "Bad request",
		detail: "invalid query parameters",
	}

	var invalidFormat *gen.InvalidParamFormatError
	var required *gen.RequiredParamError
	var tooMany *gen.TooManyValuesForParamError
	switch {
	case errors.As(err, &invalidFormat):
		problem.fields = []gen.FieldError{{
			Field:   invalidFormat.ParamName,
			Code:    "invalid_format",
			Message: "invalid value for query parameter",
		}}
	case errors.As(err, &required):
		problem.fields = []gen.FieldError{{
			Field:   required.ParamName,
			Code:    "required",
			Message: "query parameter is required",
		}}
	case errors.As(err, &tooMany):
		problem.fields = []gen.FieldError{{
			Field:   tooMany.ParamName,
			Code:    "invalid_value",
			Message: "query parameter must have exactly one value",
		}}
	}

	writeProblem(w, r, problem)
}

// handleResponseError превращает ошибку обработчика в problem+json.
func (h *Handler) handleResponseError(w http.ResponseWriter, r *http.Request, err error) {
	var problem *problemError
	if errors.As(err, &problem) {
		writeProblem(w, r, problem)
		return
	}

	if errors.Is(err, model.ErrInvalidArgument) {
		writeProblem(w, r, &problemError{
			status: http.StatusUnprocessableEntity,
			code:   "validation_failed",
			title:  "Request validation failed",
			detail: "invalid query parameters",
		})
		return
	}

	h.logError(r, err)
	writeProblem(w, r, &problemError{
		status: http.StatusInternalServerError,
		code:   "internal",
		title:  "Internal server error",
	})
}

func (h *Handler) logError(r *http.Request, err error) {
	if h.log == nil {
		return
	}
	h.log.ErrorContext(r.Context(), "api request failed",
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpmw.RequestIDFromContext(r.Context()),
	)
}

// writeProblem пишет ошибку в формате RFC 9457.
func writeProblem(w http.ResponseWriter, r *http.Request, problem *problemError) {
	body := gen.Problem{
		Type:      problemType(problem.code),
		Title:     problem.title,
		Status:    problem.status,
		Code:      problem.code,
		RequestId: httpmw.RequestIDFromContext(r.Context()),
	}

	if problem.detail != "" {
		detail := problem.detail
		body.Detail = &detail
	}
	if len(problem.fields) > 0 {
		fields := problem.fields
		body.Errors = &fields
	}
	instance := r.URL.Path
	body.Instance = &instance

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.status)
	// Заголовки уже отправлены; ошибку кодирования остаётся только проигнорировать.
	_ = json.NewEncoder(w).Encode(body)
}

// problemType строит URI типа проблемы из стабильного кода.
func problemType(code string) string {
	return "/problems/" + strings.ReplaceAll(code, "_", "-")
}

// jsonCharset добавляет charset к успешным JSON-ответам сгенерированного кода.
func jsonCharset(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&charsetWriter{ResponseWriter: w}, r)
	})
}

type charsetWriter struct {
	http.ResponseWriter
}

func (w *charsetWriter) WriteHeader(statusCode int) {
	w.ensureJSONCharset()
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *charsetWriter) Write(data []byte) (int, error) {
	w.ensureJSONCharset()
	return w.ResponseWriter.Write(data)
}

func (w *charsetWriter) ensureJSONCharset() {
	if w.Header().Get("Content-Type") == "application/json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
}

// Unwrap нужен middleware, которые ищут исходный ResponseWriter.
func (w *charsetWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
