package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Crawl defaults and bounds. The page cap per crawl comes from configuration
// and the caller's tier; these bound everything else.
const (
	DefaultCrawlLimit        = 10
	DefaultCrawlMaxDepth     = 3
	MaxCrawlDepth            = 10
	DefaultCrawlMaxChars     = 100_000
	MaxCrawlMaxChars         = 500_000
	MaxCrawlPathPatterns     = 20
	maxCrawlPathPatternBytes = 500

	DefaultMapLimit = 100
	MaxMapLimit     = 5000
)

// Crawl formats: what each page returns besides its metadata.
const (
	FormatMarkdown = "markdown"
	FormatText     = "text"
	FormatLinks    = "links"
)

// Crawl job states.
const (
	CrawlStatusScraping  = "scraping"
	CrawlStatusCompleted = "completed"
	CrawlStatusFailed    = "failed"
	CrawlStatusCancelled = "cancelled"
)

// CrawlRequest is the body of POST /crawl.
type CrawlRequest struct {
	// URL is where the crawl starts; a missing scheme means https.
	URL string `json:"url"`
	// Limit is the most pages to return, failed pages included (default 10;
	// capped per caller tier).
	Limit int `json:"limit,omitempty"`
	// MaxDepth is how many links away from the start page to go (default 3).
	MaxDepth int `json:"max_depth,omitempty"`
	// IncludePaths and ExcludePaths are regular expressions matched against
	// each discovered URL's path (with its query). A URL is followed only if
	// it matches an include pattern (when any are given) and no exclude one.
	IncludePaths []string `json:"include_paths,omitempty"`
	ExcludePaths []string `json:"exclude_paths,omitempty"`
	// EntireSite follows links anywhere on the site; by default only pages
	// under the start URL's path are crawled.
	EntireSite bool `json:"entire_site,omitempty"`
	// AllowSubdomains also follows links to subdomains of the start host.
	AllowSubdomains bool `json:"allow_subdomains,omitempty"`
	// IgnoreSitemap skips the site's sitemap and discovers pages only by
	// following links.
	IgnoreSitemap bool `json:"ignore_sitemap,omitempty"`
	// Formats picks what each page returns: "markdown" (default), "text",
	// "links". Metadata is always returned.
	Formats []string `json:"formats,omitempty"`
	// MaxCharsPerPage caps each page's markdown and text (default 100000).
	MaxCharsPerPage int `json:"max_chars_per_page,omitempty"`
}

// Normalize applies defaults, caps the page limit at maxPages, and tidies
// the URL and formats.
func (r *CrawlRequest) Normalize(maxPages int) {
	r.URL = strings.TrimSpace(r.URL)
	if r.Limit <= 0 {
		r.Limit = DefaultCrawlLimit
	}
	if maxPages > 0 && r.Limit > maxPages {
		r.Limit = maxPages
	}
	if r.MaxDepth <= 0 {
		r.MaxDepth = DefaultCrawlMaxDepth
	} else if r.MaxDepth > MaxCrawlDepth {
		r.MaxDepth = MaxCrawlDepth
	}
	if r.MaxCharsPerPage <= 0 {
		r.MaxCharsPerPage = DefaultCrawlMaxChars
	} else if r.MaxCharsPerPage > MaxCrawlMaxChars {
		r.MaxCharsPerPage = MaxCrawlMaxChars
	}
	seen := map[string]bool{}
	formats := make([]string, 0, len(r.Formats))
	for _, f := range r.Formats {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "" && !seen[f] {
			seen[f] = true
			formats = append(formats, f)
		}
	}
	if len(formats) == 0 {
		formats = []string{FormatMarkdown}
	}
	r.Formats = formats
}

// Validate reports a request that cannot be crawled.
func (r *CrawlRequest) Validate() error {
	if r.URL == "" {
		return errors.New("url is required")
	}
	for _, f := range r.Formats {
		if f != FormatMarkdown && f != FormatText && f != FormatLinks {
			return fmt.Errorf("format %q is not supported; use 'markdown', 'text', or 'links'", f)
		}
	}
	if err := validatePatterns("include_paths", r.IncludePaths); err != nil {
		return err
	}
	return validatePatterns("exclude_paths", r.ExcludePaths)
}

// Wants reports whether format f was requested.
func (r *CrawlRequest) Wants(f string) bool {
	for _, x := range r.Formats {
		if x == f {
			return true
		}
	}
	return false
}

func validatePatterns(field string, patterns []string) error {
	if len(patterns) > MaxCrawlPathPatterns {
		return fmt.Errorf("%s takes at most %d patterns", field, MaxCrawlPathPatterns)
	}
	for _, p := range patterns {
		if len(p) > maxCrawlPathPatternBytes {
			return fmt.Errorf("%s pattern is longer than %d bytes", field, maxCrawlPathPatternBytes)
		}
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("%s pattern %q is not a valid regular expression: %v", field, p, err)
		}
	}
	return nil
}

// ScrapedPage is one page of a crawl: its content in the requested formats
// and its metadata.
type ScrapedPage struct {
	Markdown string   `json:"markdown,omitempty"`
	Text     string   `json:"text,omitempty"`
	Links    []string `json:"links,omitempty"`
	Metadata PageMeta `json:"metadata"`
	// Truncated is set when markdown or text was cut to max_chars_per_page.
	Truncated bool `json:"truncated,omitempty"`
	// Warning flags content that is probably incomplete, such as a page that
	// draws its content with JavaScript.
	Warning string `json:"warning,omitempty"`
	// Error explains why the page has no content (HTTP error, timeout, ...).
	Error string `json:"error,omitempty"`
}

// PageMeta describes a scraped page.
type PageMeta struct {
	Title         string `json:"title,omitempty"`
	Description   string `json:"description,omitempty"`
	Author        string `json:"author,omitempty"`
	PublishedDate string `json:"published_date,omitempty"`
	Language      string `json:"language,omitempty"`
	CanonicalURL  string `json:"canonical_url,omitempty"`
	Favicon       string `json:"favicon,omitempty"`
	Image         string `json:"image,omitempty"`
	SiteName      string `json:"site_name,omitempty"`
	// SourceURL is the URL that was requested; URL is where it ended up
	// after redirects.
	SourceURL   string `json:"source_url"`
	URL         string `json:"url,omitempty"`
	StatusCode  int    `json:"status_code,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	// Depth is how many links away from the crawl's start page this page is.
	Depth int `json:"depth"`
	// Tags holds the page's <meta> tags by name or property (og:*, twitter:*,
	// description, keywords, ...).
	Tags      map[string]string `json:"tags,omitempty"`
	ScrapedAt string            `json:"scraped_at,omitempty"`
	// TotalChars is the length of the whole page body in characters.
	TotalChars int `json:"total_chars,omitempty"`
}

// CrawlStarted is the response to POST /crawl.
type CrawlStarted struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// URL is where to poll for progress and results.
	URL string `json:"url"`
	// Limit is the page limit the crawl runs with (after the tier cap).
	Limit int `json:"limit"`
}

// CrawlStatus is the response to GET /crawl/{id}: the job's progress and a
// window of its pages.
type CrawlStatus struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	URL    string `json:"url"`
	Limit  int    `json:"limit"`
	// Completed counts pages finished so far, Failed those of them that
	// returned an error, Discovered the URLs found in scope.
	Completed  int    `json:"completed"`
	Failed     int    `json:"failed"`
	Discovered int    `json:"discovered"`
	CreatedAt  string `json:"created_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	Error      string `json:"error,omitempty"`
	// Data holds pages [skip, skip+len(data)) in the order they finished.
	Data []ScrapedPage `json:"data"`
	// Next is the skip value for the following window, when more pages are
	// already available.
	Next *int `json:"next,omitempty"`
}

// MapRequest is the body of POST /map.
type MapRequest struct {
	URL string `json:"url"`
	// Search keeps only URLs containing one of its words, best matches first.
	Search          string `json:"search,omitempty"`
	Limit           int    `json:"limit,omitempty"`
	AllowSubdomains bool   `json:"allow_subdomains,omitempty"`
	IgnoreSitemap   bool   `json:"ignore_sitemap,omitempty"`
}

// Normalize applies defaults and bounds.
func (r *MapRequest) Normalize() {
	r.URL = strings.TrimSpace(r.URL)
	r.Search = strings.TrimSpace(r.Search)
	if r.Limit <= 0 {
		r.Limit = DefaultMapLimit
	} else if r.Limit > MaxMapLimit {
		r.Limit = MaxMapLimit
	}
}

// Validate reports a request that cannot be mapped.
func (r *MapRequest) Validate() error {
	if r.URL == "" {
		return errors.New("url is required")
	}
	if len(r.Search) > 200 {
		return errors.New("search is longer than 200 characters")
	}
	return nil
}

// MapResponse lists the URLs found on a site.
type MapResponse struct {
	URL    string   `json:"url"`
	Links  []string `json:"links"`
	TookMs int64    `json:"took_ms"`
}

// ScrapeRequest is the body of POST /scrape: one page, read whole.
type ScrapeRequest struct {
	URL string `json:"url"`
	// Formats picks what the page returns: "markdown" (default), "text",
	// "links". Metadata is always returned.
	Formats []string `json:"formats,omitempty"`
	// MaxChars caps markdown and text (default and maximum 500000).
	MaxChars int `json:"max_chars,omitempty"`
}

// Normalize applies defaults and bounds.
func (r *ScrapeRequest) Normalize() {
	c := CrawlRequest{URL: r.URL, Formats: r.Formats, MaxCharsPerPage: r.MaxChars}
	c.Normalize(1)
	r.URL, r.Formats = c.URL, c.Formats
	if r.MaxChars <= 0 || r.MaxChars > MaxCrawlMaxChars {
		r.MaxChars = MaxCrawlMaxChars
	}
}

// Validate reports a request that cannot be scraped.
func (r *ScrapeRequest) Validate() error {
	c := CrawlRequest{URL: r.URL, Formats: r.Formats}
	return c.Validate()
}

// Wants reports whether format f was requested.
func (r *ScrapeRequest) Wants(f string) bool {
	for _, x := range r.Formats {
		if x == f {
			return true
		}
	}
	return false
}
