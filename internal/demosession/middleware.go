// Package demosession identifies the owner of data in an anonymous browser session.
package demosession

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const (
	cookieName = "screener_demo"
	sessionTTL = 30 * 24 * time.Hour
	tokenSize  = 32
)

var ErrSessionNotFound = errors.New("demo session not found")
var ErrDemoUserNotFound = errors.New("demo user not found")

type Store interface {
	FindUser(ctx context.Context, hash [sha256.Size]byte) (uuid.UUID, error)
	CreateUser(ctx context.Context, hash [sha256.Size]byte, expiresAt time.Time) (uuid.UUID, error)
	CreateSessionForUser(ctx context.Context, userID uuid.UUID, hash [sha256.Size]byte, expiresAt time.Time) error
}

type userIDKey struct{}

// UserID returns the owner installed by the demo middleware.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
}

// IsReadOnly разрешено ли текущему пользователю только чтение
func IsReadOnly(ctx context.Context) bool {
	id, ok := UserID(ctx)
	if !ok {
		return false
	}
	return demoseed.IsSwitchableUser(id)
}

// Middleware establishes a demo session before serving a personal route.
// secureCookies enables secure cookies behind a TLS-terminating reverse proxy.
func Middleware(store Store, log *slog.Logger, secureCookies bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			ctx := r.Context()
			id, cookie, err := resolveSession(ctx, r, store, secureCookies)
			if err != nil || id == uuid.Nil {
				sessionError(w, ctx, log)
				return
			}
			if cookie != nil {
				http.SetCookie(w, cookie)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, userIDKey{}, id)))
		})
	}
}

// OptionalMiddleware reads an existing session on public pages. A visitor
// without a valid cookie stays anonymous and no database records are created.
func OptionalMiddleware(store Store, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			ctx := r.Context()
			id, err := lookupSession(ctx, r, store)
			if errors.Is(err, ErrSessionNotFound) {
				next.ServeHTTP(w, r)
				return
			}
			if err != nil || id == uuid.Nil {
				sessionError(w, ctx, log)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, userIDKey{}, id)))
		})
	}
}

// RequireWritable запрещает запись пользователям с доступом только для чтения.
// При запрете вызывает onForbidden и прекращает обработку запроса.
// Подключается после middleware определения сессии.
func RequireWritable(onForbidden http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if IsReadOnly(r.Context()) {
				onForbidden(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func sessionError(w http.ResponseWriter, ctx context.Context, log *slog.Logger) {
	// Raw database errors may contain query parameters.
	log.ErrorContext(ctx, "resolve demo session", slog.String("request_id", httpmw.RequestIDFromContext(ctx)))
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}

// lookupSession reads the current session without creating a user or issuing a cookie.
func lookupSession(ctx context.Context, r *http.Request, store Store) (uuid.UUID, error) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return uuid.Nil, ErrSessionNotFound
	}

	token, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value)
	if err != nil || len(token) != tokenSize {
		return uuid.Nil, ErrSessionNotFound
	}
	return store.FindUser(ctx, sha256.Sum256(token))
}

func resolveSession(ctx context.Context, r *http.Request, store Store, secureCookies bool) (uuid.UUID, *http.Cookie, error) {
	id, err := lookupSession(ctx, r, store)
	if !errors.Is(err, ErrSessionNotFound) {
		return id, nil, err
	}

	cookie, hash := newSessionCookie(r, secureCookies)
	id, err = store.CreateUser(ctx, hash, cookie.Expires)
	if err != nil {
		return uuid.Nil, nil, err
	}
	return id, cookie, nil
}

func newSessionCookie(r *http.Request, secureCookies bool) (*http.Cookie, [sha256.Size]byte) {
	var token [tokenSize]byte
	rand.Read(token[:])
	expiresAt := time.Now().UTC().Add(sessionTTL).Truncate(time.Second)
	hash := sha256.Sum256(token[:])

	return &http.Cookie{
		Name:     cookieName,
		Value:    base64.RawURLEncoding.EncodeToString(token[:]),
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureCookies || r.TLS != nil,
	}, hash
}
