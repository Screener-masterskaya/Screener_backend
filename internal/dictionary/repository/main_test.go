package repository_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

var testPool *pgxpool.Pool

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

// runTests освобождает ресурсы до вызова os.Exit
func runTests(m *testing.M) (exitCode int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("dictionary"),
		tcpostgres.WithUsername("dictionary"),
		tcpostgres.WithPassword("test-password"),
		tcpostgres.BasicWaitStrategies(),
	)
	if container != nil {
		defer func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			if err := container.Terminate(cleanupCtx); err != nil {
				fmt.Fprintln(os.Stderr, "remove test container:", err)
				exitCode = 1
			}
		}()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "start test postgres:", err)
		return 1
	}

	databaseURL, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, "get test database URL:", err)
		return 1
	}
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open migration connection:", err)
		return 1
	}
	defer func() {
		if err := db.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "close migration connection:", err)
			exitCode = 1
		}
	}()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../../migrations"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "prepare test migrations:", err)
		return 1
	}
	if _, err := provider.Up(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "apply test migrations:", err)
		return 1
	}

	testPool, err = pgxpool.New(ctx, databaseURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open test pool:", err)
		return 1
	}
	defer testPool.Close()

	return m.Run()
}

// Тесты с общей БД выполняются последовательно без t.Parallel
func prepareTestDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_, err := testPool.Exec(t.Context(), `
		TRUNCATE evidence_signals, skills, skill_categories, fact_types, users, organizations CASCADE`)
	require.NoError(t, err)
	return testPool
}
