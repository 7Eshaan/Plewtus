// Package mcp exposes Plewtus's search and extraction as Model Context
// Protocol tools. The protocol itself (JSON-RPC framing, version negotiation
// across every MCP revision from 2024-11-05 to 2026-07-28, the stdio and
// Streamable HTTP transports) is the official Go SDK's; this package defines
// the two tools, their output, and how the HTTP endpoint is guarded.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// maxExtractURLs is the most URLs one extract call may fetch.
const maxExtractURLs = 10

// instructions is sent to clients when they connect.
const instructions = "Use `search` to find web pages across DuckDuckGo, Bing, and Yahoo (plus Marginalia, Brave and Qwant on request) with optional page content, and `extract` to read specific URLs."

// crawlInstructions is added when the scrape, crawl and map tools are available.
const crawlInstructions = " Use `scrape` to read one whole page as Markdown (everything on it, not just the passages that match a query), `map` to list a site's URLs, and `crawl` to read a whole site or section (it follows links from a start page)."

// SiteCrawler maps and crawls websites.
type SiteCrawler interface {
	Scrape(ctx context.Context, targetURL string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error)
	Crawl(ctx context.Context, req *model.CrawlRequest, emit func(model.ScrapedPage), discovered func(int)) error
	Map(ctx context.Context, req *model.MapRequest) ([]string, error)
}

// Searcher executes search requests.
type Searcher interface {
	Search(ctx context.Context, req *model.SearchRequest) (*model.SearchResponse, error)
}

// Server holds the Plewtus tools and builds the SDK server that serves them.
// Configure it with the With* methods before the first call to SDK.
type Server struct {
	searcher         Searcher
	extractor        extractor.ContentExtractor
	defaultProviders []string
	providerNames    []string
	defaultLimit     int
	maxLimit         int
	maxExtractURLs   int
	version          string
	logger           *slog.Logger
	// crawler serves the crawl and map tools when set; maxCrawlPages caps
	// one crawl call.
	crawler       SiteCrawler
	maxCrawlPages int

	buildOnce sync.Once
	sdk       *sdk.Server
}

// NewServer creates the Plewtus MCP tools around a searcher and an extractor.
func NewServer(searcher Searcher, ext extractor.ContentExtractor, logger *slog.Logger, defaultProviders ...[]string) *Server {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	providers := []string{"duckduckgo", "bing", "yahoo"}
	if len(defaultProviders) > 0 && len(defaultProviders[0]) > 0 {
		providers = append([]string(nil), defaultProviders[0]...)
	}
	return &Server{
		searcher:         searcher,
		extractor:        ext,
		defaultProviders: providers,
		providerNames:    []string{"duckduckgo", "bing", "yahoo"},
		defaultLimit:     10,
		maxLimit:         model.MaxResultWindow,
		maxExtractURLs:   maxExtractURLs,
		version:          "0.1.0",
		logger:           logger,
	}
}

// WithVersion sets the server version reported to clients.
func (s *Server) WithVersion(version string) *Server {
	if version != "" {
		s.version = version
	}
	return s
}

// WithLimits sets the default and maximum result counts for the search tool.
func (s *Server) WithLimits(defaultLimit, maxLimit int) *Server {
	if maxLimit > 0 {
		s.maxLimit = maxLimit
	}
	if defaultLimit > 0 {
		s.defaultLimit = defaultLimit
	}
	return s
}

// WithMaxExtractURLs lowers how many URLs one extract call may fetch (at
// most maxExtractURLs). The hosted HTTP endpoint uses a smaller cap.
func (s *Server) WithMaxExtractURLs(n int) *Server {
	if n > 0 && n < maxExtractURLs {
		s.maxExtractURLs = n
	}
	return s
}

// WithCrawler adds the scrape, crawl and map tools; one crawl call returns at most
// maxPages pages.
func (s *Server) WithCrawler(c SiteCrawler, maxPages int) *Server {
	s.crawler = c
	s.maxCrawlPages = maxPages
	if s.maxCrawlPages <= 0 {
		s.maxCrawlPages = 10
	}
	return s
}

// WithProviderNames sets the provider names advertised in the search tool schema.
func (s *Server) WithProviderNames(names []string) *Server {
	if len(names) > 0 {
		s.providerNames = append([]string(nil), names...)
	}
	return s
}

// SDK returns the SDK server with both tools registered, building it on the
// first call. One SDK server serves any number of sessions and requests.
func (s *Server) SDK() *sdk.Server {
	s.buildOnce.Do(func() {
		srv := sdk.NewServer(&sdk.Implementation{
			Name:    "plewtus",
			Title:   "Plewtus Metasearch",
			Version: s.version,
		}, &sdk.ServerOptions{
			Instructions: s.instructions(),
			// Tools only: no logging capability, and the tool list never
			// changes while the server runs.
			Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}},
		})
		for _, def := range s.toolDefinitions() {
			srv.AddTool(def.tool, s.guard(def.run))
		}
		s.sdk = srv
	})
	return s.sdk
}

func (s *Server) instructions() string {
	if s.crawler != nil {
		return instructions + crawlInstructions
	}
	return instructions
}

// Serve runs the server over stdio-style streams until the input ends or ctx
// is cancelled.
func (s *Server) Serve(ctx context.Context, in io.ReadCloser, out io.WriteCloser) error {
	err := s.SDK().Run(ctx, &sdk.IOTransport{Reader: in, Writer: out})
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// toolRunner executes one tool call with raw JSON arguments.
type toolRunner func(ctx context.Context, args json.RawMessage) *sdk.CallToolResult

type toolDef struct {
	tool *sdk.Tool
	run  toolRunner
}

// guard adapts a toolRunner to the SDK: it applies the HTTP endpoint's
// admission, time limit and concurrency limit (when the call came over HTTP)
// and turns a panic into a failed tool result instead of a crash.
func (s *Server) guard(run toolRunner) sdk.ToolHandler {
	return func(ctx context.Context, req *sdk.CallToolRequest) (result *sdk.CallToolResult, err error) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("mcp tool call panic recovered", slog.Any("error", rec))
				result = toolError("Error: internal error")
			}
		}()
		if c := callerFrom(ctx); c != nil {
			var release func()
			var refusal *sdk.CallToolResult
			ctx, release, refusal = c.admit(ctx)
			defer release()
			if refusal != nil {
				return refusal, nil
			}
		}
		return run(ctx, req.Params.Arguments), nil
	}
}

func toolError(format string, args ...any) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: fmt.Sprintf(format, args...)}}, IsError: true}
}

func toolText(text string) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}
}

// toolDefinitions returns both tools with their handlers.
func (s *Server) toolDefinitions() []toolDef {
	run := map[string]toolRunner{
		"search":  s.executeSearchTool,
		"extract": s.executeExtractTool,
		"crawl":   s.executeCrawlTool,
		"map":     s.executeMapTool,
		"scrape":  s.executeScrapeTool,
	}
	openWorld := true
	var defs []toolDef
	for _, m := range s.toolSchemas() {
		name := m["name"].(string)
		defs = append(defs, toolDef{
			tool: &sdk.Tool{
				Name:        name,
				Title:       m["title"].(string),
				Description: m["description"].(string),
				InputSchema: m["inputSchema"],
				Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &openWorld},
			},
			run: run[name],
		})
	}
	return defs
}

// toolSchemas describes the tools: name, title, description and input schema.
func (s *Server) toolSchemas() []map[string]any {
	schemas := s.coreToolSchemas()
	if s.crawler != nil {
		schemas = append(schemas, s.crawlToolSchemas()...)
	}
	return schemas
}

func (s *Server) coreToolSchemas() []map[string]any {
	return []map[string]any{
		{
			"name":        "search",
			"title":       "Web search",
			"description": "Search the web across DuckDuckGo, Bing, and Yahoo by default; add \"marginalia\", \"brave\" or \"qwant\" to providers for those engines (Brave usually needs PLEWTUS_BRAVE_API_KEY; Qwant only serves some countries). Results are deduplicated, off-topic results are removed, and the rest are ranked by agreement between engines. Optionally extracts page content from the top results.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"minLength":   1,
						"description": "Search query to execute across engines.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     s.maxLimit,
						"description": fmt.Sprintf("Number of ranked results to return (default %d).", s.defaultLimit),
					},
					"offset": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     model.MaxResultWindow - 1,
						"description": fmt.Sprintf("Pagination offset (default 0); offset + limit must not exceed %d.", model.MaxResultWindow),
					},
					"providers": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string", "enum": s.providerNames},
						"description": fmt.Sprintf("Engines to query (default: %s).", strings.Join(s.defaultProviders, ", ")),
					},
					"freshness": map[string]any{
						"type":        "string",
						"enum":        []string{"day", "week", "month", "year"},
						"description": "Optional recency filter.",
					},
					"include_domains": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Only return results from these domains (subdomains included).",
					},
					"exclude_domains": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "Exclude results from these domains.",
					},
					"country": map[string]any{
						"type":        "string",
						"pattern":     "^[A-Za-z]{2}$",
						"description": "2-letter ISO country code (e.g. 'us', 'gb').",
					},
					"language": map[string]any{
						"type":        "string",
						"pattern":     "^[A-Za-z]{2}$",
						"description": "2-letter ISO language code (e.g. 'en', 'fr').",
					},
					"extract_mode": map[string]any{
						"type":        "string",
						"enum":        []string{"highlights", "markdown", "text", "metadata"},
						"description": "Extract page content from the top results in this format.",
					},
					"max_pages": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"maximum":     10,
						"description": "How many top results to extract when extract_mode is set (default 3).",
					},
					"max_chars_per_page": map[string]any{
						"type":        "integer",
						"minimum":     minMaxChars,
						"maximum":     20000,
						"description": "Character limit per extracted page (default 4000).",
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{"text", "json"},
						"description": "Output format: compact readable text (default) or the full JSON API response.",
					},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "extract",
			"title":       "Read web pages",
			"description": "Fetch one or more web pages or PDFs and return clean Markdown, plain text, query highlights, or metadata. Pages longer than max_chars are cut to the passages most relevant to `query` (or to the start of the page without one). Private and local network addresses are blocked.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"urls": map[string]any{
						"type":        "array",
						"minItems":    1,
						"maxItems":    s.maxExtractURLs,
						"items":       map[string]any{"type": "string"},
						"description": "HTTP/HTTPS URLs to fetch.",
					},
					"mode": map[string]any{
						"type":        "string",
						"enum":        []string{"markdown", "highlights", "text", "metadata"},
						"description": "Content format (default 'markdown').",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional query: picks the most relevant sentences in 'highlights' mode, and the most relevant passages of pages longer than max_chars in the other modes.",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"minimum":     minMaxChars,
						"maximum":     20000,
						"description": "Maximum characters per page (default 4000).",
					},
				},
				"required": []string{"urls"},
			},
		},
	}
}

// searchToolArgs represents arguments for the 'search' tool.
type searchToolArgs struct {
	Query           string   `json:"query"`
	Limit           int      `json:"limit,omitempty"`
	Offset          int      `json:"offset,omitempty"`
	Providers       []string `json:"providers,omitempty"`
	Freshness       string   `json:"freshness,omitempty"`
	IncludeDomains  []string `json:"include_domains,omitempty"`
	ExcludeDomains  []string `json:"exclude_domains,omitempty"`
	Country         string   `json:"country,omitempty"`
	Language        string   `json:"language,omitempty"`
	ExtractMode     string   `json:"extract_mode,omitempty"`
	MaxPages        int      `json:"max_pages,omitempty"`
	MaxCharsPerPage int      `json:"max_chars_per_page,omitempty"`
	Format          string   `json:"format,omitempty"`
}

func (s *Server) executeSearchTool(ctx context.Context, argsRaw json.RawMessage) *sdk.CallToolResult {
	var args searchToolArgs
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &args); err != nil {
			return toolError("Invalid search arguments: %s", err.Error())
		}
	}

	if strings.TrimSpace(args.Query) == "" {
		return toolError("Error: query is required and cannot be empty")
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format != "" && format != "text" && format != "json" {
		return toolError("Error: format must be 'text' or 'json'")
	}

	req := &model.SearchRequest{
		Query:          args.Query,
		Limit:          args.Limit,
		Offset:         args.Offset,
		Providers:      args.Providers,
		Freshness:      args.Freshness,
		IncludeDomains: args.IncludeDomains,
		ExcludeDomains: args.ExcludeDomains,
		Country:        args.Country,
		Language:       args.Language,
	}

	if args.ExtractMode != "" {
		req.Extract = &model.ExtractOptions{
			Enabled:         true,
			Mode:            args.ExtractMode,
			MaxPages:        args.MaxPages,
			MaxCharsPerPage: raiseToMinChars(args.MaxCharsPerPage),
		}
	}

	req.Normalize(s.defaultLimit, s.maxLimit, s.defaultProviders)
	if err := req.Validate(); err != nil {
		return toolError("Validation Error: %s", err.Error())
	}

	resp, err := s.searcher.Search(ctx, req)
	if err != nil {
		if errors.Is(err, model.ErrInvalidRequest) {
			return toolError("Validation Error: %s", err.Error())
		}
		return toolError("Search Error: %s", err.Error())
	}

	if format == "json" {
		data, err := json.Marshal(resp)
		if err != nil {
			return toolError("Error: %s", err.Error())
		}
		return toolText(string(data))
	}
	return toolText(formatSearchResponse(resp))
}

// minMaxChars is the smallest per-page character limit the tool schemas
// advertise; smaller positive values are raised to it.
const minMaxChars = 100

// raiseToMinChars applies minMaxChars to a caller-supplied limit, leaving
// zero (use the default) and negative values for the normal defaulting.
func raiseToMinChars(n int) int {
	if n > 0 && n < minMaxChars {
		return minMaxChars
	}
	return n
}

// extractToolArgs represents arguments for the 'extract' tool.
type extractToolArgs struct {
	URLs     []string `json:"urls"`
	Mode     string   `json:"mode,omitempty"`
	Query    string   `json:"query,omitempty"`
	MaxChars int      `json:"max_chars,omitempty"`
}

type extractOutcome struct {
	url     string
	content *model.ExtractedContent
	err     error
}

func (s *Server) executeExtractTool(ctx context.Context, argsRaw json.RawMessage) *sdk.CallToolResult {
	var args extractToolArgs
	if len(argsRaw) > 0 {
		if err := json.Unmarshal(argsRaw, &args); err != nil {
			return toolError("Invalid extract arguments: %s", err.Error())
		}
	}

	if len(args.URLs) == 0 {
		return toolError("Error: urls array is required and cannot be empty")
	}
	if len(args.URLs) > s.maxExtractURLs {
		return toolError("Error: at most %d URLs can be extracted per call", s.maxExtractURLs)
	}

	mode := strings.ToLower(strings.TrimSpace(args.Mode))
	if mode == "" {
		mode = "markdown"
	}
	if mode != "markdown" && mode != "highlights" && mode != "text" && mode != "metadata" {
		return toolError("Error: mode must be markdown, highlights, text, or metadata")
	}
	maxChars := raiseToMinChars(args.MaxChars)
	if maxChars <= 0 {
		maxChars = 4000
	} else if maxChars > 20000 {
		maxChars = 20000
	}

	opts := &model.ExtractOptions{
		Enabled:         true,
		Mode:            mode,
		MaxPages:        len(args.URLs),
		MaxCharsPerPage: maxChars,
		Query:           strings.TrimSpace(args.Query),
	}

	outcomes := make([]extractOutcome, len(args.URLs))
	var wg sync.WaitGroup
	for i, u := range args.URLs {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			u = strings.TrimSpace(u)
			content, err := s.extractor.Extract(ctx, u, opts)
			outcomes[i] = extractOutcome{url: u, content: content, err: err}
		}(i, u)
	}
	wg.Wait()

	var b strings.Builder
	failures := 0
	for i, o := range outcomes {
		if i > 0 {
			b.WriteString("\n\n---\n\n")
		}
		fmt.Fprintf(&b, "## [%d] %s\n", i+1, o.url)
		if o.err != nil || o.content == nil {
			failures++
			msg := "no content extracted"
			if o.err != nil {
				msg = o.err.Error()
			}
			fmt.Fprintf(&b, "Error: %s\n", msg)
			continue
		}
		writeContent(&b, o.content, "")
	}

	result := toolText(strings.TrimSpace(b.String()))
	result.IsError = failures == len(outcomes)
	return result
}

// formatSearchResponse renders a compact, model-friendly view of a search
// response: one numbered block per result plus a one-line execution summary.
func formatSearchResponse(resp *model.SearchResponse) string {
	var b strings.Builder
	meta := resp.Metadata
	fmt.Fprintf(&b, "Search results for %q: %d result(s) in %d ms", resp.Query, len(resp.Results), meta.TookMs)
	if len(meta.Providers.Successful) > 0 {
		fmt.Fprintf(&b, " · engines: %s", strings.Join(meta.Providers.Successful, ", "))
	}
	if len(meta.Providers.Failed) > 0 {
		var failed []string
		for _, f := range meta.Providers.Failed {
			failed = append(failed, fmt.Sprintf("%s (%s)", f.Engine, truncate(f.Error, 90)))
		}
		fmt.Fprintf(&b, " · unavailable: %s", strings.Join(failed, "; "))
	}
	if meta.Cached {
		b.WriteString(" · cached")
	}
	b.WriteString("\n")

	if len(resp.Results) == 0 {
		b.WriteString("\nNo results found. Try broader terms or remove filters.")
		return b.String()
	}

	for _, r := range resp.Results {
		fmt.Fprintf(&b, "\n%d. %s\n   %s\n", r.Rank, r.Title, r.URL)
		var sources []string
		for _, e := range r.Engines {
			sources = append(sources, fmt.Sprintf("%s#%d", e.Name, e.Position))
		}
		line := "   Found by: " + strings.Join(sources, ", ")
		if r.PublishedDate != "" {
			line += " · Published: " + r.PublishedDate
		}
		b.WriteString(line + "\n")
		if r.Snippet != "" {
			b.WriteString("   " + r.Snippet + "\n")
		}
		if r.Content != nil {
			writeContent(&b, r.Content, "   ")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func writeContent(b *strings.Builder, c *model.ExtractedContent, indent string) {
	var metaParts []string
	if c.Title != "" && indent == "" {
		metaParts = append(metaParts, "Title: "+c.Title)
	}
	if c.Author != "" {
		metaParts = append(metaParts, "Author: "+c.Author)
	}
	if c.PublishedDate != "" && indent == "" { // search results already show their date
		metaParts = append(metaParts, "Published: "+c.PublishedDate)
	}
	if len(metaParts) > 0 {
		b.WriteString(indent + strings.Join(metaParts, " · ") + "\n")
	}
	// Tell the agent when it sees an excerpt, so it can ask for more.
	excerpt := ""
	if c.Truncated && c.TotalChars > 0 {
		excerpt = fmt.Sprintf("; excerpt of a %d-character page, omitted text marked […], raise max_chars for more", c.TotalChars)
	}
	switch {
	case c.Markdown != "":
		b.WriteString(indent + "Content (markdown" + excerpt + "):\n")
		b.WriteString(indentBlock(c.Markdown, indent+"   ") + "\n")
	case len(c.Highlights) > 0:
		b.WriteString(indent + "Highlights:\n")
		for _, h := range c.Highlights {
			b.WriteString(indent + "   - " + h + "\n")
		}
	case c.Text != "":
		label := "Content:"
		if excerpt != "" {
			label = "Content (" + strings.TrimPrefix(excerpt, "; ") + "):"
		}
		b.WriteString(indent + label + "\n")
		b.WriteString(indentBlock(c.Text, indent+"   ") + "\n")
	case c.Description != "":
		b.WriteString(indent + "Description: " + c.Description + "\n")
	}
}

func indentBlock(text, indent string) string {
	if indent == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = indent + l
		}
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
