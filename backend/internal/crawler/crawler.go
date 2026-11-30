// Package crawler discovers and scrapes the pages of a website: Map lists a
// site's URLs from its sitemaps and links, Crawl follows links outward from a
// start page and scrapes each page it reaches, and Jobs runs crawls in the
// background for the HTTP API.
//
// Crawls stay on the start site (and under the start path unless asked
// otherwise), obey robots.txt (rules and Crawl-delay), fetch a few pages at a
// time, and go through the extractor's SSRF-safe fetcher for every request.
package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"time"

	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// Scraper fetches and converts one page.
type Scraper interface {
	Scrape(ctx context.Context, targetURL string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error)
}

// RawFetcher downloads robots.txt and sitemaps.
type RawFetcher interface {
	FetchRaw(ctx context.Context, targetURL string, maxBytes int64) (*extractor.FetchResult, error)
}

// Options configures a Crawler.
type Options struct {
	// Concurrency is how many pages one crawl fetches at once (default 2).
	Concurrency int
	// MaxCrawlDelay caps a robots.txt Crawl-delay (default 5s); a longer delay
	// would make most crawls time out.
	MaxCrawlDelay time.Duration
	// Agent is the product token matched against robots.txt user-agent
	// groups (default "plewtus").
	Agent  string
	Logger *slog.Logger
}

// Crawler maps and crawls sites.
type Crawler struct {
	scraper     Scraper
	fetcher     RawFetcher
	concurrency int
	maxDelay    time.Duration
	agent       string
	logger      *slog.Logger
}

// New returns a Crawler.
func New(scraper Scraper, fetcher RawFetcher, opts Options) *Crawler {
	c := &Crawler{
		scraper:     scraper,
		fetcher:     fetcher,
		concurrency: opts.Concurrency,
		maxDelay:    opts.MaxCrawlDelay,
		agent:       opts.Agent,
		logger:      opts.Logger,
	}
	if c.concurrency <= 0 {
		c.concurrency = 2
	}
	if c.maxDelay <= 0 {
		c.maxDelay = 5 * time.Second
	}
	if c.agent == "" {
		c.agent = "plewtus"
	}
	if c.logger == nil {
		c.logger = slog.Default()
	}
	return c
}

// Scrape reads one page whole through the crawler's scraper.
func (c *Crawler) Scrape(ctx context.Context, targetURL string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error) {
	return c.scraper.Scrape(ctx, targetURL, opts)
}

// ErrRobotsDisallowed reports a start URL that robots.txt forbids.
var ErrRobotsDisallowed = errors.New("the site's robots.txt does not allow crawling this URL")

// StartURL checks and normalizes the URL a crawl or map starts from: a
// missing scheme means https, and private or local addresses are refused.
func StartURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := extractor.ValidateURL(raw)
	if err != nil {
		return nil, err
	}
	u.Fragment, u.RawFragment = "", ""
	return u, nil
}

// fetchRobots reads the site's robots.txt; a missing or unreadable file
// allows everything.
func (c *Crawler) fetchRobots(ctx context.Context, start *url.URL) *robots {
	robotsURL := (&url.URL{Scheme: start.Scheme, Host: start.Host, Path: "/robots.txt"}).String()
	res, err := c.fetcher.FetchRaw(ctx, robotsURL, 512<<10)
	if err != nil {
		c.logger.Debug("robots.txt unavailable; allowing all", "url", robotsURL, "error", err)
		return allowAll
	}
	return parseRobots(res.Body, c.agent)
}

func sitemapRoots(start *url.URL, rb *robots) []string {
	if len(rb.sitemaps) > 0 {
		return rb.sitemaps
	}
	return []string{(&url.URL{Scheme: start.Scheme, Host: start.Host, Path: "/sitemap.xml"}).String()}
}

// Crawl scrapes req.URL and the pages it links to, breadth first, until
// req.Limit pages are done, no URLs are left, or ctx ends. Each page is
// passed to emit as it finishes (failed pages carry Error); discovered is
// called with the number of in-scope URLs found so far. On ctx's end Crawl
// returns ctx's error after the pages already emitted.
func (c *Crawler) Crawl(ctx context.Context, req *model.CrawlRequest, emit func(model.ScrapedPage), discovered func(int)) error {
	start, err := StartURL(req.URL)
	if err != nil {
		return err
	}
	sc := newScope(start, req.EntireSite, req.AllowSubdomains, req.IncludePaths, req.ExcludePaths)
	rb := c.fetchRobots(ctx, start)
	if !rb.allowed(start) {
		return ErrRobotsDisallowed
	}
	delay := rb.delay
	if delay > c.maxDelay {
		delay = c.maxDelay
	}
	if discovered == nil {
		discovered = func(int) {}
	}

	type item struct {
		url   string
		depth int
	}
	type result struct {
		item  item
		page  *model.ScrapedPage
		links []string
	}

	seen := map[string]bool{urlKey(start.String()): true}
	frontier := []item{{start.String(), 0}}
	discovered(1)
	enqueue := func(raw string, depth int) {
		u, err := url.Parse(raw)
		if err != nil || !sc.allows(u) || !rb.allowed(u) {
			return
		}
		u.Fragment, u.RawFragment = "", ""
		raw = u.String()
		key := urlKey(raw)
		if seen[key] {
			return
		}
		seen[key] = true
		frontier = append(frontier, item{raw, depth})
	}

	scrapeOpts := extractor.ScrapeOptions{
		Markdown: req.Wants(model.FormatMarkdown),
		Text:     req.Wants(model.FormatText),
		MaxChars: req.MaxCharsPerPage,
	}
	wantLinks := req.Wants(model.FormatLinks)
	emitted := map[string]bool{}
	results := make(chan result, c.concurrency)
	done, active := 0, 0
	sitemapRead := req.IgnoreSitemap
	var nextFetch time.Time

	for {
		for active < c.concurrency && len(frontier) > 0 && done+active < req.Limit && ctx.Err() == nil {
			it := frontier[0]
			frontier = frontier[1:]
			if delay > 0 {
				if wait := time.Until(nextFetch); wait > 0 {
					select {
					case <-time.After(wait):
					case <-ctx.Done():
					}
				}
				nextFetch = time.Now().Add(delay)
			}
			active++
			go func(it item) {
				page, err := c.scraper.Scrape(ctx, it.url, scrapeOpts)
				if err != nil {
					page = &model.ScrapedPage{
						Metadata: model.PageMeta{SourceURL: it.url, StatusCode: extractor.HTTPStatus(err)},
						Error:    extractor.DescribeError(err),
					}
				}
				page.Metadata.Depth = it.depth
				links := page.Links
				if !wantLinks {
					page.Links = nil
				}
				results <- result{it, page, links}
			}(it)
		}
		if active == 0 {
			break
		}

		var r result
		select {
		case r = <-results:
		case <-ctx.Done():
			return ctx.Err()
		}
		active--

		// Two URLs that redirect to the same page count once.
		final := r.page.Metadata.URL
		if final == "" {
			final = r.item.url
		}
		finalKey := urlKey(final)
		if emitted[finalKey] {
			continue
		}
		emitted[finalKey] = true
		seen[finalKey] = true
		if ctx.Err() != nil {
			return ctx.Err()
		}
		emit(*r.page)
		done++

		finalURL, _ := url.Parse(final)
		if r.page.Error == "" && finalURL != nil && sc.onSite(finalURL) && r.item.depth < req.MaxDepth {
			for _, link := range r.links {
				enqueue(link, r.item.depth+1)
			}
		}
		// After the start page, add the sitemap's pages behind its links.
		if !sitemapRead {
			sitemapRead = true
			keep := func(raw string) bool {
				u, err := url.Parse(raw)
				return err == nil && sc.allows(u) && !seen[urlKey(raw)]
			}
			for _, u := range c.readSitemaps(ctx, sitemapRoots(start, rb), keep, req.Limit*2) {
				enqueue(u, 1)
			}
		}
		discovered(len(seen))
	}
	return ctx.Err()
}

// Map lists the URLs of the site at req.URL from its sitemaps and the links
// on its start page, keeping same-site pages that robots.txt allows. With a
// search, only URLs containing one of its words are kept, best matches
// first.
func (c *Crawler) Map(ctx context.Context, req *model.MapRequest) ([]string, error) {
	start, err := StartURL(req.URL)
	if err != nil {
		return nil, err
	}
	sc := newScope(start, true, req.AllowSubdomains, nil, nil)
	rb := c.fetchRobots(ctx, start)

	seen := map[string]bool{}
	var links []string
	add := func(raw string) {
		u, err := url.Parse(raw)
		if err != nil || !sc.allows(u) || !rb.allowed(u) {
			return
		}
		u.Fragment, u.RawFragment = "", ""
		raw = u.String()
		key := urlKey(raw)
		if seen[key] {
			return
		}
		seen[key] = true
		links = append(links, raw)
	}
	add(start.String())

	page, scrapeErr := c.scraper.Scrape(ctx, start.String(), extractor.ScrapeOptions{})
	if scrapeErr == nil {
		for _, l := range page.Links {
			add(l)
		}
	}
	if !req.IgnoreSitemap {
		keep := func(string) bool { return true }
		for _, u := range c.readSitemaps(ctx, sitemapRoots(start, rb), keep, model.MaxMapLimit*2) {
			add(u)
		}
	}
	if len(links) <= 1 && scrapeErr != nil {
		return nil, fmt.Errorf("could not read %s: %s", start, extractor.DescribeError(scrapeErr))
	}

	if words := strings.Fields(strings.ToLower(req.Search)); len(words) > 0 {
		type scored struct {
			url   string
			score int
		}
		var hits []scored
		for _, l := range links {
			lower := strings.ToLower(l)
			n := 0
			for _, w := range words {
				if strings.Contains(lower, w) {
					n++
				}
			}
			if n > 0 {
				hits = append(hits, scored{l, n})
			}
		}
		sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
		links = links[:0]
		for _, h := range hits {
			links = append(links, h.url)
		}
	}
	if len(links) > req.Limit {
		links = links[:req.Limit]
	}
	return links, nil
}
