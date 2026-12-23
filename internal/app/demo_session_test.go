package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
)

type newDemoStore struct {
	demosession.Store
	created int
}

func (s *newDemoStore) CreateUser(context.Context, [32]byte, time.Time) (uuid.UUID, error) {
	s.created++
	return uuid.New(), nil
}

func TestDemoSessionOnlyOnHome(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := &newDemoStore{}
	app, err := NewApp(&config.Config{AppEnv: envProduction}, log, okPinger{}, nil, nil, nil, store, nil, nil, nil)
	require.NoError(t, err)

	for _, path := range []string{"/healthz", "/readyz", "/static/app.css", "/api/v1/"} {
		rec := httptest.NewRecorder()
		app.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code, path)
		require.Empty(t, rec.Header().Get("Set-Cookie"), path)
	}
	require.Zero(t, store.created)

	rec := httptest.NewRecorder()
	app.server.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, store.created)
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	require.True(t, cookies[0].HttpOnly)
	require.True(t, cookies[0].Secure)
}
