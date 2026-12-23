package demosession

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
)

func TestDemoSessionPostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	if container != nil {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			require.NoError(t, container.Terminate(ctx))
		})
	}
	require.NoError(t, err)
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer db.Close()
	migrations, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	require.NoError(t, err)
	_, err = migrations.Up(ctx)
	require.NoError(t, err)
	_, err = migrations.DownTo(ctx, 20261206165600)
	require.NoError(t, err)
	var existingID uuid.UUID
	require.NoError(t, db.QueryRowContext(ctx,
		"INSERT INTO users (display_name) VALUES ('Existing user') RETURNING id",
	).Scan(&existingID))
	_, err = migrations.Up(ctx)
	require.NoError(t, err)
	var existingDemo, emailNull, passwordNull bool
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT is_demo, email IS NULL, password_hash IS NULL FROM users WHERE id = $1", existingID,
	).Scan(&existingDemo, &emailNull, &passwordNull))
	require.False(t, existingDemo)
	require.True(t, emailNull)
	require.True(t, passwordNull)

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := Middleware(NewPostgresStore(pool), log, true)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := UserID(r.Context())
		if !ok {
			http.Error(w, "missing owner", 500)
			return
		}
		_, _ = io.WriteString(w, id.String())
	}))
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	require.NoError(t, err)
	newBrowser := func() *http.Client {
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		return &http.Client{Transport: server.Client().Transport, Jar: jar, Timeout: 5 * time.Second}
	}
	visit := func(browser *http.Client) (uuid.UUID, []*http.Cookie) {
		response, err := browser.Get(server.URL)
		require.NoError(t, err)
		defer response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
		require.Equal(t, "private, no-store", response.Header.Get("Cache-Control"))
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		id, err := uuid.Parse(string(body))
		require.NoError(t, err)
		require.NotEqual(t, uuid.Nil, id)
		return id, response.Cookies()
	}

	browserA, browserB := newBrowser(), newBrowser()
	firstID, cookies := visit(browserA)
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.Equal(t, cookieName, cookie.Name)
	require.True(t, cookie.HttpOnly)
	require.True(t, cookie.Secure)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, "/", cookie.Path)
	require.Equal(t, int(sessionTTL/time.Second), cookie.MaxAge)
	require.WithinDuration(t, time.Now().Add(sessionTTL), cookie.Expires, 2*time.Second)
	sameID, cookies := visit(browserA)
	require.Equal(t, firstID, sameID)
	require.Empty(t, cookies)
	secondID, _ := visit(browserB)
	require.NotEqual(t, firstID, secondID)

	browserA.Jar.SetCookies(serverURL, []*http.Cookie{{Name: cookieName, Path: "/", MaxAge: -1}})
	clearedID, _ := visit(browserA)
	require.NotEqual(t, firstID, clearedID)
	var demoName string
	var rawStored bool
	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT display_name, token_hash = $2
		FROM users JOIN demo_sessions ON user_id = users.id
		WHERE users.id = $1 AND is_demo AND email IS NULL AND password_hash IS NULL`,
		firstID, raw,
	).Scan(&demoName, &rawStored))
	require.Regexp(t, "^demo-[0-9]+$", demoName)
	require.False(t, rawStored)

	_, err = pool.Exec(ctx, "UPDATE demo_sessions SET expires_at = CURRENT_TIMESTAMP WHERE user_id = $1", secondID)
	require.NoError(t, err)
	expiredID, _ := visit(browserB)
	require.NotEqual(t, secondID, expiredID)
}

type unavailableStore struct{ Store }

func (unavailableStore) FindUser(context.Context, [32]byte) (uuid.UUID, error) {
	return uuid.Nil, errors.New("database unavailable")
}

func TestDemoSessionLookupFailureStopsRequest(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := Middleware(unavailableStore{}, log, false)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("request reached the handler without a session")
	}))
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: cookieName, Value: base64.RawURLEncoding.EncodeToString(make([]byte, tokenSize))})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Empty(t, response.Header().Get("Set-Cookie"))
}

type lookupStore struct {
	Store
	id    uuid.UUID
	err   error
	calls int
}

func (s *lookupStore) FindUser(context.Context, [32]byte) (uuid.UUID, error) {
	s.calls++
	return s.id, s.err
}

func TestOptionalMiddleware(t *testing.T) {
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, tokenSize))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, tt := range []struct {
		name        string
		value       string
		id          uuid.UUID
		err         error
		wantLookups int
		wantStatus  int
	}{
		{"no cookie", "", uuid.Nil, nil, 0, http.StatusOK},
		{"bad base64", "!", uuid.Nil, nil, 0, http.StatusOK},
		{"short token", "YWJj", uuid.Nil, nil, 0, http.StatusOK},
		{"expired", valid, uuid.Nil, ErrSessionNotFound, 1, http.StatusOK},
		{"found", valid, uuid.New(), nil, 1, http.StatusOK},
		{"store unavailable", valid, uuid.Nil, errors.New("db error"), 1, http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &lookupStore{id: tt.id, err: tt.err}
			called := false
			handler := OptionalMiddleware(store, log)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				id, ok := UserID(r.Context())
				require.Equal(t, tt.id != uuid.Nil, ok)
				require.Equal(t, tt.id, id)
			}))
			req := httptest.NewRequest(http.MethodGet, "/matrices", nil)
			if tt.value != "" {
				req.AddCookie(&http.Cookie{Name: cookieName, Value: tt.value})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, tt.wantStatus, rec.Code)
			require.Equal(t, tt.wantStatus == http.StatusOK, called)
			require.Equal(t, tt.wantLookups, store.calls)
			require.Empty(t, rec.Header().Values("Set-Cookie"))
			require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		})
	}
}

func TestIsReadOnly(t *testing.T) {
	for _, tt := range []struct {
		name string
		id   uuid.UUID
		want bool
	}{
		{"demo developer", demoseed.UserID("demo-dev"), true},
		{"demo manager", demoseed.UserID("demo-manager"), true},
		{"regular user", uuid.New(), false},
		{"no user", uuid.Nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			if tt.id != uuid.Nil {
				ctx = context.WithValue(ctx, userIDKey{}, tt.id)
			}
			require.Equal(t, tt.want, IsReadOnly(ctx))
		})
	}
}

func TestRequireWritable(t *testing.T) {
	for _, tt := range []struct {
		name       string
		id         uuid.UUID
		wantStatus int
	}{
		{"demo developer", demoseed.UserID("demo-dev"), http.StatusForbidden},
		{"demo manager", demoseed.UserID("demo-manager"), http.StatusForbidden},
		{"regular user", uuid.New(), http.StatusNoContent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var forbiddenCalls, writeCalls int
			onForbidden := func(w http.ResponseWriter, _ *http.Request) {
				forbiddenCalls++
				w.WriteHeader(http.StatusForbidden)
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				writeCalls++
				w.WriteHeader(http.StatusNoContent)
			})
			ctx := context.WithValue(t.Context(), userIDKey{}, tt.id)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/reports/new", nil)
			rec := httptest.NewRecorder()
			RequireWritable(onForbidden)(next).ServeHTTP(rec, req)

			// A 403 alone doesn't prove the write handler was never called.
			require.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantStatus == http.StatusForbidden {
				require.Equal(t, 1, forbiddenCalls)
				require.Zero(t, writeCalls)
			} else {
				require.Zero(t, forbiddenCalls)
				require.Equal(t, 1, writeCalls)
			}
		})
	}
}
