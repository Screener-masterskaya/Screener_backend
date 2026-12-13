// Command seed validates or loads the system dictionary catalog and matrix templates.
// С флагом --demo после базовых данных загружаются демо-пользователи и заполненный
// self-assessment demo-dev (см. internal/demo/seed).
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/seed"
	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) > 1 || (len(args) == 1 && args[0] != "--check" && args[0] != "--demo") {
		fmt.Fprintln(errOut, "usage: seed [--check|--demo]")
		return 2
	}
	if len(args) == 0 || args[0] == "--demo" {
		return importCatalog(ctx, out, errOut, len(args) == 1)
	}
	catalog, err := seed.Load()
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	signals := 0
	for _, skill := range catalog.Skills {
		signals += len(skill.Signals)
	}
	fmt.Fprintf(out, "Seed data valid: %d categories, %d fact types, %d skills, %d evidence signals\n",
		len(catalog.Categories), len(catalog.FactTypes), len(catalog.Skills), signals)

	matrices, err := matrixseed.Load()
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintf(out, "Matrix templates valid: %d\n", len(matrices))
	return 0
}

func importCatalog(ctx context.Context, out, errOut io.Writer, demo bool) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}

	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL, cfg.Postgres)
	if err != nil {
		fmt.Fprintln(errOut, "could not connect to PostgreSQL for dictionary seed")
		return 1
	}
	defer pool.Close()

	if err := seed.Apply(ctx, seed.PostgresStore{Pool: pool}); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintln(out, "System dictionary seed applied")

	// Matrices refer to dictionary skills, so they go after the dictionary.
	report, err := matrixseed.Apply(ctx, matrixseed.PostgresStore{Pool: pool})
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintf(out, "Matrix templates applied: published %v, unchanged %v\n", report.Published, report.Unchanged)

	if demo {
		// Демо-данные ссылаются на опубликованные версии матриц, поэтому идут последними.
		if err := demoseed.Apply(ctx, demoseed.PostgresStore{Pool: pool}); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		fmt.Fprintln(out, "Demo data applied: demo-manager with team, demo-dev self-assessment")
	}
	return 0
}
