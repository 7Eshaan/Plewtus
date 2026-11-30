package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"plewtus/internal/config"
	"plewtus/internal/crawler"
	"plewtus/internal/model"
	"plewtus/internal/usage"
)

// Searcher defines the interface for orchestrating search requests.
type Searcher interface {
	Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResponse, error)
}

// Server coordinates HTTP routing, middleware, and lifecycle.
type Server struct {
	cfg       *config.Config
	logger    *slog.Logger
	searcher  Searcher
	usageMgr  *usage.Manager
	startTime time.Time
	mux       *http.ServeMux
	server    *http.Server
	// mcpEnabled is set when WithMCP has registered /mcp.
	mcpEnabled bool
	// crawler and crawlJobs are set when WithCrawler has registered the
	// crawl and map endpoints.
	crawler   *crawler.Crawler
	crawlJobs *crawler.Jobs
}

// New creates and configures a new Server instance.
func New(cfg *config.Config, logger *slog.Logger, searcher Searcher) *Server {
	tiers := map[string]usage.Tier{
		"free": {
			Name:            "free",
			RateLimitPerMin: cfg.FreeTierRateLimit,
			DailyQuota:      cfg.FreeTierDailyQuota,
		},
		"pro": {
			Name:            "pro",
			RateLimitPerMin: cfg.ProTierRateLimit,
			DailyQuota:      cfg.ProTierDailyQuota,
		},
	}
	usageMgr := usage.NewManager(usage.Options{
		AuthRequired:   cfg.AuthRequired,
		Tiers:          tiers,
		APIKeys:        cfg.APIKeys,
		TrustedProxies: cfg.TrustedProxies,
	})

	s := &Server{
		cfg:       cfg,
		logger:    logger,
		searcher:  searcher,
		usageMgr:  usageMgr,
		startTime: time.Now(),
		mux:       http.NewServeMux(),
	}

	s.setupRoutes()
	return s
}

// WithUsageManager allows overriding or configuring the usage manager.
func (s *Server) WithUsageManager(um *usage.Manager) *Server {
	s.usageMgr = um
	return s
}

// setupRoutes registers all HTTP endpoints.
func (s *Server) setupRoutes() {
	s.mux.HandleFunc("GET /health", s.handleHealth())
	s.mux.HandleFunc("GET /healthz", s.handleHealth())
	s.mux.HandleFunc("POST /search", s.handleSearch())
}

// Handler returns the HTTP handler wrapped with core middleware.
func (s *Server) Handler() http.Handler {
	handler := http.Handler(s.mux)
	handler = JSONErrorMiddleware(handler)
	handler = CORSMiddleware(handler)
	handler = LoggingMiddleware(s.logger, handler)
	handler = RecoveryMiddleware(s.logger, handler)
	return handler
}

// Start begins listening and serving HTTP requests.
func (s *Server) Start() error {
	s.server = &http.Server{
		Addr:         s.cfg.Addr(),
		Handler:      s.Handler(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: writeTimeout(s.cfg),
		IdleTimeout:  60 * time.Second,
	}

	s.logger.Info("plewtus server starting",
		slog.String("addr", s.cfg.Addr()),
		slog.String("env", s.cfg.Env),
		slog.String("version", s.cfg.Version),
		slog.String("commit", s.cfg.Commit),
		slog.Bool("cache_enabled", s.cfg.CacheEnabled),
		slog.Bool("auth_required", s.cfg.AuthRequired),
		slog.Int("free_rate_limit", s.cfg.FreeTierRateLimit),
		slog.Int("free_daily_quota", s.cfg.FreeTierDailyQuota),
		slog.Bool("mcp_http", s.mcpEnabled),
		slog.Bool("mcp_auth_required", s.mcpEnabled && s.cfg.MCPAuthRequired),
		slog.Bool("crawl", s.crawlJobs != nil),
	)

	err := s.server.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server error: %w", err)
	}
	return nil
}

// minWriteTimeout is the write timeout used with the default time budgets.
const minWriteTimeout = 30 * time.Second

// writeTimeout gives a response at least the longest a search may take (the
// provider stage, the extraction stage, and the orchestrator's one-second
// allowance) plus a margin for reading the request and writing the body, so
// raising the configured timeouts can never cut a finished response off.
func writeTimeout(cfg *config.Config) time.Duration {
	d := cfg.DefaultTimeout + cfg.ExtractTimeout + time.Second + 10*time.Second
	if d < minWriteTimeout {
		return minWriteTimeout
	}
	return d
}

// Shutdown gracefully stops the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down server")
	if s.crawlJobs != nil {
		s.crawlJobs.Close()
	}
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}
