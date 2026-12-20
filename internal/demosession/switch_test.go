package demosession

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
)

type switchStore struct {
	Store
	calls     int
	userID    uuid.UUID
	hash      [sha256.Size]byte
	expiresAt time.Time
	err       error
}

func (s *switchStore) CreateSessionForUser(ctx context.Context, userID uuid.UUID, hash [sha256.Size]byte, expiresAt time.Time) error {
	s.calls++
	s.userID = userID
	s.hash = hash
	s.expiresAt = expiresAt
	return s.err
}

func TestSwitchUserSuccess(t *testing.T) {
	store := &switchStore{}
	userID := demoseed.UserID("demo-dev")
	request := httptest.NewRequest(http.MethodPost, "/demo/switch/"+userID.String(), nil)
	cookie, err := SwitchUser(request, store, userID, false)

	require.NoError(t, err)
	require.NotNil(t, cookie)
	require.Equal(t, 1, store.calls)
	require.Equal(t, userID, store.userID)
	require.Equal(t, cookie.Expires, store.expiresAt)

	require.Equal(t, cookieName, cookie.Name)
	require.NotEmpty(t, cookie.Value)
	require.Equal(t, "/", cookie.Path)
	require.True(t, cookie.HttpOnly)
	require.False(t, cookie.Secure)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, int(sessionTTL/time.Second), cookie.MaxAge)
	require.WithinDuration(t, time.Now().Add(sessionTTL), cookie.Expires, 2*time.Second)

	token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	require.NoError(t, err)
	require.Len(t, token, tokenSize)
	require.Equal(t, sha256.Sum256(token), store.hash)
}

func TestSwitchUserForbidden(t *testing.T) {
	store := &switchStore{}
	userID := demoseed.UserID("demo-qa")
	request := httptest.NewRequest(http.MethodPost, "/demo/switch/"+userID.String(), nil)
	cookie, err := SwitchUser(request, store, userID, false)

	require.ErrorIs(t, err, ErrDemoUserNotFound)
	require.Nil(t, cookie)
	require.Zero(t, store.calls)
}

func TestSwitchUserStoreError(t *testing.T) {
	storeErr := errors.New("database unavailable")
	store := &switchStore{err: storeErr}
	userID := demoseed.UserID("demo-manager")
	request := httptest.NewRequest(http.MethodPost, "/demo/switch/"+userID.String(), nil)
	cookie, err := SwitchUser(request, store, userID, false)

	require.ErrorIs(t, err, storeErr)
	require.Nil(t, cookie)
	require.Equal(t, 1, store.calls)
	require.Equal(t, userID, store.userID)
}

func TestSwitchUserSecureCookie(t *testing.T) {

	tests := []struct {
		name          string
		url           string
		secureCookies bool
		wantSecure    bool
	}{
		{name: "http", url: "http://example.com", secureCookies: false, wantSecure: false},
		{name: "http forced secure", url: "http://example.com", secureCookies: true, wantSecure: true},
		{name: "https", url: "https://example.com", secureCookies: false, wantSecure: true},
		{name: "https forced secure", url: "https://example.com", secureCookies: true, wantSecure: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &switchStore{}
			userID := demoseed.UserID("demo-dev")
			request := httptest.NewRequest(http.MethodPost, tt.url, nil)
			cookie, err := SwitchUser(request, store, userID, tt.secureCookies)

			require.NoError(t, err)
			require.NotNil(t, cookie)
			require.Equal(t, tt.wantSecure, cookie.Secure)
		})
	}
}
