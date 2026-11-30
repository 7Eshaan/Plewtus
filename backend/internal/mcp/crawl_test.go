package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

type fakeCrawler struct {
	lastCrawl  *model.CrawlRequest
	lastMap    *model.MapRequest
	lastScrape *extractor.ScrapeOptions
	err        error
}

func (f *fakeCrawler) Crawl(ctx context.Context, req *model.CrawlRequest, emit func(model.ScrapedPage), discovered func(int)) error {
	f.lastCrawl = req
	if f.err != nil {
		return f.err
	}
	emit(model.ScrapedPage{Markdown: "# Home\n\nWelcome.", Metadata: model.PageMeta{SourceURL: req.URL, URL: req.URL, Title: "Home", Depth: 0}})
	emit(model.ScrapedPage{Error: "upstream server responded with status 404 Not Found", Metadata: model.PageMeta{SourceURL: req.URL + "gone", Depth: 1}})
	discovered(7)
	return nil
}

func (f *fakeCrawler) Scrape(ctx context.Context, target string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error) {
	f.lastScrape = &opts
	if f.err != nil {
		return nil, f.err
	}
	return &model.ScrapedPage{
		Markdown:  "# Home\n\nEverything on the page.",
		Links:     []string{"https://example.com/a"},
		Truncated: opts.MaxChars < 100,
		Metadata:  model.PageMeta{SourceURL: target, URL: target, Title: "Home", StatusCode: 200},
	}, nil
}

func (f *fakeCrawler) Map(ctx context.Context, req *model.MapRequest) ([]string, error) {
	f.lastMap = req
	return []string{"https://example.com/", "https://example.com/docs"}, nil
}

func TestCrawlToolsListedOnlyWithCrawler(t *testing.T) {
	plain := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil))
	res, err := plain.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tools := toolsByName(res.Tools); tools["crawl"] != nil || tools["map"] != nil || tools["scrape"] != nil {
		t.Fatal("crawl tools listed without a crawler")
	}

	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithCrawler(&fakeCrawler{}, 10))
	res, _ = cs.ListTools(context.Background(), nil)
	tools := toolsByName(res.Tools)
	if tools["crawl"] == nil || tools["map"] == nil || tools["scrape"] == nil || len(tools) != 5 {
		t.Fatalf("tools = %v", tools)
	}
	if !tools["crawl"].Annotations.ReadOnlyHint {
		t.Error("crawl should be marked read-only")
	}
}

func TestCrawlTool(t *testing.T) {
	fc := &fakeCrawler{}
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithCrawler(fc, 10))

	text, isErr := call(t, cs, "crawl", map[string]any{"url": "example.com/", "limit": 500, "entire_site": true})
	if isErr {
		t.Fatalf("crawl failed: %s", text)
	}
	if fc.lastCrawl.Limit != 10 || !fc.lastCrawl.EntireSite || fc.lastCrawl.MaxCharsPerPage != defaultToolCrawlChars {
		t.Errorf("request = %+v", fc.lastCrawl)
	}
	for _, want := range []string{"Crawled 2 page(s)", "7 URL(s) found", "1 failed", "Title: Home", "Welcome.", "Error: upstream server responded with status 404"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}

	text, _ = call(t, cs, "crawl", map[string]any{"url": "example.com/", "format": "json"})
	var pages []model.ScrapedPage
	if err := json.Unmarshal([]byte(text), &pages); err != nil || len(pages) != 2 {
		t.Fatalf("json output: %v %s", err, text)
	}

	if text, isErr := call(t, cs, "crawl", map[string]any{"url": "https://example.com", "include_paths": []string{"("}}); !isErr || !strings.Contains(text, "regular expression") {
		t.Errorf("bad pattern: %v %s", isErr, text)
	}
	fc.err = errors.New("the site's robots.txt does not allow crawling this URL")
	if text, isErr := call(t, cs, "crawl", map[string]any{"url": "https://example.com"}); !isErr || !strings.Contains(text, "robots.txt") {
		t.Errorf("crawl error: %v %s", isErr, text)
	}
}

func TestMapTool(t *testing.T) {
	fc := &fakeCrawler{}
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithCrawler(fc, 10))
	text, isErr := call(t, cs, "map", map[string]any{"url": "example.com", "search": "docs", "limit": 5000})
	if isErr || !strings.Contains(text, "https://example.com/docs") || !strings.Contains(text, `matching "docs"`) {
		t.Fatalf("map: %v %s", isErr, text)
	}
	if fc.lastMap.Limit != maxToolMapLimit {
		t.Errorf("limit = %d", fc.lastMap.Limit)
	}
	if text, isErr := call(t, cs, "map", map[string]any{}); !isErr || !strings.Contains(text, "url is required") {
		t.Errorf("missing url: %v %s", isErr, text)
	}
}

func TestScrapeTool(t *testing.T) {
	fc := &fakeCrawler{}
	cs := connect(t, NewServer(&mockSearcher{}, mockExtractor{}, nil).WithCrawler(fc, 10))

	text, isErr := call(t, cs, "scrape", map[string]any{"url": "example.com/docs"})
	if isErr || !strings.Contains(text, "# https://example.com/docs") || !strings.Contains(text, "Title: Home") ||
		!strings.Contains(text, "Everything on the page.") {
		t.Fatalf("scrape: %v %s", isErr, text)
	}
	if fc.lastScrape.MaxChars != defaultToolScrapeChars || !fc.lastScrape.Markdown {
		t.Errorf("options = %+v", fc.lastScrape)
	}

	text, _ = call(t, cs, "scrape", map[string]any{"url": "https://example.com", "max_chars": 10, "format": "json"})
	var page model.ScrapedPage
	if err := json.Unmarshal([]byte(text), &page); err != nil || page.Markdown == "" || page.Links != nil {
		t.Fatalf("json output: %v %s", err, text)
	}
	if fc.lastScrape.MaxChars != minMaxChars {
		t.Errorf("max_chars 10 became %d, want %d", fc.lastScrape.MaxChars, minMaxChars)
	}
	if _, _ = call(t, cs, "scrape", map[string]any{"url": "https://example.com", "max_chars": 10_000_000}); fc.lastScrape.MaxChars != maxToolScrapeChars {
		t.Errorf("max_chars cap = %d", fc.lastScrape.MaxChars)
	}

	for _, url := range []string{"", "http://127.0.0.1/", "ftp://example.com"} {
		if text, isErr := call(t, cs, "scrape", map[string]any{"url": url}); !isErr {
			t.Errorf("scrape %q accepted: %s", url, text)
		}
	}
	fc.err = errors.New("fetch failed for https://example.com: upstream server responded with status 403 Forbidden")
	if text, isErr := call(t, cs, "scrape", map[string]any{"url": "https://example.com"}); !isErr || !strings.Contains(text, "403") {
		t.Errorf("failed scrape: %v %s", isErr, text)
	}
}
