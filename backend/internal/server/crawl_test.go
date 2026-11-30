package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"plewtus/internal/config"
	"plewtus/internal/crawler"
	"plewtus/internal/extractor"
	"plewtus/internal/model"
)

// linkSite is a fake site where page /p/N links to /p/N+1 ... up to size.
type linkSite struct{ size int }

func (s linkSite) Scrape(_ context.Context, target string, opts extractor.ScrapeOptions) (*model.ScrapedPage, error) {
	var n int
	if _, err := fmt.Sscanf(strings.TrimPrefix(target, "https://example.com/p/"), "%d", &n); err != nil {
		n = 0
	}
	var links []string
	for i := n + 1; i <= s.size && i <= n+3; i++ {
		links = append(links, fmt.Sprintf("https://example.com/p/%d", i))
	}
	return &model.ScrapedPage{
		Markdown: "# Page " + fmt.Sprint(n),
		Links:    links,
		Metadata: model.PageMeta{SourceURL: target, URL: target, StatusCode: 200, Title: fmt.Sprint("Page ", n)},
	}, nil
}

func (linkSite) FetchRaw(context.Context, string, int64) (*extractor.FetchResult, error) {
	return nil, &extractor.StatusError{Code: 404}
}

func newCrawlTestServer(cfg *config.Config, size int) http.Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	site := linkSite{size: size}
	c := crawler.New(site, site, crawler.Options{})
	jobs := crawler.NewJobs(c, crawler.JobOptions{MaxRunning: 4, Logger: logger})
	return New(cfg, logger, &mockSearcher{}).WithCrawler(c, jobs).Handler()
}

func call(h http.Handler, method, path, body, apiKey string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "203.0.113.9:4000"
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func waitForCrawl(t *testing.T, h http.Handler, path string) model.CrawlStatus {
	t.Helper()
	var st model.CrawlStatus
	for i := 0; i < 200; i++ {
		rec := call(h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		if st.Status != model.CrawlStatusScraping {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("crawl did not finish: %+v", st)
	return st
}

func TestCrawlEndpoint_StartPollAndPaginate(t *testing.T) {
	cfg := config.Load()
	cfg.AuthRequired = false
	h := newCrawlTestServer(cfg, 30)

	rec := call(h, http.MethodPost, "/crawl", `{"url":"https://example.com/p/0","entire_site":true,"limit":8,"ignore_sitemap":true}`, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /crawl: %d %s", rec.Code, rec.Body.String())
	}
	var started model.CrawlStarted
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.ID == "" || started.URL != "/crawl/"+started.ID || rec.Header().Get("Location") != started.URL || started.Limit != 8 {
		t.Fatalf("started = %+v (Location %q)", started, rec.Header().Get("Location"))
	}
	if rec.Header().Get("X-RateLimit-Limit") == "" {
		t.Error("starting a crawl should be charged and carry rate-limit headers")
	}

	st := waitForCrawl(t, h, started.URL+"?limit=5")
	if st.Status != model.CrawlStatusCompleted || st.Completed != 8 || len(st.Data) != 5 || st.Next == nil || *st.Next != 5 {
		t.Fatalf("status = %+v", st)
	}
	if st.Data[0].Markdown == "" || st.Data[0].Metadata.SourceURL != "https://example.com/p/0" {
		t.Fatalf("first page = %+v", st.Data[0])
	}
	rest := waitForCrawl(t, h, fmt.Sprintf("%s?skip=%d", started.URL, *st.Next))
	if len(rest.Data) != 3 || rest.Next != nil {
		t.Fatalf("second window has %d pages, next %v", len(rest.Data), rest.Next)
	}

	if rec := call(h, http.MethodDelete, started.URL, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("DELETE finished crawl: %d", rec.Code)
	}
	if rec := call(h, http.MethodGet, "/crawl/unknown", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown crawl: %d", rec.Code)
	}
}

func TestCrawlEndpoint_FreeTierCapAndValidation(t *testing.T) {
	cfg := config.Load()
	cfg.AuthRequired = false
	cfg.CrawlFreeMaxPages = 3
	cfg.CrawlMaxPages = 50
	cfg.APIKeys = map[string]string{"pro-key": "pro"}
	h := newCrawlTestServer(cfg, 30)

	rec := call(h, http.MethodPost, "/crawl", `{"url":"https://example.com/p/0","entire_site":true,"limit":40}`, "")
	var started model.CrawlStarted
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if rec.Code != http.StatusAccepted || started.Limit != 3 {
		t.Fatalf("anonymous crawl: %d, limit %d", rec.Code, started.Limit)
	}
	if st := waitForCrawl(t, h, started.URL); st.Completed != 3 {
		t.Fatalf("anonymous crawl returned %d pages", st.Completed)
	}

	rec = call(h, http.MethodPost, "/crawl", `{"url":"https://example.com/p/0","entire_site":true,"limit":400}`, "pro-key")
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if rec.Code != http.StatusAccepted || started.Limit != 50 {
		t.Fatalf("pro crawl: %d, limit %d", rec.Code, started.Limit)
	}

	for body, want := range map[string]string{
		`{"url":""}`:                                          "url is required",
		`{"url":"http://127.0.0.1/admin"}`:                    "",
		`{"url":"https://example.com","formats":["pdf"]}`:     "format",
		`{"url":"https://example.com","include_paths":["("]}`: "regular expression",
		`not json`: "",
	} {
		rec := call(h, http.MethodPost, "/crawl", body, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("POST /crawl %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestCrawlEndpoint_AuthRequired(t *testing.T) {
	cfg := config.Load()
	cfg.AuthRequired = true
	cfg.APIKeys = map[string]string{"k": "free"}
	h := newCrawlTestServer(cfg, 3)
	for _, r := range []struct{ method, path, body string }{
		{http.MethodPost, "/crawl", `{"url":"https://example.com/"}`},
		{http.MethodGet, "/crawl/x", ""},
		{http.MethodDelete, "/crawl/x", ""},
		{http.MethodPost, "/map", `{"url":"https://example.com/"}`},
	} {
		if rec := call(h, r.method, r.path, r.body, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a key: %d", r.method, r.path, rec.Code)
		}
	}
	if rec := call(h, http.MethodPost, "/crawl", `{"url":"https://example.com/p/0","entire_site":true}`, "k"); rec.Code != http.StatusAccepted {
		t.Errorf("with a key: %d %s", rec.Code, rec.Body.String())
	}
}

func TestMapEndpoint(t *testing.T) {
	cfg := config.Load()
	cfg.AuthRequired = false
	h := newCrawlTestServer(cfg, 30)
	rec := call(h, http.MethodPost, "/map", `{"url":"https://example.com/p/5"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /map: %d %s", rec.Code, rec.Body.String())
	}
	var res model.MapResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if strings.Join(res.Links, " ") != "https://example.com/p/5 https://example.com/p/6 https://example.com/p/7 https://example.com/p/8" {
		t.Fatalf("links = %v", res.Links)
	}
	if rec := call(h, http.MethodPost, "/map", `{"url":"http://10.0.0.1/"}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("private map URL: %d", rec.Code)
	}
}

func TestCrawlEndpointsAbsentWhenDisabled(t *testing.T) {
	cfg := config.Load()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(cfg, logger, &mockSearcher{}).Handler()
	if rec := call(h, http.MethodPost, "/crawl", `{"url":"https://example.com/"}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /crawl without WithCrawler: %d", rec.Code)
	}
}

type failingSite struct{ linkSite }

func (failingSite) Scrape(context.Context, string, extractor.ScrapeOptions) (*model.ScrapedPage, error) {
	return nil, &extractor.StatusError{Code: 403, Status: "403 Forbidden"}
}

func TestScrapeEndpoint(t *testing.T) {
	cfg := config.Load()
	cfg.AuthRequired = false
	h := newCrawlTestServer(cfg, 30)

	rec := call(h, http.MethodPost, "/scrape", `{"url":"example.com/p/3"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /scrape: %d %s", rec.Code, rec.Body.String())
	}
	var page model.ScrapedPage
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if page.Markdown != "# Page 3" || page.Metadata.SourceURL != "https://example.com/p/3" || page.Links != nil {
		t.Fatalf("page = %+v", page)
	}
	if rec.Header().Get("X-RateLimit-Limit") == "" {
		t.Error("a scrape should be charged and carry rate-limit headers")
	}

	rec = call(h, http.MethodPost, "/scrape", `{"url":"https://example.com/p/3","formats":["links"]}`, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Links) != 3 {
		t.Fatalf("links = %v", page.Links)
	}

	for body, code := range map[string]int{`{"url":"http://10.1.2.3/"}`: 400, `{"url":""}`: 400, `{"url":"https://example.com","formats":["html"]}`: 400} {
		if rec := call(h, http.MethodPost, "/scrape", body, ""); rec.Code != code {
			t.Errorf("POST /scrape %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	site := failingSite{}
	c := crawler.New(site, site, crawler.Options{})
	failing := New(cfg, logger, &mockSearcher{}).WithCrawler(c, crawler.NewJobs(c, crawler.JobOptions{})).Handler()
	rec = call(failing, http.MethodPost, "/scrape", `{"url":"https://example.com/"}`, "")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "403 Forbidden") {
		t.Fatalf("failed scrape: %d %s", rec.Code, rec.Body.String())
	}
}
