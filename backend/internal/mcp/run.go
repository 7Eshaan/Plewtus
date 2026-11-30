package mcp

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"plewtus/internal/app"
	"plewtus/internal/config"
)

// HTTPMaxExtractURLs caps one extract call on the HTTP endpoint, which may be
// open to anonymous callers; local stdio clients keep the full limit.
const HTTPMaxExtractURLs = 5

// Run starts the MCP stdio server with production wiring and returns a
// process exit code. Logs go to stderr; stdout carries only JSON-RPC.
func Run(cfg *config.Config) int {
	logger := app.StderrLogger(app.LogLevel(cfg.LogLevel))
	components := app.Build(cfg, logger)

	srv := newConfigured(cfg, components, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("mcp server error", slog.Any("error", err))
		return 1
	}
	return 0
}

// NewForHTTP builds the MCP server behind the Streamable HTTP endpoint from
// the same components as the HTTP search API.
func NewForHTTP(cfg *config.Config, components *app.Components, logger *slog.Logger) *Server {
	return newConfigured(cfg, components, logger).WithMaxExtractURLs(HTTPMaxExtractURLs)
}

func newConfigured(cfg *config.Config, components *app.Components, logger *slog.Logger) *Server {
	return NewServer(components.Orchestrator, components.Extractor, logger, cfg.DefaultProviders).
		WithVersion(cfg.Version).
		WithLimits(cfg.DefaultLimit, cfg.MaxLimit).
		WithProviderNames(components.Orchestrator.ProviderNames())
}
