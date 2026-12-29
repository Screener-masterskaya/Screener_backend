package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Screener-masterskaya/Screener_backend/internal/agent"
	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/config"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/health"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/metrics"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
)

// readinessTimeout bounds each dependency check in /readyz.
const readinessTimeout = 2 * time.Second

// envProduction is the APP_ENV value of the production deployment.
// Developer tools such as the UI component showcase are disabled there.
const envProduction = "production"

const dictionaryOpenAPIPath = "api/openapi.yaml"

// App wires together configuration, structured logging, and the HTTP server lifecycle.
type App struct {
	cfg    *config.Config
	log    *slog.Logger
	server *http.Server
	health *health.Handler
}

// NewApp configures the HTTP server and checks db in /readyz.
// Nil disables the corresponding metrics, dictionary API, matrix catalog, report or evidence API.
// When the dictionary API is enabled, its write schemas are loaded at startup.
func NewApp(
	cfg *config.Config,
	log *slog.Logger,
	db health.Pinger,
	httpMetrics *metrics.HTTP,
	dictionaryService api.DictionaryService,
	matrixReader catalog.Reader,
	demoStore demosession.Store,
	assessmentStore web.AssessmentStore,
	evidenceStore api.EvidenceStore,
	readCard manager.ReadCard,
) (*App, error) {
	var writeSchemas api.DictionaryWriteSchemas
	if dictionaryService != nil {
		schemas, err := api.LoadDictionaryWriteSchemas(dictionaryOpenAPIPath)
		if err != nil {
			return nil, err
		}
		writeSchemas = schemas
	}

	healthHandler := health.New(log, readinessTimeout, health.Check{Name: "postgres", Pinger: db})

	webOptions := web.Options{
		MatrixReader:    matrixReader,
		AssessmentStore: assessmentStore,
		EvidenceStore:   evidenceStore,
		EvidenceLister:  evidenceStore,
		FactTypes:       dictionaryService,
		UIKit:           cfg.AppEnv != envProduction,
		DemoMode:        cfg.DemoMode,
		DemoStore:       demoStore,
		SecureCookies:   cfg.AppEnv == envProduction,
	}
	if demoStore != nil {
		webOptions.HomeMiddleware = demosession.Middleware(demoStore, log, cfg.AppEnv == envProduction)
		webOptions.ReadCard = readCard
	}
	webHandler, err := web.New(log, webOptions)
	if err != nil {
		return nil, fmt.Errorf("init web UI: %w", err)
	}

	handler := newRouter(log, healthHandler, webHandler, httpMetrics, dictionaryService, matrixReader, writeSchemas, cfg.DictionaryWriteToken, webOptions.ReadCard, webOptions.HomeMiddleware)

	if demoStore != nil && assessmentStore != nil {
		api.RegisterAssessmentRoutes(handler.With(webOptions.HomeMiddleware), assessmentStore, log, demosession.UserID)
	}
	if demoStore != nil && evidenceStore != nil {
		api.RegisterEvidenceRoutes(handler.With(webOptions.HomeMiddleware), evidenceStore, log, demosession.UserID)
	}

	var agentService *agent.Service
	if pool, ok := db.(*pgxpool.Pool); ok && pool != nil {
		agentStore := agent.NewPostgresStore(pool)
		agentService = agent.NewService(agentStore, agentStore, cfg.Agent.UserID)
	}
	api.RegisterAgentRoutes(handler, agentService, api.AgentAuthConfig{
		Token:  cfg.Agent.Token,
		Scopes: cfg.Agent.Scopes,
	}, log)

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
