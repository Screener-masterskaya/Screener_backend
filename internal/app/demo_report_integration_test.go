package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
)

func TestDemoBrowserReportOwnership(t *testing.T) {
	ctx := t.Context()
	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24", tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	defer func() { require.NoError(t, container.Terminate(ctx)) }()
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer db.Close()
	migrations, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	require.NoError(t, err)
	_, err = migrations.Up(ctx)
	require.NoError(t, err)
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()

	var version, level uuid.UUID
	err = pool.QueryRow(ctx, `WITH m AS (
 INSERT INTO matrices(name,scope,visibility) VALUES ('Demo','system','public') RETURNING id
 ), v AS (
 INSERT INTO matrix_versions(matrix_id,version_no,status,published_at)
 SELECT id,1,'published',now() FROM m RETURNING id
 )
 INSERT INTO levels(matrix_version_id,key,name,position)
 SELECT id,'e1','E1',1 FROM v RETURNING matrix_version_id,id`).Scan(&version, &level)
	require.NoError(t, err)
	app, err := NewApp(&config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), pool, nil, nil, nil, demosession.NewPostgresStore(pool), assessment.NewRepository(pool), evidence.NewRepository(pool), nil)
	require.NoError(t, err)
	server := httptest.NewServer(app.server.Handler)
	defer server.Close()
	browser := func() *http.Client {
		jar, err := cookiejar.New(nil)
		require.NoError(t, err)
		return &http.Client{Jar: jar}
	}
	request := func(client *http.Client, method, path string, input any, status int) []byte {
		t.Helper()
		var body bytes.Buffer
		if input != nil {
			require.NoError(t, json.NewEncoder(&body).Encode(input))
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, &body)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(data))
		return data
	}
	const tracks = "/api/v1/me/user-matrices"
	owner, other := browser(), browser()
	request(owner, http.MethodGet, "/", nil, 200)
	var track assessment.Track
	require.NoError(t, json.Unmarshal(request(owner, http.MethodPost, tracks, map[string]uuid.UUID{
		"matrix_version_id": version, "current_level_id": level, "target_level_id": level,
	}, 201), &track))
	path := tracks + "/" + track.ID.String() + "/self-assessment?period=2026-Q4"
	patch := map[string]any{"items": []assessment.Answer{}}
	saved := request(owner, http.MethodPatch, path, patch, 200)
	profilePath := "/api/v1/me/profile?track_id=" + track.ID.String() + "&period=2026-Q4"
	require.JSONEq(t, `{"max_level":1,"groups":[]}`, string(request(owner, http.MethodGet, profilePath, nil, 200)))
	request(other, http.MethodGet, profilePath, nil, 404)
	require.JSONEq(t, "[]", string(request(other, http.MethodGet, tracks, nil, 200)))
	request(other, http.MethodGet, path, nil, 404)
	request(other, http.MethodPatch, path, patch, 404)
	require.JSONEq(t, string(saved), string(request(owner, http.MethodGet, path, nil, 200)))

	// The evidence API is mounted under the same demo session.
	require.JSONEq(t, `{"items":[],"next_cursor":null}`, string(request(owner, http.MethodGet, "/api/v1/evidence", nil, 200)))
	request(other, http.MethodGet, "/api/v1/evidence/"+uuid.NewString(), nil, 404)

	// Clearing the jar starts a new session. The original owner and report survive.
	owner.Jar, err = cookiejar.New(nil)
	require.NoError(t, err)
	require.JSONEq(t, "[]", string(request(owner, http.MethodGet, tracks, nil, 200)))
	request(owner, http.MethodGet, path, nil, 404)
	var owners, reports int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_demo AND email IS NULL AND password_hash IS NULL").Scan(&owners))
	require.Equal(t, 3, owners)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assessments a JOIN user_matrices m ON m.id=a.user_matrix_id JOIN users u ON u.id=m.user_id WHERE a.created_by=u.id AND m.id=$1`, track.ID).Scan(&reports))
	require.Equal(t, 1, reports)
}
