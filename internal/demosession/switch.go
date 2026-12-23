package demosession

import (
	"net/http"

	"github.com/google/uuid"

	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
)

// SwitchUser возвращает подготовленные cookie новой сессии
func SwitchUser(r *http.Request, store Store, userID uuid.UUID, secureCookies bool) (*http.Cookie, error) {
	if !demoseed.IsSwitchableUser(userID) {
		return nil, ErrDemoUserNotFound
	}
	cookie, hash := newSessionCookie(r, secureCookies)
	err := store.CreateSessionForUser(r.Context(), userID, hash, cookie.Expires)
	if err != nil {
		return nil, err
	}
	return cookie, nil
}
