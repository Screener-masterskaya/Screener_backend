package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

func (h *Handler) checkRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pattern := chi.RouteContext(r.Context()).RoutePattern()
		switch pattern {
		case "/api/v1/manager/team/{user_id}":
			if h.ReadCard == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			if h.CardSession != nil {
				h.CardSession(next).ServeHTTP(w, r)
				return
			}
		case "/api/v1/matrices", "/api/v1/matrices/{id}":
			if h.matrixReader == nil {
				http.NotFound(w, r)
				return
			}
			// The generated binder uses URL.Query, which discards malformed pairs.
			if pattern == "/api/v1/matrices" {
				if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
					h.handleRequestError(w, r, err)
					return
				}
			} else if len(chi.URLParam(r, "id")) != len("00000000-0000-0000-0000-000000000000") {
				h.handleRequestError(w, r, &gen.InvalidParamFormatError{ParamName: "id", Err: errors.New("expected hyphenated UUID")})
				return
			}
		default:
			if h.service == nil {
				http.NotFound(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ListMatrices returns a page of public system matrices.
func (h *Handler) ListMatrices(ctx context.Context, request gen.ListMatricesRequestObject) (gen.ListMatricesResponseObject, error) {
	limit, err := listLimit(request.Params.Limit)
	if err != nil {
		return nil, err
	}
	params := catalog.ListParams{Limit: limit}
	if request.Params.Cursor != nil {
		after, err := decodeMatrixCursor(*request.Params.Cursor)
		if err != nil {
			return nil, invalidCursorError()
		}
		params.After = &after
	}

	page, err := h.matrixReader.ListMatrices(ctx, params)
	if err != nil {
		return nil, readError(err)
	}
	body := gen.MatrixPage{Items: make([]gen.MatrixSummary, 0, len(page.Items))}
	for _, item := range page.Items {
		body.Items = append(body.Items, gen.MatrixSummary{Id: item.ID, Name: item.Name, Description: item.Description})
	}
	if page.Next != nil {
		cursor, err := encodeMatrixCursor(*page.Next)
		if err != nil {
			return nil, err
		}
		body.NextCursor = &cursor
	}
	return gen.ListMatrices200JSONResponse{
		Body: body, Headers: gen.ListMatrices200ResponseHeaders{XRequestID: httpmw.RequestIDFromContext(ctx)},
	}, nil
}

// GetMatrix returns the current published version of a public system matrix.
func (h *Handler) GetMatrix(ctx context.Context, request gen.GetMatrixRequestObject) (gen.GetMatrixResponseObject, error) {
	matrix, err := h.matrixReader.GetMatrix(ctx, request.Id)
	if errors.Is(err, catalog.ErrMatrixNotFound) {
		return nil, &problemError{status: http.StatusNotFound, code: "not_found", title: "Matrix not found"}
	}
	if err != nil {
		return nil, readError(err)
	}
	return gen.GetMatrix200JSONResponse{
		Body: toMatrixDetail(matrix), Headers: gen.GetMatrix200ResponseHeaders{XRequestID: httpmw.RequestIDFromContext(ctx)},
	}, nil
}

func readError(err error) error {
	if dependencyUnavailable(err) {
		return &problemError{status: http.StatusServiceUnavailable, code: "unavailable", title: "Service unavailable", cause: err}
	}
	return err
}

func dependencyUnavailable(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case pgerrcode.ConnectionException, pgerrcode.ConnectionDoesNotExist, pgerrcode.ConnectionFailure,
			pgerrcode.SQLClientUnableToEstablishSQLConnection, pgerrcode.TooManyConnections,
			pgerrcode.AdminShutdown, pgerrcode.CrashShutdown, pgerrcode.CannotConnectNow:
			return true
		default:
			return false
		}
	}
	var networkErr *net.OpError
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkErr)
}
