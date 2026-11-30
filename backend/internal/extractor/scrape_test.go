package extractor

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const scrapeHTML = `<!doctype html>
<html lang="en-GB"><head>
<title>Guide - Example Docs</title>
<meta name="description" content="How to use the thing.">
<meta property="og:image" content="https://cdn.example.com/card.png">
<meta property="og:site_name" content="Example">
<meta name="twitter:card" content="summary">
<link rel="canonical" href="/docs/guide">
<link rel="shortcut icon" href="/favicon.ico">
</head><body>
<nav><a href="/docs/">Docs home</a> <a href="/docs/api">API</a> <a href="/pricing">Pricing</a> <a href="mailto:hi@example.com">Mail</a></nav>
<main><h1>Guide</h1>
<p>This guide explains how to install the thing and configure it for production use in detail.</p>
<p>See the <a href="install#linux">install page</a> and the <a href="https://other.org/ref">reference</a> for more about every option available.</p>
<p>` + "Long paragraph text. " + `Plenty of content here to count as a readable page for the extractor's checks.</p>
</main></body></html>`

func newScrapeExtractor(status int, body string) *Extractor {
	transport := &mockRoundTripper{roundTripFunc: func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Status:     http.StatusText(status),
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	}}
	return New(ExtractorOptions{Fetcher: NewFetcher(FetcherOptions{Transport: transport})})
}

func TestScrapeReturnsPageMetadataAndLinks(t *testing.T) {
	ext := newScrapeExtractor(200, scrapeHTML)
	page, err := ext.Scrape(context.Background(), "https://example.com/docs/guide/", ScrapeOptions{Markdown: true, Text: true})
	if err != nil {
		t.Fatal(err)
	}
	m := page.Metadata
	if m.Title != "Guide - Example Docs" || m.Description != "How to use the thing." || m.Language != "en-GB" {
		t.Errorf("metadata = %+v", m)
	}
	if m.CanonicalURL != "https://example.com/docs/guide" || m.Favicon != "https://example.com/favicon.ico" {
		t.Errorf("canonical %q favicon %q", m.CanonicalURL, m.Favicon)
	}
	if m.Image != "https://cdn.example.com/card.png" || m.SiteName != "Example" || m.Tags["twitter:card"] != "summary" {
		t.Errorf("image %q site %q tags %v", m.Image, m.SiteName, m.Tags)
	}
	if m.StatusCode != 200 || m.ContentType != "text/html" || m.URL != "https://example.com/docs/guide/" || m.SourceURL != m.URL {
		t.Errorf("fetch info = %+v", m)
	}
	links := strings.Join(page.Links, " ")
	for _, want := range []string{"https://example.com/docs/", "https://example.com/pricing", "https://example.com/docs/guide/install", "https://other.org/ref"} {
		if !strings.Contains(links, want) {
			t.Errorf("links %v lack %s", page.Links, want)
		}
	}
	if strings.Contains(links, "mailto:") || strings.Contains(links, "#linux") {
		t.Errorf("links %v keep mailto or fragments", page.Links)
	}
	if !strings.HasPrefix(page.Markdown, "# Guide") || !strings.Contains(page.Markdown, "[install page](https://example.com/docs/guide/install#linux)") {
		t.Errorf("markdown = %q", page.Markdown)
	}
	if strings.Contains(page.Markdown, "Pricing") {
		t.Errorf("markdown keeps the navigation: %q", page.Markdown)
	}
	if page.Text == "" || page.Warning != "" || page.Truncated {
		t.Errorf("text %q warning %q truncated %v", page.Text, page.Warning, page.Truncated)
	}
}

func TestScrapeTruncatesAndWarns(t *testing.T) {
	ext := newScrapeExtractor(200, scrapeHTML)
	page, err := ext.Scrape(context.Background(), "https://example.com/", ScrapeOptions{Markdown: true, MaxChars: 120})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Truncated || len([]rune(page.Markdown)) > 125 || page.Text != "" {
		t.Errorf("truncated %v, markdown %d chars, text %q", page.Truncated, len([]rune(page.Markdown)), page.Text)
	}

	shell := `<html><head><title>App</title><meta name="description" content="An app."></head><body><div id="root"></div><script src="/app.js"></script></body></html>`
	page, err = newScrapeExtractor(200, shell).Scrape(context.Background(), "https://example.com/", ScrapeOptions{Markdown: true})
	if err != nil {
		t.Fatal(err)
	}
	if page.Warning != JSRenderingWarning || !strings.Contains(page.Markdown, "An app.") {
		t.Errorf("warning %q markdown %q", page.Warning, page.Markdown)
	}
}

func TestScrapeReportsHTTPStatus(t *testing.T) {
	_, err := newScrapeExtractor(404, "gone").Scrape(context.Background(), "https://example.com/x", ScrapeOptions{})
	if HTTPStatus(err) != 404 || !strings.Contains(DescribeError(err), "404") {
		t.Fatalf("err = %v (status %d, described %q)", err, HTTPStatus(err), DescribeError(err))
	}
}
