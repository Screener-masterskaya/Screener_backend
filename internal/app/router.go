package app

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/Screener-masterskaya/Screener_backend/internal/api"
	"github.com/Screener-masterskaya/Screener_backend/internal/health"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
	"github.com/Screener-masterskaya/Screener_backend/internal/platform/metrics"
	"github.com/Screener-masterskaya/Screener_backend/internal/web"
)

// Probe paths. Health routes must be registered with these constants so that
// the access log filter and the routes cannot drift apart.
const (
	healthzPath = "/healthz"
	readyzPath  = "/readyz"
)

// newRouter собирает корневой HTTP-обработчик с базовыми middleware,
// страницами UI и версионированными маршрутами API.
// httpMetrics инструментирует все запросы; передайте nil, чтобы отключить
// инструментацию.
// dictionaryService обслуживает /api/v1/skills, /api/v1/skill-categories и
// /api/v1/fact-types; nil отключает эти маршруты.
// matrixReader enables the JSON matrix catalog when provided.
//
// Эндпоинт метрик намеренно НЕ смонтирован здесь: он обслуживается на
// отдельном адресе (METRICS_ADDR), чтобы не быть доступным на публичном
// порту API.
func newRouter(
	log *slog.Logger,
	healthHandler *health.Handler,
	webHandler *web.Handler,
	httpMetrics *metrics.HTTP,
	dictionaryService api.DictionaryService,
	matrixReader catalog.Reader,
	writeSchemas api.DictionaryWriteSchemas,
	dictionaryWriteToken string,
	readCard manager.ReadCard,
	cardSession func(http.Handler) http.Handler,
) chi.Router {
	router := chi.NewRouter()

	// Order matters: the access log needs the request ID, and both the access log
	// and the metrics must wrap Recovery to see the 500 it writes after a panic.
	// Probes are not access-logged: they run every few seconds and would be noise.
	router.Use(httpmw.RequestID, httpmw.AccessLog(log, healthzPath, readyzPath))
	if httpMetrics != nil {
		router.Use(httpMetrics.Middleware)
	}
	router.Use(httpmw.Recovery(log))

	router.Get(healthzPath, healthHandler.Liveness)
	router.Get(readyzPath, healthHandler.Readiness)

	webHandler.Routes(router)

	router.Route("/api/v1", func(r chi.Router) {
		r.Get("/", okHandler)
	})

	if dictionaryService != nil || matrixReader != nil || readCard != nil {
		h := api.New(dictionaryService, matrixReader, log)
		h.ReadCard, h.CardSession = readCard, cardSession
		h.Register(router, writeSchemas, dictionaryWriteToken)
	}
	return router
}

// okHandler отвечает JSON-полезной нагрузкой health/status для smoke-проверок.
func okHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
