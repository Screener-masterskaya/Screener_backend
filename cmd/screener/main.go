package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/Screener-masterskaya/Screener_backend/internal/app"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/repository"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
	"github.com/Screener-masterskaya/Screener_backend/internal/logger"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	matrixpostgres "github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog/postgres"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/metrics"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/postgres"
)

func main() {
	os.Exit(run())
}

// run initializes application dependencies, runs the application,
// and ensures resource cleanup before returning the process exit code.
func run() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "load config:", err)
		return 1
	}

	log, err := logger.New(os.Stdout, cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		fmt.Fprintln(os.Stderr, "init logger:", err)
		return 1
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL, cfg.Postgres)
	if err != nil {
		log.Error("failed to initialize PostgreSQL pool", slog.Any("error", err))
		return 1
	}
	defer pool.Close()

	// Prometheus-инструментация на дефолтном реестре: метрики HTTP-запросов,
	// статистика pgxpool, а также коллекторы Go runtime и процесса,
	// которые client_golang регистрирует автоматически.
	httpMetrics := metrics.NewHTTP(nil)
	if err := metrics.RegisterPool(nil, pool); err != nil {
		log.Error("failed to register pgxpool metrics", slog.Any("error", err))
		return 1
	}

	dictionaryService := service.New(repository.New(pool))
	matrixReader := matrixpostgres.New(pool)
	assessmentStore := assessment.NewRepository(pool)
	readCard := manager.NewReader(pool, demosession.UserID, assessmentStore.GetForProfile)
	app, err := app.NewApp(cfg, log, pool, httpMetrics, dictionaryService, matrixReader, demosession.NewPostgresStore(pool), assessmentStore, evidence.NewRepository(pool), readCard)
	if err != nil {
		log.Error("failed to initialize application", slog.Any("error", err))
		return 1
	}

	// Сервер метрик работает на собственном адресе (METRICS_ADDR), отдельном
	// от публичного порта API. Он останавливается graceful вместе с приложением.
	metricsServer := metrics.NewServer(cfg.MetricsAddr, metrics.Handler(nil), log, cfg.ShutdownTimeout)

	metricsErrCh := make(chan error, 1)
	go func() {
		metricsErrCh <- metricsServer.Run(ctx)
	}()

	appErr := app.Run(ctx)

	// Гарантируем остановку сервера метрик, даже если приложение завершилось
	// с ошибкой самостоятельно, и дожидаемся окончания его graceful shutdown.
	cancel()
	metricsErr := <-metricsErrCh

	if appErr != nil {
		log.Error("stopped with error", slog.Any("error", appErr))
		return 1
	}
	if metricsErr != nil {
		log.Error("metrics server stopped with error", slog.Any("error", metricsErr))
		return 1
	}
	return 0
}
