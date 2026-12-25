package api

import (
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/dtavana/personal-website/internal/content"
	"github.com/dtavana/personal-website/internal/homelab"
	"github.com/dtavana/personal-website/internal/homeassistant"
	authmw "github.com/dtavana/personal-website/internal/middleware"
	"github.com/dtavana/personal-website/internal/pihole"
	"github.com/dtavana/personal-website/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Server wires the Huma API, static Astro assets, and shared dependencies.
type Server struct {
	version       string
	startedAt     time.Time
	portfolio     *content.Portfolio
	homelab       *homelab.Client
	store         store.Store
	pihole        *pihole.Client
	homeAssistant *homeassistant.Client
	logger        *slog.Logger
	staticFS      fs.FS
}

// Config configures a new HTTP server instance.
type Config struct {
	Version          string
	InternalAPIToken string
	Portfolio        *content.Portfolio
	Homelab          *homelab.Client
	Store            store.Store
	Pihole           *pihole.Client
	HomeAssistant    *homeassistant.Client
	Logger           *slog.Logger
	StaticFS         fs.FS
}

// NewPublicRouter builds the public chi router served on PORT (default 8080).
// It exposes the static Astro site, health check, public OpenAPI docs, and
// any future public API endpoints. Portfolio content endpoints are intentionally
// NOT mounted here; they live on NewInternalRouter.
func NewPublicRouter(cfg Config) http.Handler {
	s, r := newBaseServer(cfg)

	humaCfg := huma.DefaultConfig("Personal Website Public API", s.version)
	humaCfg.Info.Description = "Public API for dtavana.dev. Portfolio data routes are internal-only."
	humaCfg.DocsPath = "/api/docs"
	humaCfg.DocsRenderer = huma.DocsRendererScalar
	humaCfg.OpenAPIPath = "/api/openapi"
	humaCfg.SchemasPath = "/api/schemas"

	humaAPI := humachi.New(r, humaCfg)
	s.registerHealthRoutes(humaAPI, "/api/v1")
	// Future public API routes register here under /api/v1/*.

	if s.staticFS != nil {
		r.NotFound(s.serveStatic)
	}

	return r
}

// NewInternalRouter builds the cluster-internal chi router served on INTERNAL_PORT (default 8081).
// Every route requires a matching Bearer token (INTERNAL_API_TOKEN) and fails closed (401) if unset.
// It exposes portfolio data endpoints, health checks, and internal OpenAPI docs.
// It does NOT serve static frontend assets.
func NewInternalRouter(cfg Config) http.Handler {
	s, r := newBaseServer(cfg)
	r.Use(authmw.BearerAuth(cfg.InternalAPIToken))

	humaCfg := huma.DefaultConfig("Personal Website Internal API", s.version)
	humaCfg.Info.Description = "Internal-only API exposing structured portfolio data for dtavana.dev."
	humaCfg.DocsPath = "/internal/api/docs"
	humaCfg.DocsRenderer = huma.DocsRendererScalar
	humaCfg.OpenAPIPath = "/internal/api/openapi"
	humaCfg.SchemasPath = "/internal/api/schemas"
	humaCfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "opaque-token",
			Description:  "Internal API bearer token configured via INTERNAL_API_TOKEN.",
		},
	}
	humaCfg.Security = []map[string][]string{
		{"bearerAuth": {}},
	}

	humaAPI := humachi.New(r, humaCfg)
	s.registerHealthRoutes(humaAPI, "/internal/api/v1")
	s.registerPortfolioRoutes(humaAPI, "/internal/api/v1")
	s.registerHomelabRoutes(humaAPI, "/internal/api/v1")
	s.registerPiholeRoutes(humaAPI, "/internal/api/v1")
	s.registerHomeRoutes(humaAPI, "/internal/api/v1")

	return r
}

func newBaseServer(cfg Config) (*Server, *chi.Mux) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	version := cfg.Version
	if version == "" {
		version = "dev"
	}

	s := &Server{
		version:       version,
		startedAt:     time.Now(),
		portfolio:     cfg.Portfolio,
		homelab:       cfg.Homelab,
		store:         cfg.Store,
		pihole:        cfg.Pihole,
		homeAssistant: cfg.HomeAssistant,
		logger:        logger,
		staticFS:      cfg.StaticFS,
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(slogMiddleware(logger))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))

	return s, r
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
		http.NotFound(w, r)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	clean := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(clean, "/")

	// Try exact file, then directory index.html, then <path>.html.
	candidates := []string{}
	if rel == "" {
		candidates = append(candidates, "index.html")
	} else {
		candidates = append(candidates, rel, path.Join(rel, "index.html"), rel+".html")
	}

	for _, candidate := range candidates {
		info, err := fs.Stat(s.staticFS, candidate)
		if err == nil && !info.IsDir() {
			setCacheHeaders(w, candidate)
			http.ServeFileFS(w, r, s.staticFS, candidate)
			return
		}
	}

	if info, err := fs.Stat(s.staticFS, "404.html"); err == nil && !info.IsDir() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusNotFound)
		if data, readErr := fs.ReadFile(s.staticFS, "404.html"); readErr == nil {
			_, _ = w.Write(data)
			return
		}
	}

	http.NotFound(w, r)
}

func setCacheHeaders(w http.ResponseWriter, filePath string) {
	switch {
	case strings.HasPrefix(filePath, "_astro/"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(filePath, ".html"):
		w.Header().Set("Cache-Control", "no-cache")
	default:
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
}

func slogMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			logger.Info("http_request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", middleware.GetReqID(r.Context()),
			)
		})
	}
}
