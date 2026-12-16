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

	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const (
	cookieName = "screener_demo"
	sessionTTL = 30 * 24 * time.Hour
	tokenSize  = 32
)

var ErrSessionNotFound = errors.New("demo session not found")

type Store interface {
	FindUser(ctx context.Context, hash [sha256.Size]byte) (uuid.UUID, error)
	CreateUser(ctx context.Context, hash [sha256.Size]byte, expiresAt time.Time) (uuid.UUID, error)
}

type userIDKey struct{}

// UserID returns the owner installed by the demo middleware.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDKey{}).(uuid.UUID)
	return id, ok && id != uuid.Nil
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
				// Raw database errors may contain query parameters.
				log.ErrorContext(ctx, "resolve demo session", slog.String("request_id", httpmw.RequestIDFromContext(ctx)))
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
			if cookie != nil {
				http.SetCookie(w, cookie)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, userIDKey{}, id)))
		})
	}
}

func resolveSession(ctx context.Context, r *http.Request, store Store, secureCookies bool) (uuid.UUID, *http.Cookie, error) {
	if cookie, err := r.Cookie(cookieName); err == nil {
		token, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value)
		if err == nil && len(token) == tokenSize {
			id, err := store.FindUser(ctx, sha256.Sum256(token))
			if !errors.Is(err, ErrSessionNotFound) {
				return id, nil, err
			}
		}
	}

	var token [tokenSize]byte
	rand.Read(token[:])
	expiresAt := time.Now().UTC().Add(sessionTTL).Truncate(time.Second)
	id, err := store.CreateUser(ctx, sha256.Sum256(token[:]), expiresAt)
	if err != nil {
		return uuid.Nil, nil, err
	}
	return id, &http.Cookie{
		Name:     cookieName,
		Value:    base64.RawURLEncoding.EncodeToString(token[:]),
		Path:     "/",
		Expires:  expiresAt,
		MaxAge:   int(sessionTTL / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureCookies || r.TLS != nil,
	}, nil
}
