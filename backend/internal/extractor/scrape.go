package extractor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"plewtus/internal/model"
	"plewtus/internal/pipeline"
)

// ScrapeOptions configures Scrape.
type ScrapeOptions struct {
	// Markdown and Text pick the representations to return.
	Markdown bool
	Text     bool
	// MaxChars caps each representation (default model.DefaultCrawlMaxChars).
	MaxChars int
}

// JSRenderingWarning flags a page whose HTML holds almost no text, usually
// because the browser draws its content with JavaScript.
const JSRenderingWarning = "little readable text in the page's HTML; it probably draws its content with JavaScript, which Plewtus does not run"

// Scrape fetches one page and returns all of its content (ParseHTMLFull: the
// page minus site chrome and overlays, not reduced to one container or a
// query), its metadata, and every link on it as an absolute URL. Links are
// always filled in, since crawls follow them; callers drop them when they
// were not asked for. Metadata.Depth is left for the caller.
func (e *Extractor) Scrape(ctx context.Context, targetURL string, opts ScrapeOptions) (*model.ScrapedPage, error) {
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = model.DefaultCrawlMaxChars
	}

	ctx, cancel := context.WithTimeout(ctx, e.pdfTimeout)
	defer cancel()

	res, err := e.fetcher.FetchPage(ctx, targetURL)
	if err != nil {
		return nil, fmt.Errorf("fetch failed for %s: %w", targetURL, err)
	}

	var parsed *ParsedPage
	if res.ContentType == PDFContentType {
		if parsed, err = parsePDF(ctx, res.Body); err != nil {
			return nil, err
		}
	} else if parsed, err = ParseHTMLFull(res.Body); err != nil {
		return nil, fmt.Errorf("html parse failed for %s: %w", targetURL, err)
	}

	pageURL := res.FinalURL
	if pageURL == "" {
		pageURL = targetURL
	}
	base := parsed.ResolveBase(pageURL)
	meta := parsed.Metadata
	page := &model.ScrapedPage{
		Links: resolveLinks(base, parsed.Links),
		Metadata: model.PageMeta{
			Title:         meta.Title,
			Description:   meta.Description,
			Author:        meta.Author,
			PublishedDate: pipeline.NormalizeDate(meta.PublishedDate, time.Now()),
			Language:      meta.Language,
			CanonicalURL:  resolveLink(base, meta.Canonical),
			Favicon:       resolveLink(base, meta.Favicon),
			Image:         firstTag(meta.Tags, "og:image", "twitter:image"),
			SiteName:      firstTag(meta.Tags, "og:site_name"),
			SourceURL:     targetURL,
			URL:           pageURL,
			StatusCode:    res.StatusCode,
			ContentType:   strings.TrimSpace(strings.Split(res.ContentType, ";")[0]),
			Tags:          meta.Tags,
			ScrapedAt:     time.Now().UTC().Format(time.RFC3339),
		},
	}

	text := capRunes(ToText(parsed.MainNode, 0), maxConvertChars)
	page.Metadata.TotalChars = utf8.RuneCountInString(text)
	// A short static page (example.com) is complete; only a page that loads
	// scripts and shows almost no text is probably drawn by JavaScript.
	if page.Metadata.TotalChars < minReadableChars && res.ContentType != PDFContentType && loadsScripts(res.Body) {
		page.Warning = JSRenderingWarning
	}

	if opts.Markdown {
		full := capRunes(ToMarkdownFullPage(parsed.MainNode, 0, base), maxConvertChars)
		// The page is returned as it reads; its title is in the metadata.
		if utf8.RuneCountInString(full) > maxChars {
			full = closeOpenFence(truncateCleanly(full, maxChars))
			page.Truncated = true
		}
		if strings.TrimSpace(full) == "" {
			full = meta.Description
		}
		page.Markdown = strings.TrimSpace(full)
	}
	if opts.Text {
		if utf8.RuneCountInString(text) > maxChars {
			text = truncateCleanly(text, maxChars)
			page.Truncated = true
		}
		if strings.TrimSpace(text) == "" {
			text = meta.Description
		}
		page.Text = text
	}
	return page, nil
}

// FetchRaw downloads a non-page document such as robots.txt or a sitemap
// through the extractor's SSRF-safe fetcher.
func (e *Extractor) FetchRaw(ctx context.Context, targetURL string, maxBytes int64) (*FetchResult, error) {
	return e.fetcher.FetchRaw(ctx, targetURL, maxBytes)
}

// appShellMarkers are signs that a page is a JavaScript application shell:
// the mount points of common frameworks and "enable JavaScript" notices.
var appShellMarkers = [][]byte{
	[]byte(`id="root"`), []byte(`id="app"`), []byte(`id="__next"`), []byte(`id="__nuxt"`), []byte(`id="___gatsby"`),
	[]byte(`id=root`), []byte(`id=app`), []byte("enable javascript"),
}

// minScriptedPageBytes: a page with scripts and this much HTML but almost no
// text is drawing its content with JavaScript, mount point or not.
const minScriptedPageBytes = 10 << 10

// loadsScripts reports whether an HTML page looks drawn by JavaScript: it
// loads scripts and is either large or carries an app-shell marker. A small
// static page with an analytics script (example.com) does not.
func loadsScripts(body []byte) bool {
	lower := bytes.ToLower(body)
	if !bytes.Contains(lower, []byte("<script")) {
		return false
	}
	if len(body) >= minScriptedPageBytes {
		return true
	}
	for _, m := range appShellMarkers {
		if bytes.Contains(lower, m) {
			return true
		}
	}
	return false
}

// HTTPStatus returns the status code behind a failed fetch, or 0.
func HTTPStatus(err error) int {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

// DescribeError turns a scrape failure into a short reason that is safe to
// show callers.
func DescribeError(err error) string { return describeExtractError(err) }

// resolveLinks makes hrefs absolute against base and keeps http(s) links,
// without fragments or duplicates.
func resolveLinks(base *url.URL, hrefs []string) []string {
	links := make([]string, 0, len(hrefs))
	seen := map[string]bool{}
	for _, href := range hrefs {
		link := resolveLink(base, href)
		if link == "" || seen[link] {
			continue
		}
		seen[link] = true
		links = append(links, link)
	}
	return links
}

// resolveLink makes href absolute against base; it returns "" for links that
// are not http(s) (mailto:, javascript:, tel:) or cannot be parsed.
func resolveLink(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || base == nil {
		return ""
	}
	u, err := base.Parse(href)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func firstTag(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := tags[k]; v != "" {
			return v
		}
	}
	return ""
}
