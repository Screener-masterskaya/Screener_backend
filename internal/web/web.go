// Package web serves the server-rendered UI: html/template pages with HTMX and Tailwind.
//
// Every page fills the "content" block of templates/layout.html and builds its markup
// from the shared components in templates/components.html. Templates and static files
// are embedded into the binary, so the UI needs no files next to it at runtime.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
	"github.com/Screener-masterskaya/Screener_backend/internal/evidence"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

//go:embed templates static
var assets embed.FS

// contentSecurityPolicy allows only same-origin resources and no inline scripts or styles.
// HTMX and the CSS are served from /static, so nothing else is needed.
const contentSecurityPolicy = "default-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; object-src 'none'"

// demoDelay keeps the loading indicator of the ui-kit demo visible long enough to see it.
const demoDelay = 600 * time.Millisecond

// navItem is an entry of the main navigation. Key matches the page name.
type navItem struct {
	Key   string
	Label string
	Href  string
}

var (
	homeNav         = navItem{Key: "home", Label: "Главная", Href: "/"}
	matricesNav     = navItem{Key: "matrices", Label: "Библиотека матриц", Href: "/matrices"}
	evidenceNav     = navItem{Key: "evidence", Label: "Очередь", Href: "/evidence?status=suggested"}
	achievementsNav = navItem{Key: "achievements", Label: "Мои достижения", Href: "/evidence?status=accepted"}
	uiKitNav        = navItem{Key: "ui-kit", Label: "Компоненты", Href: "/ui-kit"}
)

// EvidenceLister lists the owner's evidence facts for attaching them to draft assessments.
type EvidenceLister interface {
	List(ctx context.Context, userID uuid.UUID, f evidence.Filter) (evidence.Page, error)
}

// Options configures the UI.
type Options struct {
	// UIKit enables the /ui-kit component showcase and its menu entry.
	// It is a developer tool and stays off in production.
	UIKit bool
	// MatrixReader enables the matrix library when provided.
	MatrixReader catalog.Reader
	ReadCard     manager.ReadCard
	// HomeMiddleware establishes an owner for reports and for the non-demo home page.
	HomeMiddleware  func(http.Handler) http.Handler
	AssessmentStore AssessmentStore
	EvidenceStore   EvidenceStore
	EvidenceLister  EvidenceLister
	FactTypes       FactTypeLister
	DemoMode        bool
	DemoStore       demosession.Store
	SecureCookies   bool
}

// navLink is a navigation entry prepared for the layout.
type navLink struct {
	Label  string
	Href   string
	Active bool
}

// page is the data every page template receives.
type page struct {
	Title     string
	Nav       []navLink
	Data      any
	DemoUsers []demoUserOption
	ReadOnly  bool
}

// Handler renders the UI pages and serves static files.
type Handler struct {
	log              *slog.Logger
	pages            map[string]*template.Template
	static           http.Handler
	uiKit            bool
	nav              []navItem
	reportStore      AssessmentStore
	evidenceLister   EvidenceLister
	reportMiddleware func(http.Handler) http.Handler
	evidenceStore    EvidenceStore
	factTypes        FactTypeLister
	matrixReader     catalog.Reader
	readCard         manager.ReadCard
	demoMode         bool
	demoStore        demosession.Store
	secureCookies    bool
}

// New parses all templates once. A broken template fails here, at startup,
// instead of on the first request that uses it.
func New(log *slog.Logger, opts Options) (*Handler, error) {
	base, err := template.New("").Funcs(template.FuncMap{
		"dict":             dict,
		"scoreIs":          scoreIs,
		"teamCardURL":      teamCardURL,
		"availableForItem": availableForItem,
	}).ParseFS(assets, "templates/layout.html", "templates/components.html", "templates/team.html", "templates/evidence.html")
	if err != nil {
		return nil, fmt.Errorf("parse layout: %w", err)
	}

	files, err := fs.Glob(assets, "templates/pages/*.html")
	if err != nil {
		return nil, fmt.Errorf("list pages: %w", err)
	}

	// Each page gets its own copy of the layout: every page defines "content",
	// and one shared template set would keep only the last definition.
	pages := make(map[string]*template.Template, len(files))
	for _, file := range files {
		t, err := base.Clone()
		if err != nil {
			return nil, fmt.Errorf("clone layout for %s: %w", file, err)
		}
		if _, err := t.ParseFS(assets, file); err != nil {
			return nil, fmt.Errorf("parse page %s: %w", file, err)
		}
		pages[strings.TrimSuffix(path.Base(file), ".html")] = t
	}

	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("static files: %w", err)
	}

	nav := []navItem{homeNav}
	if opts.MatrixReader != nil {
		nav = append(nav, matricesNav)
	}
	if opts.EvidenceStore != nil && opts.HomeMiddleware != nil {
		nav = append(nav, evidenceNav, achievementsNav)
	}
	if opts.UIKit {
		nav = append(nav, uiKitNav)
	}

	handler := &Handler{
		log:              log,
		pages:            pages,
		matrixReader:     opts.MatrixReader,
		readCard:         opts.ReadCard,
		reportStore:      opts.AssessmentStore,
		evidenceLister:   opts.EvidenceLister,
		reportMiddleware: opts.HomeMiddleware,
		evidenceStore:    opts.EvidenceStore,
		factTypes:        opts.FactTypes,
		static:           http.StripPrefix("/static/", noDirListing(http.FileServerFS(staticFS))),
		uiKit:            opts.UIKit,
		nav:              nav,
		demoMode:         opts.DemoMode,
		demoStore:        opts.DemoStore,
		secureCookies:    opts.SecureCookies,
	}
	return handler, nil
}

// Routes registers the UI pages and static files on r.
func (h *Handler) Routes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(securityHeaders)
		// In demo mode, public pages read the selected role without creating an owner.
		public, home := r, r
		if h.demoEnabled() {
			public = r.With(demosession.OptionalMiddleware(h.demoStore, h.log))
			home = public
			r.With(http.NewCrossOriginProtection().Handler).Post("/demo/switch/{user_id}", h.demoSwitch)
		} else if h.reportMiddleware != nil {
			home = r.With(h.reportMiddleware)
		}
		home.Get("/", h.home)
		if h.reportStore != nil && h.reportMiddleware != nil {
			r.With(h.reportMiddleware).Get("/manager/team", h.team)
		}
		if h.readCard != nil {
			cardRouter := r
			if h.reportMiddleware != nil {
				cardRouter = r.With(h.reportMiddleware)
			}
			cardRouter.Get("/manager/team/{user_id}", h.teamMember)
		}
		if h.matrixReader != nil {
			public.Get(matricesNav.Href, h.matrices)
			if h.reportStore != nil && h.reportMiddleware != nil {
				h.reportRoutes(r.With(http.NewCrossOriginProtection().Handler, h.reportMiddleware))
			}
		}
		if h.uiKit {
			public.Get("/ui-kit", h.uiKitPage)
			r.Get("/ui-kit/demo", h.uiKitDemo)
		}
		if h.evidenceStore != nil && h.reportMiddleware != nil {
			h.evidenceRoutes(r.With(http.NewCrossOriginProtection().Handler, h.reportMiddleware))
		}
	})
	r.Handle("/static/*", h.static)
	// Browsers probe this URL even when the layout does not declare an icon.
	r.Get("/favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) uiKitPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, http.StatusOK, "ui-kit", "Компоненты", nil)
}

// uiKitDemo returns an HTML fragment for the HTMX example on the ui-kit page.
func (h *Handler) uiKitDemo(w http.ResponseWriter, r *http.Request) {
	select {
	case <-time.After(demoDelay):
	case <-r.Context().Done():
		return
	}

	h.renderFragment(w, r, "ui-kit", "demo-result", time.Now().Format("15:04:05"))
}

// render executes a full page into a buffer first, so a template error
// never sends half a page with a 200 status.
func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, name, title string, data any) {
	t, ok := h.pages[name]
	if !ok {
		h.serverError(w, r, fmt.Errorf("page %q not found", name))
		return
	}

	var buf bytes.Buffer
	err := t.ExecuteTemplate(&buf, "layout", page{
		Title:     title,
		Nav:       h.navFor(name),
		Data:      data,
		DemoUsers: h.demoUsersFor(r),
		ReadOnly:  demosession.IsReadOnly(r.Context()),
	})
	if err != nil {
		h.serverError(w, r, fmt.Errorf("render page %q: %w", name, err))
		return
	}

	writeHTML(w, status, &buf)
}

// renderFragment executes a single named template of a page, for HTMX responses.
func (h *Handler) renderFragment(w http.ResponseWriter, r *http.Request, name, fragment string, data any) {
	h.renderFragmentStatus(w, r, http.StatusOK, name, fragment, data)
}

func (h *Handler) renderFragmentStatus(w http.ResponseWriter, r *http.Request, status int, name, fragment string, data any) {
	t, ok := h.pages[name]
	if !ok {
		h.serverError(w, r, fmt.Errorf("page %q not found", name))
		return
	}

	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, fragment, data); err != nil {
		h.serverError(w, r, fmt.Errorf("render fragment %q of %q: %w", fragment, name, err))
		return
	}

	writeHTML(w, status, &buf)
}

// serverError logs err and shows the error page. If even the error page fails,
// it falls back to plain text, so the client always gets a 500.
func (h *Handler) serverError(w http.ResponseWriter, r *http.Request, err error) {
	requestID := httpmw.RequestIDFromContext(r.Context())
	h.log.Error("render UI page", slog.String("path", r.URL.Path), slog.String("request_id", requestID), slog.Any("error", err))

	data := map[string]any{
		"Title":     "Что-то пошло не так",
		"Text":      "Мы уже знаем об ошибке. Попробуйте обновить страницу чуть позже.",
		"RequestID": requestID,
	}

	var buf bytes.Buffer
	if t, ok := h.pages["error"]; ok {
		if err := t.ExecuteTemplate(&buf, "layout", page{
			Title:     "Ошибка",
			Nav:       h.navFor(""),
			Data:      data,
			DemoUsers: h.demoUsersFor(r),
			ReadOnly:  demosession.IsReadOnly(r.Context()),
		}); err == nil {
			writeHTML(w, http.StatusInternalServerError, &buf)
			return
		}
	}

	http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
}

func writeHTML(w http.ResponseWriter, status int, body *bytes.Buffer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}

// navFor marks the navigation entry of the current page as active.
func (h *Handler) navFor(current string) []navLink {
	links := make([]navLink, len(h.nav))
	for i, item := range h.nav {
		links[i] = navLink{Label: item.Label, Href: item.Href, Active: item.Key == current}
	}
	return links
}

// dict builds a map from key-value pairs so templates can pass several parameters
// to a component: {{template "badge" dict "Text" "draft" "Tone" "neutral"}}.
func dict(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, errors.New("dict: odd number of arguments")
	}

	m := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("dict: key %v is not a string", pairs[i])
		}
		m[key] = pairs[i+1]
	}
	return m, nil
}

// securityHeaders sets headers for HTML pages.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// noDirListing answers 404 for directory paths instead of listing embedded files.
func noDirListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
