package crawler

import (
	"net/url"
	"path"
	"regexp"
	"strings"

	"plewtus/internal/pipeline"
)

// scope decides which discovered URLs a crawl may visit.
type scope struct {
	host       string // start host, lower-cased, without "www."
	subdomains bool
	// prefix limits the crawl to paths under the start page ("" = whole site).
	prefix  string
	include []*regexp.Regexp
	exclude []*regexp.Regexp
}

func newScope(start *url.URL, entireSite, subdomains bool, include, exclude []string) *scope {
	s := &scope{host: siteHost(start.Hostname()), subdomains: subdomains}
	if !entireSite {
		s.prefix = pathPrefix(start.Path)
	}
	for _, p := range include {
		s.include = append(s.include, regexp.MustCompile(p)) // validated by the request
	}
	for _, p := range exclude {
		s.exclude = append(s.exclude, regexp.MustCompile(p))
	}
	return s
}

func siteHost(host string) string {
	return strings.TrimPrefix(strings.ToLower(host), "www.")
}

// pathPrefix is the part of the site a crawl starting at p covers: p itself
// and everything below it. A start page that looks like a file
// (/docs/index.html) covers its directory.
func pathPrefix(p string) string {
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasSuffix(p, "/") && strings.Contains(path.Base(p), ".") {
		p = path.Dir(p)
	}
	p = strings.TrimSuffix(p, "/")
	if p == "" || p == "." {
		return ""
	}
	return p
}

// onSite reports whether u is on the crawled site.
func (s *scope) onSite(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	h := siteHost(u.Hostname())
	return h == s.host || (s.subdomains && strings.HasSuffix(h, "."+s.host))
}

// allows reports whether a discovered URL may be crawled: on the site, under
// the start path, not an obvious non-page file, and passing the patterns.
func (s *scope) allows(u *url.URL) bool {
	if !s.onSite(u) || skippedFile(u.Path) {
		return false
	}
	if s.prefix != "" && u.Path != s.prefix && !strings.HasPrefix(u.Path, s.prefix+"/") {
		return false
	}
	target := u.EscapedPath()
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	for _, re := range s.exclude {
		if re.MatchString(target) {
			return false
		}
	}
	if len(s.include) == 0 {
		return true
	}
	for _, re := range s.include {
		if re.MatchString(target) {
			return true
		}
	}
	return false
}

// skippedExt lists file types that are never pages (PDFs are pages: the
// extractor reads them).
var skippedExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".svg": true, ".ico": true, ".bmp": true, ".avif": true, ".tif": true, ".tiff": true,
	".mp3": true, ".mp4": true, ".m4a": true, ".wav": true, ".ogg": true, ".webm": true, ".mov": true, ".avi": true, ".mkv": true,
	".zip": true, ".gz": true, ".tgz": true, ".tar": true, ".rar": true, ".7z": true, ".bz2": true, ".xz": true, ".dmg": true, ".exe": true, ".msi": true, ".apk": true, ".deb": true, ".rpm": true, ".iso": true, ".bin": true,
	".css": true, ".js": true, ".mjs": true, ".json": true, ".xml": true, ".rss": true, ".atom": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true, ".map": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true, ".csv": true,
}

func skippedFile(p string) bool {
	return skippedExt[strings.ToLower(path.Ext(p))]
}

// urlKey identifies a page for de-duplication: scheme, "www.", trailing
// slashes, fragments, and tracking parameters do not make a new page.
func urlKey(raw string) string {
	_, key, err := pipeline.NormalizeURL(raw)
	if err != nil {
		return raw
	}
	return key
}
