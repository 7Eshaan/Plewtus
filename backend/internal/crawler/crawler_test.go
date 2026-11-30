package crawler

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// fakeSite serves pages (links by URL), robots.txt, and sitemaps from memory.
type fakeSite struct {
	mu        sync.Mutex
	pages     map[string][]string // url -> links
	redirects map[string]string   // url -> final url
	failures  map[string]int      // url -> status code
	raw       map[string]string   // robots.txt and sitemaps
	fetched   []string
	delay     time.Duration
}

func (f *fakeSite) Scrape(ctx context.Context, target string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error) {
	f.mu.Lock()
	f.fetched = append(f.fetched, target)
	f.mu.Unlock()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if code := f.failures[target]; code != 0 {
		return nil, &extractor.StatusError{Code: code, Status: "404 Not Found"}
	}
	final := target
	if r, ok := f.redirects[target]; ok {
		final = r
	}
	links, ok := f.pages[final]
	if !ok {
		return nil, &extractor.StatusError{Code: 404, Status: "404 Not Found"}
	}
	page := &model.ScrapedPage{Links: links, Metadata: model.PageMeta{SourceURL: target, URL: final, StatusCode: 200, Title: final}}
	if opts.Markdown {
		page.Markdown = "# " + final
	}
	return page, nil
}

func (f *fakeSite) FetchRaw(ctx context.Context, target string, max int64) (*extractor.FetchResult, error) {
	body, ok := f.raw[target]
	if !ok {
		return &extractor.FetchResult{StatusCode: 404}, &extractor.StatusError{Code: 404}
	}
	return &extractor.FetchResult{Body: []byte(body), StatusCode: 200, FinalURL: target}, nil
}

func (f *fakeSite) fetchedURLs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.fetched...)
}

func crawl(t *testing.T, site *fakeSite, req model.CrawlRequest) ([]model.ScrapedPage, error) {
	t.Helper()
	req.Normalize(100)
	if err := req.Validate(); err != nil {
		t.Fatalf("invalid request: %v", err)
	}
	c := New(site, site, Options{Concurrency: 2})
	var pages []model.ScrapedPage
	var mu sync.Mutex
	err := c.Crawl(context.Background(), &req, func(p model.ScrapedPage) {
		mu.Lock()
		pages = append(pages, p)
		mu.Unlock()
	}, nil)
	return pages, err
}

func pageURLs(pages []model.ScrapedPage) []string {
	var out []string
	for _, p := range pages {
		out = append(out, p.Metadata.SourceURL)
	}
	sort.Strings(out)
	return out
}

func TestCrawlFollowsLinksWithinScope(t *testing.T) {
	site := &fakeSite{pages: map[string][]string{
		"https://example.com/docs/": {
			"https://example.com/docs/a",
			"https://example.com/docs/b#section",
			"https://example.com/blog/post",               // outside the start path
			"https://other.com/docs/x",                    // another site
			"https://example.com/docs/logo.png",           // not a page
			"https://www.example.com/docs/a?utm_source=x", // same page as /docs/a
		},
		"https://example.com/docs/a":      {"https://example.com/docs/a/deep"},
		"https://example.com/docs/b":      {"https://example.com/docs/"},
		"https://example.com/docs/a/deep": nil,
	}}
	pages, err := crawl(t, site, model.CrawlRequest{URL: "example.com/docs/", IgnoreSitemap: true})
	if err != nil {
		t.Fatal(err)
	}
	got := pageURLs(pages)
	want := []string{"https://example.com/docs/", "https://example.com/docs/a", "https://example.com/docs/a/deep", "https://example.com/docs/b"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("pages = %v, want %v", got, want)
	}
	for _, p := range pages {
		if p.Markdown == "" || p.Links != nil {
			t.Errorf("%s: markdown %q, links %v (links not requested)", p.Metadata.SourceURL, p.Markdown, p.Links)
		}
	}
}

func TestCrawlEntireSiteAndDepthAndLimit(t *testing.T) {
	site := &fakeSite{pages: map[string][]string{
		"https://example.com/docs/":  {"https://example.com/blog/"},
		"https://example.com/blog/":  {"https://example.com/blog/1"},
		"https://example.com/blog/1": {"https://example.com/blog/2"},
		"https://example.com/blog/2": nil,
	}}
	pages, _ := crawl(t, site, model.CrawlRequest{URL: "https://example.com/docs/", EntireSite: true, MaxDepth: 2, IgnoreSitemap: true})
	if got := pageURLs(pages); len(got) != 3 || got[2] != "https://example.com/docs/" {
		t.Fatalf("depth 2 pages = %v", got)
	}
	for _, p := range pages {
		if p.Metadata.SourceURL == "https://example.com/blog/1" && p.Metadata.Depth != 2 {
			t.Errorf("depth = %d, want 2", p.Metadata.Depth)
		}
	}
	pages, _ = crawl(t, site, model.CrawlRequest{URL: "https://example.com/docs/", EntireSite: true, Limit: 2, IgnoreSitemap: true})
	if len(pages) != 2 {
		t.Fatalf("limit 2 returned %d pages", len(pages))
	}
	if n := len(site.fetchedURLs()); n > 3+2 {
		t.Errorf("fetched %d pages for a limit of 2", n)
	}
}

func TestCrawlRedirectDuplicatesCountOnce(t *testing.T) {
	site := &fakeSite{
		pages: map[string][]string{
			"https://example.com/":    {"https://example.com/old", "https://example.com/new"},
			"https://example.com/new": nil,
		},
		redirects: map[string]string{"https://example.com/old": "https://example.com/new"},
	}
	pages, _ := crawl(t, site, model.CrawlRequest{URL: "https://example.com/", IgnoreSitemap: true})
	if len(pages) != 2 {
		t.Fatalf("pages = %v, want the start page and /new once", pageURLs(pages))
	}
}

func TestCrawlFailedPagesAreReported(t *testing.T) {
	site := &fakeSite{
		pages:    map[string][]string{"https://example.com/": {"https://example.com/gone"}},
		failures: map[string]int{"https://example.com/gone": 404},
	}
	pages, _ := crawl(t, site, model.CrawlRequest{URL: "https://example.com/", IgnoreSitemap: true})
	var gone *model.ScrapedPage
	for i := range pages {
		if pages[i].Metadata.SourceURL == "https://example.com/gone" {
			gone = &pages[i]
		}
	}
	if gone == nil || gone.Error == "" || gone.Metadata.StatusCode != 404 {
		t.Fatalf("failed page = %+v", gone)
	}
}

func TestCrawlObeysRobotsAndReadsSitemap(t *testing.T) {
	site := &fakeSite{
		pages: map[string][]string{
			"https://example.com/":         {"https://example.com/private/x"},
			"https://example.com/from-map": nil,
		},
		raw: map[string]string{
			"https://example.com/robots.txt": "User-agent: *\nDisallow: /private/\nSitemap: https://example.com/sm.xml\n",
			"https://example.com/sm.xml": `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
				<url><loc>https://example.com/from-map</loc></url><url><loc>https://example.com/private/y</loc></url></urlset>`,
		},
	}
	pages, err := crawl(t, site, model.CrawlRequest{URL: "https://example.com/"})
	if err != nil {
		t.Fatal(err)
	}
	if got := pageURLs(pages); strings.Join(got, " ") != "https://example.com/ https://example.com/from-map" {
		t.Fatalf("pages = %v", got)
	}

	site.raw["https://example.com/robots.txt"] = "User-agent: *\nDisallow: /\n"
	if _, err := crawl(t, site, model.CrawlRequest{URL: "https://example.com/"}); !errors.Is(err, ErrRobotsDisallowed) {
		t.Fatalf("err = %v, want ErrRobotsDisallowed", err)
	}
}

func TestCrawlStopsOnCancel(t *testing.T) {
	site := &fakeSite{delay: time.Second, pages: map[string][]string{"https://example.com/": nil}}
	c := New(site, site, Options{})
	req := model.CrawlRequest{URL: "https://example.com/", IgnoreSitemap: true}
	req.Normalize(10)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Crawl(ctx, &req, func(model.ScrapedPage) {}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestStartURLRefusesPrivateAddresses(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/", "localhost:8080", "http://10.0.0.1/admin", "ftp://example.com/"} {
		if _, err := StartURL(raw); err == nil {
			t.Errorf("StartURL(%q) accepted", raw)
		}
	}
	if u, err := StartURL("example.com/docs#top"); err != nil || u.String() != "https://example.com/docs" {
		t.Errorf("StartURL = %v, %v", u, err)
	}
}

func TestMapListsSitemapAndLinks(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`<urlset><url><loc>https://example.com/pricing</loc></url><url><loc>https://example.com/docs/install</loc></url></urlset>`))
	_ = zw.Close()
	site := &fakeSite{
		pages: map[string][]string{"https://example.com/": {"https://example.com/docs/", "https://elsewhere.org/", "https://example.com/docs/"}},
		raw: map[string]string{
			"https://example.com/sitemap.xml": `<sitemapindex><sitemap><loc>https://example.com/sm1.xml.gz</loc></sitemap></sitemapindex>`,
			"https://example.com/sm1.xml.gz":  gz.String(),
		},
	}
	c := New(site, site, Options{})
	req := model.MapRequest{URL: "https://example.com/"}
	req.Normalize()
	links, err := c.Map(context.Background(), &req)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://example.com/ https://example.com/docs/ https://example.com/pricing https://example.com/docs/install"
	if strings.Join(links, " ") != want {
		t.Fatalf("links = %v", links)
	}

	req.Search = "docs install"
	links, _ = c.Map(context.Background(), &req)
	if len(links) != 2 || links[0] != "https://example.com/docs/install" {
		t.Fatalf("search links = %v", links)
	}
}

func TestRobotsRules(t *testing.T) {
	rb := parseRobots([]byte(`
# comment
User-agent: googlebot
Disallow: /

User-agent: *
User-agent: plewtus-other
Disallow: /admin
Allow: /admin/public
Disallow: /*.pdf$
Disallow: /search?
Crawl-delay: 2.5

Sitemap: https://example.com/a.xml
`), "plewtus")
	cases := map[string]bool{
		"/":                     true,
		"/admin":                false,
		"/admin/x":              false,
		"/admin/public/page":    true,
		"/files/report.pdf":     false,
		"/files/report.pdf?v=1": true,
		"/search?q=1":           false,
		"/searching":            true,
	}
	for path, want := range cases {
		u, _ := url.Parse("https://example.com" + path)
		if got := rb.allowed(u); got != want {
			t.Errorf("allowed(%s) = %v, want %v", path, got, want)
		}
	}
	if rb.delay != 2500*time.Millisecond || len(rb.sitemaps) != 1 {
		t.Errorf("delay %s, sitemaps %v", rb.delay, rb.sitemaps)
	}

	named := parseRobots([]byte("User-agent: Plewtus\nDisallow: /x\n\nUser-agent: *\nDisallow: /\n"), "plewtus")
	if u, _ := url.Parse("https://example.com/ok"); !named.allowed(u) {
		t.Error("a group naming the crawler should win over *")
	}
}

func TestScopePrefix(t *testing.T) {
	cases := map[string]string{"/": "", "": "", "/docs/": "/docs", "/docs": "/docs", "/docs/index.html": "/docs", "/a.html": ""}
	for in, want := range cases {
		if got := pathPrefix(in); got != want {
			t.Errorf("pathPrefix(%q) = %q, want %q", in, got, want)
		}
	}
	start, _ := url.Parse("https://www.example.com/docs/")
	sc := newScope(start, false, true, []string{"^/docs/(api|guide)"}, []string{"/old/"})
	for raw, want := range map[string]bool{
		"https://example.com/docs/api/x":     true,
		"https://dev.example.com/docs/guide": true,
		"https://example.com/docs/other":     false,
		"https://example.com/docs/api/old/x": false,
		"https://example.com/docsearch/api":  false,
		"https://notexample.com/docs/api/x":  false,
	} {
		u, _ := url.Parse(raw)
		if got := sc.allows(u); got != want {
			t.Errorf("allows(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestJobsLifecycle(t *testing.T) {
	site := &fakeSite{pages: map[string][]string{
		"https://example.com/":  {"https://example.com/a", "https://example.com/b"},
		"https://example.com/a": nil,
		"https://example.com/b": nil,
	}}
	jobs := NewJobs(New(site, site, Options{}), JobOptions{MaxRunning: 1})
	req := model.CrawlRequest{URL: "https://example.com/", IgnoreSitemap: true}
	req.Normalize(10)

	started, err := jobs.Start("alice", req)
	if err != nil {
		t.Fatal(err)
	}
	var st *model.CrawlStatus
	for i := 0; i < 100; i++ {
		st, _ = jobs.Status(started.ID, 0, 2)
		if st.Status != model.CrawlStatusScraping {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Status != model.CrawlStatusCompleted || st.Completed != 3 || len(st.Data) != 2 || st.Next == nil || *st.Next != 2 {
		t.Fatalf("status = %+v", st)
	}
	if st, _ = jobs.Status(started.ID, 2, 2); len(st.Data) != 1 || st.Next != nil {
		t.Fatalf("second window = %+v", st)
	}
	if _, err := jobs.Status("nope", 0, 1); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("unknown job err = %v", err)
	}
	if _, err := jobs.Start("", model.CrawlRequest{URL: "http://127.0.0.1/"}); err == nil {
		t.Fatal("private start URL accepted")
	}
}

func TestJobsLimitsAndCancel(t *testing.T) {
	site := &fakeSite{delay: time.Second, pages: map[string][]string{"https://example.com/": nil}}
	jobs := NewJobs(New(site, site, Options{}), JobOptions{MaxRunning: 1})
	req := model.CrawlRequest{URL: "https://example.com/", IgnoreSitemap: true}
	req.Normalize(10)

	started, err := jobs.Start("alice", req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Start("alice", req); !errors.Is(err, ErrBusy) {
		t.Fatalf("second crawl err = %v, want ErrBusy", err)
	}
	if _, err := jobs.Cancel(started.ID); err != nil {
		t.Fatal(err)
	}
	var st *model.CrawlStatus
	for i := 0; i < 100; i++ {
		st, _ = jobs.Status(started.ID, 0, 10)
		if st.Status != model.CrawlStatusScraping {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st.Status != model.CrawlStatusCancelled {
		t.Fatalf("status after cancel = %s", st.Status)
	}

	jobs2 := NewJobs(New(site, site, Options{}), JobOptions{MaxRunning: 5})
	if _, err := jobs2.Start("bob", req); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs2.Start("bob", req); !errors.Is(err, ErrOwnerBusy) {
		t.Fatalf("same owner err = %v, want ErrOwnerBusy", err)
	}
	if _, err := jobs2.Start("carol", req); err != nil {
		t.Fatalf("other owner err = %v", err)
	}
	jobs2.Close()
}
