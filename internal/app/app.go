package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/health"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/metrics"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
)

// readinessTimeout bounds each dependency check in /readyz.
const readinessTimeout = 2 * time.Second

// envProduction is the APP_ENV value of the production deployment.
// Developer tools such as the UI component showcase are disabled there.
const envProduction = "production"

// App wires together configuration, structured logging, and the HTTP server lifecycle.
type App struct {
	cfg    *config.Config
	log    *slog.Logger
	server *http.Server
	health *health.Handler
}

// NewApp инициализирует экземпляр App и настраивает HTTP-сервер с таймаутами из cfg.
// db проверяется в /readyz. httpMetrics инструментирует все запросы API;
// передайте nil, чтобы отключить инструментацию.
// dictionaryService обслуживает публичные эндпоинты словарей; nil отключает их.
// Ошибка возвращается, если не разбираются шаблоны UI.
func NewApp(
	cfg *config.Config,
	log *slog.Logger,
	db health.Pinger,
	httpMetrics *metrics.HTTP,
	dictionaryService api.DictionaryService,
) (*App, error) {
	healthHandler := health.New(log, readinessTimeout, health.Check{Name: "postgres", Pinger: db})

	webHandler, err := web.New(log, web.Options{UIKit: cfg.AppEnv != envProduction})
	if err != nil {
		return nil, fmt.Errorf("init web UI: %w", err)
	}

	handler := newRouter(log, healthHandler, webHandler, httpMetrics, dictionaryService)

	srv := &http.Server{
		Addr:         cfg.Address,
		Handler:      handler,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
		// Errors reported by net/http itself use the same log format.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelError),
	}

	return &App{
		cfg:    cfg,
		log:    log,
		server: srv,
		health: healthHandler,
	}, nil
}

// Run starts the HTTP server and blocks until a fatal server error occurs or ctx is canceled.
// When ctx is canceled, it attempts a graceful shutdown within cfg.ShutdownTimeout.
func (a *App) Run(ctx context.Context) error {
	errCh := make(chan error, 1)

	go func() {
		a.log.Info("server starting", slog.String("addr", a.cfg.Address))
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen and serve: %w", err)
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		a.log.Info("shutdown signal received, stopping server")
		a.health.SetShuttingDown()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTimeout)
		defer cancel()

		if err := a.server.Shutdown(shutdownCtx); err != nil {
			_ = a.server.Close()
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}

		if err := <-errCh; err != nil {
			return err
		}

		a.log.Info("server stopped cleanly")
		return nil
	}
}
