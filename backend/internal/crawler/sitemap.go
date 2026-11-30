package crawler

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"io"
	"strings"
)

// Sitemap bounds: how many sitemap files one crawl reads and how large each
// may be, compressed and uncompressed.
const (
	maxSitemapFetches = 10
	maxSitemapBytes   = 10 << 20
	maxSitemapUnzip   = 50 << 20
)

type sitemapDoc struct {
	URLs []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// readSitemaps reads the sitemaps at roots, following sitemap indexes, and
// returns up to max page URLs that keep accepts, in sitemap order.
func (c *Crawler) readSitemaps(ctx context.Context, roots []string, keep func(string) bool, max int) []string {
	queue := append([]string(nil), roots...)
	visited := map[string]bool{}
	var pages []string
	for fetches := 0; len(queue) > 0 && fetches < maxSitemapFetches && len(pages) < max; {
		loc := queue[0]
		queue = queue[1:]
		if visited[loc] {
			continue
		}
		visited[loc] = true
		fetches++
		if ctx.Err() != nil {
			break
		}
		res, err := c.fetcher.FetchRaw(ctx, loc, maxSitemapBytes)
		if err != nil {
			c.logger.Debug("sitemap unavailable", "url", loc, "error", err)
			continue
		}
		body, err := unzipIfNeeded(res.Body)
		if err != nil {
			continue
		}
		children, urls := parseSitemap(body)
		queue = append(queue, children...)
		for _, u := range urls {
			if len(pages) >= max {
				break
			}
			if keep(u) {
				pages = append(pages, u)
			}
		}
	}
	return pages
}

// parseSitemap returns the child sitemaps and page URLs in an XML sitemap or
// sitemap index, or the URLs of a plain-text sitemap (one per line).
func parseSitemap(body []byte) (children, urls []string) {
	trimmed := bytes.TrimSpace(body)
	if bytes.HasPrefix(trimmed, []byte("<")) {
		var doc sitemapDoc
		if err := xml.Unmarshal(trimmed, &doc); err != nil {
			return nil, nil
		}
		for _, s := range doc.Sitemaps {
			if loc := strings.TrimSpace(s.Loc); loc != "" {
				children = append(children, loc)
			}
		}
		for _, u := range doc.URLs {
			if loc := strings.TrimSpace(u.Loc); loc != "" {
				urls = append(urls, loc)
			}
		}
		return children, urls
	}
	sc := bufio.NewScanner(bytes.NewReader(trimmed))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			urls = append(urls, line)
		}
	}
	return nil, urls
}

// unzipIfNeeded decompresses a gzipped sitemap (sitemap.xml.gz).
func unzipIfNeeded(body []byte) ([]byte, error) {
	if len(body) < 2 || body[0] != 0x1f || body[1] != 0x8b {
		return body, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, maxSitemapUnzip))
}
