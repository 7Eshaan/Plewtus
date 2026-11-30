package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"plewtus/internal/crawler"
	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// Crawl tool bounds. A tool call returns one response, so a crawl runs to
// completion inside the call: few pages, short pages, and a time limit.
const (
	defaultToolCrawlPages = 5
	defaultToolCrawlChars = 3000
	maxToolCrawlChars     = 20000
	toolCrawlTimeout      = 90 * time.Second
	maxToolMapLimit       = 1000

	defaultToolScrapeChars = 20000
	maxToolScrapeChars     = 100000
)

func (s *Server) crawlToolSchemas() []map[string]any {
	return []map[string]any{
		{
			"name":        "scrape",
			"title":       "Read a whole page",
			"description": "Fetch one web page or PDF and return all of its content as Markdown with its title and metadata: everything a reader sees except the site's header, navigation, footer, cookie banners and overlays. Unlike `extract`, nothing is cut to the passages matching a query. Pages longer than max_chars are cut at the end (the output says so). Pages drawn by JavaScript come back nearly empty with a note.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Page to read (https:// is assumed).",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"minimum":     minMaxChars,
						"maximum":     maxToolScrapeChars,
						"description": fmt.Sprintf("Character limit (default %d).", defaultToolScrapeChars),
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{"text", "json"},
						"description": "Output format: the Markdown with a short header (default) or the full JSON (markdown plus metadata), as POST /scrape returns it.",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			"name":        "crawl",
			"title":       "Crawl a website",
			"description": "Read a website or one section of it: starts at `url`, follows links breadth first, and returns each page's Markdown and metadata. By default it stays under the start URL's path (pass entire_site to leave it) and obeys robots.txt. Pages are cut to max_chars_per_page. To pick pages yourself, use `map` and then `extract`.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Page to start from (https:// is assumed).",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     s.maxCrawlPages,
						"description": fmt.Sprintf("Most pages to return (default %d).", min(defaultToolCrawlPages, s.maxCrawlPages)),
					},
					"max_depth": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     model.MaxCrawlDepth,
						"description": fmt.Sprintf("How many links away from the start page to go (default %d).", model.DefaultCrawlMaxDepth),
					},
					"include_paths": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Regular expressions; only URL paths matching one are followed (e.g. \"^/docs/\").",
					},
					"exclude_paths": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Regular expressions; URL paths matching one are skipped (e.g. \"/changelog/\").",
					},
					"entire_site": map[string]any{
						"type":        "boolean",
						"description": "Follow links anywhere on the site, not only under the start URL's path.",
					},
					"max_chars_per_page": map[string]any{
						"type":        "integer",
						"minimum":     minMaxChars,
						"maximum":     maxToolCrawlChars,
						"description": fmt.Sprintf("Character limit per page (default %d).", defaultToolCrawlChars),
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{"text", "json"},
						"description": "Output format: readable text (default) or a JSON array of pages with full metadata.",
					},
				},
				"required": []string{"url"},
			},
		},
		{
			"name":        "map",
			"title":       "List a website's pages",
			"description": "List the URLs of a website from its sitemap and the links on its start page, without reading them. Use `search` to keep only URLs containing given words; then read the ones you need with `extract`.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url": map[string]any{
						"type":        "string",
						"description": "Site or page to map (https:// is assumed).",
					},
					"search": map[string]any{
						"type":        "string",
						"description": "Optional words; only URLs containing one are listed, best matches first.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     maxToolMapLimit,
						"description": fmt.Sprintf("Most URLs to return (default %d).", model.DefaultMapLimit),
					},
					"allow_subdomains": map[string]any{
						"type":        "boolean",
						"description": "Also list pages on subdomains of the site.",
					},
				},
				"required": []string{"url"},
			},
		},
	}
}

type crawlToolArgs struct {
	URL             string   `json:"url"`
	Limit           int      `json:"limit,omitempty"`
	MaxDepth        int      `json:"max_depth,omitempty"`
	IncludePaths    []string `json:"include_paths,omitempty"`
	ExcludePaths    []string `json:"exclude_paths,omitempty"`
	EntireSite      bool     `json:"entire_site,omitempty"`
	MaxCharsPerPage int      `json:"max_chars_per_page,omitempty"`
	Format          string   `json:"format,omitempty"`
}

func (s *Server) executeCrawlTool(ctx context.Context, argsRaw json.RawMessage) *sdk.CallToolResult {
	var args crawlToolArgs
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &args); err != nil {
			return toolError("Invalid crawl arguments: %s", err.Error())
		}
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format != "" && format != "text" && format != "json" {
		return toolError("Error: format must be 'text' or 'json'")
	}
	if args.Limit <= 0 {
		args.Limit = min(defaultToolCrawlPages, s.maxCrawlPages)
	}
	maxChars := raiseToMinChars(args.MaxCharsPerPage)
	if maxChars <= 0 {
		maxChars = defaultToolCrawlChars
	} else if maxChars > maxToolCrawlChars {
		maxChars = maxToolCrawlChars
	}
	req := &model.CrawlRequest{
		URL:             args.URL,
		Limit:           args.Limit,
		MaxDepth:        args.MaxDepth,
		IncludePaths:    args.IncludePaths,
		ExcludePaths:    args.ExcludePaths,
		EntireSite:      args.EntireSite,
		MaxCharsPerPage: maxChars,
	}
	req.Normalize(s.maxCrawlPages)
	if err := req.Validate(); err != nil {
		return toolError("Validation Error: %s", err.Error())
	}

	ctx, cancel := context.WithTimeout(ctx, toolCrawlTimeout)
	defer cancel()
	var mu sync.Mutex
	var pages []model.ScrapedPage
	found := 0
	err := s.crawler.Crawl(ctx, req, func(p model.ScrapedPage) {
		mu.Lock()
		pages = append(pages, p)
		mu.Unlock()
	}, func(n int) {
		mu.Lock()
		found = n
		mu.Unlock()
	})
	mu.Lock()
	defer mu.Unlock()
	stopped := errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
	if err != nil && !stopped {
		return toolError("Crawl Error: %s", err.Error())
	}
	if len(pages) == 0 {
		if stopped {
			return toolError("Crawl Error: no page finished before the time limit")
		}
		return toolError("Crawl Error: no pages found at %s", req.URL)
	}

	if format == "json" {
		data, err := json.Marshal(pages)
		if err != nil {
			return toolError("Error: %s", err.Error())
		}
		return toolText(string(data))
	}

	failed := 0
	for _, p := range pages {
		if p.Error != "" {
			failed++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Crawled %d page(s) from %s · %d URL(s) found in scope", len(pages), req.URL, found)
	if failed > 0 {
		fmt.Fprintf(&b, " · %d failed", failed)
	}
	if stopped {
		b.WriteString(" · stopped at the time limit")
	}
	b.WriteString("\n")
	for i, p := range pages {
		b.WriteString("\n---\n\n")
		m := p.Metadata
		u := m.URL
		if u == "" {
			u = m.SourceURL
		}
		fmt.Fprintf(&b, "## [%d] %s (depth %d)\n", i+1, u, m.Depth)
		if p.Error != "" {
			fmt.Fprintf(&b, "Error: %s\n", p.Error)
			continue
		}
		if m.Title != "" {
			fmt.Fprintf(&b, "Title: %s\n", m.Title)
		}
		if m.Description != "" {
			fmt.Fprintf(&b, "Description: %s\n", m.Description)
		}
		if p.Warning != "" {
			fmt.Fprintf(&b, "Note: %s\n", p.Warning)
		}
		if p.Truncated {
			fmt.Fprintf(&b, "Note: cut to %d of %d characters\n", maxChars, m.TotalChars)
		}
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(p.Markdown))
		b.WriteString("\n")
	}
	result := toolText(strings.TrimSpace(b.String()))
	result.IsError = failed == len(pages)
	return result
}

type mapToolArgs struct {
	URL             string `json:"url"`
	Search          string `json:"search,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	AllowSubdomains bool   `json:"allow_subdomains,omitempty"`
}

func (s *Server) executeMapTool(ctx context.Context, argsRaw json.RawMessage) *sdk.CallToolResult {
	var args mapToolArgs
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &args); err != nil {
			return toolError("Invalid map arguments: %s", err.Error())
		}
	}
	if args.Limit > maxToolMapLimit {
		args.Limit = maxToolMapLimit
	}
	req := &model.MapRequest{URL: args.URL, Search: args.Search, Limit: args.Limit, AllowSubdomains: args.AllowSubdomains}
	req.Normalize()
	if err := req.Validate(); err != nil {
		return toolError("Validation Error: %s", err.Error())
	}
	links, err := s.crawler.Map(ctx, req)
	if err != nil {
		return toolError("Map Error: %s", err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d URL(s) on %s", len(links), req.URL)
	if req.Search != "" {
		fmt.Fprintf(&b, " matching %q", req.Search)
	}
	b.WriteString(":\n")
	for _, l := range links {
		b.WriteString(l)
		b.WriteString("\n")
	}
	return toolText(strings.TrimSpace(b.String()))
}

type scrapeToolArgs struct {
	URL      string `json:"url"`
	MaxChars int    `json:"max_chars,omitempty"`
	Format   string `json:"format,omitempty"`
}

func (s *Server) executeScrapeTool(ctx context.Context, argsRaw json.RawMessage) *sdk.CallToolResult {
	var args scrapeToolArgs
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &args); err != nil {
			return toolError("Invalid scrape arguments: %s", err.Error())
		}
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format != "" && format != "text" && format != "json" {
		return toolError("Error: format must be 'text' or 'json'")
	}
	if strings.TrimSpace(args.URL) == "" {
		return toolError("Validation Error: url is required")
	}
	start, err := crawler.StartURL(args.URL)
	if err != nil {
		return toolError("Validation Error: %s", err.Error())
	}
	maxChars := raiseToMinChars(args.MaxChars)
	if maxChars <= 0 {
		maxChars = defaultToolScrapeChars
	} else if maxChars > maxToolScrapeChars {
		maxChars = maxToolScrapeChars
	}

	page, err := s.crawler.Scrape(ctx, start.String(), extractor.ScrapeOptions{Markdown: true, MaxChars: maxChars})
	if err != nil {
		return toolError("Error: could not read %s: %s", start, extractor.DescribeError(err))
	}
	page.Links = nil
	if format == "json" {
		data, err := json.Marshal(page)
		if err != nil {
			return toolError("Error: %s", err.Error())
		}
		return toolText(string(data))
	}

	var b strings.Builder
	m := page.Metadata
	u := m.URL
	if u == "" {
		u = m.SourceURL
	}
	fmt.Fprintf(&b, "# %s\n", u)
	if m.Title != "" {
		fmt.Fprintf(&b, "Title: %s\n", m.Title)
	}
	if m.Description != "" {
		fmt.Fprintf(&b, "Description: %s\n", m.Description)
	}
	if page.Warning != "" {
		fmt.Fprintf(&b, "Note: %s\n", page.Warning)
	}
	if page.Truncated {
		fmt.Fprintf(&b, "Note: cut to %d characters; raise max_chars for more\n", maxChars)
	}
	b.WriteString("\n---\n\n")
	b.WriteString(page.Markdown)
	return toolText(strings.TrimSpace(b.String()))
}
