// Command plewtus runs the Plewtus HTTP search API (`plewtus` or
// `plewtus serve`), the MCP stdio server (`plewtus mcp`), or prints its
// version (`plewtus version`).
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"plewtus/internal/app"
	"plewtus/internal/config"
	"plewtus/internal/crawler"
	"plewtus/internal/mcp"
	"plewtus/internal/server"
)

const usage = `Usage: plewtus [command]

Commands:
  serve     Run the HTTP search API (the default)
  mcp       Run the MCP server over stdio, for MCP clients
  version   Print the version and exit
  help      Show this help

Configuration comes from PLEWTUS_* environment variables (and a .env file in
the working directory, if present). See
https://github.com/7Eshaan/Plewtus/blob/main/backend/docs/CONFIGURATION.md
`

func main() {
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	switch command {
	case "serve":
	case "mcp":
		os.Exit(mcp.Run(config.Load()))
	case "version", "--version", "-v":
		printVersion(os.Stdout)
		return
	case "help", "--help", "-h":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "plewtus: unknown command %q\n\n%s", command, usage)
		os.Exit(2)
	}
	serve(config.Load())
}

// printVersion writes "plewtus <version>" and, when known, the commit and
// platform; release builds set the version from the git tag (see
// .goreleaser.yaml).
func printVersion(w io.Writer) {
	line := "plewtus " + config.Version
	if c := config.Commit(); c != "" {
		line += " (" + c + ")"
	}
	fmt.Fprintf(w, "%s %s/%s %s\n", line, runtime.GOOS, runtime.GOARCH, runtime.Version())
}

func serve(cfg *config.Config) {
	opts := &slog.HandlerOptions{Level: app.LogLevel(cfg.LogLevel)}
	var handler slog.Handler = slog.NewTextHandler(os.Stdout, opts)
	if cfg.Env == "production" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)

	components := app.Build(cfg, logger)
	srv := server.New(cfg, logger, components.Orchestrator)
	if cfg.CrawlEnabled {
		srv.WithCrawler(components.Crawler, crawler.NewJobs(components.Crawler, crawler.JobOptions{
			MaxRunning: cfg.CrawlMaxJobs,
			Timeout:    cfg.CrawlTimeout,
			TTL:        cfg.CrawlJobTTL,
			Logger:     logger,
		}))
	}
	if cfg.MCPHTTPEnabled {
		srv.WithMCP(mcp.NewForHTTP(cfg, components, logger))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Start() }()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("server fatal error", slog.Any("error", err))
			os.Exit(1)
		}
		return
	case <-ctx.Done():
	}
	logger.Info("shutting down gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("server shutdown failed", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("server exited cleanly")
}
