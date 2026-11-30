# Plewtus Search API Reference

Plewtus is an AI-agent metasearch API that aggregates search results across multiple search engines (DuckDuckGo, Bing, Yahoo), deduplicates destination URLs, removes off-topic results, ranks with Reciprocal Rank Fusion (RRF), and provides optional safe webpage content extraction.

---

## Base URL

```
http://localhost:8080
```

---

## Authentication & Usage Tiers

Plewtus supports two modes of access:

1. **Configurable Free Usage Tier (Default):**
   - Unauthenticated requests are allowed by default without requiring an API key.
   - Rate limits and daily quotas are tracked per client IP or API key. The backend uses the socket peer by default and only honors `X-Forwarded-For` when the socket peer matches `PLEWTUS_TRUSTED_PROXIES`.
   - Default: 10 requests per minute, 100 requests per UTC day.

2. **API Key Authentication:**
   - Clients supply an API key using either of the following headers:
     ```http
     Authorization: Bearer <api_key>
     ```
     or
     ```http
     X-API-Key: <api_key>
     ```
   - Valid keys unlock higher tier limits (e.g., Pro Tier: 60 req/min, 2000 req/day).
   - If `PLEWTUS_AUTH_REQUIRED=true` is configured, requests without a valid API key are rejected with `401 Unauthorized`.

---

## Response Headers

Every `/search` response includes usage and rate limit status headers. The `X-Quota-*` headers are left out when the caller's tier has no daily quota (`PLEWTUS_*_DAILY_QUOTA=0`).

| Header | Description |
|---|---|
| `X-RateLimit-Limit` | Maximum requests permitted per minute in the active tier |
| `X-RateLimit-Remaining` | Remaining request tokens in the current token bucket |
| `X-RateLimit-Reset` | Estimated seconds until the rate limit bucket completely refills |
| `X-Quota-Limit` | Daily request quota limit |
| `X-Quota-Remaining` | Remaining requests for the current UTC calendar day |
| `X-Quota-Reset` | Seconds until daily quota resets (00:00:00 UTC) |
| `Retry-After` | Included on `429 Too Many Requests`; specifies seconds to wait |

---

## Endpoints

### 1. `POST /search`

Executes federated search across multiple search engines with deduplication, relevance filtering, and consensus ranking.

How results are processed:

1. **Normalize & deduplicate** — redirect wrappers are unwrapped, tracking parameters and fragments stripped, and identical pages merged (keeping every engine and its position). The returned `url` is otherwise left as the engine reported it; scheme, `www.`, trailing slashes, index files, and parameter order are ignored only when deciding whether two results are the same page.
2. **Drop off-topic results** — results whose title/snippet do not cover the query (`relevance_rejected_count`) are removed. Matching ignores search operators (`-term`, `site:`, quotes) and common inflections ("laptops" matches "laptop"). If *nothing* matches, the candidates are kept so short or misspelled queries still get an answer.
3. **Discard poisoned engine responses** — search engines sometimes serve unrelated decoy pages to automated clients. An engine's whole page is discarded (`provider_discarded_count`), and the engine reported under `metadata.providers.failed`, when it is off-topic and either another engine returned on-topic results or the query has three or more terms that the page barely touches. Repeated discards open that engine's circuit breaker.
4. **Rank** — results are ordered by `ranking_score = normalized RRF × (0.98 + 0.02 × relevance_score)`. `score` is the raw RRF value (`Σ 1/(60 + position)` over engines); it is normalized against a result that every responding engine ranks first. Agreement between engines and their own ordering decide the ranking; relevance only separates results the engines rank equally.

#### Request Headers

```http
Content-Type: application/json
Authorization: Bearer <token>   # Optional (Free tier used if omitted)
```

#### Request Body (`SearchRequest`)

| Field | Type | Required | Default | Description |
|---|---|---|---|---|
| `query` | `string` | **Yes** | — | Search query to execute (at most 500 characters). |
| `limit` | `integer` | No | `10` | Max ranked results to return (max `50`). See *Result depth* below. |
| `offset` | `integer` | No | `0` | Offset for slicing results. `offset + limit` must be at most `50`. When `limit` is omitted it shrinks to fit the window. |
| `providers` | `[]string` | No | `["duckduckgo", "bing", "yahoo"]` | Search engines to query: `duckduckgo`, `bing`, `yahoo`, `marginalia`, `brave`, `qwant` (all three opt-in). Unknown names are rejected with `400`. Marginalia supports only the `year` freshness window and Qwant has no freshness filter; other windows report them as unsupported for that search. Brave usually needs `PLEWTUS_BRAVE_API_KEY` (its HTML page answers non-browser clients with a captcha). Qwant only serves some countries and is behind bot protection; when unavailable it appears in `providers.failed` with the reason. |
| `freshness` | `string` | No | `""` | Discovery recency: `"day"`, `"week"`, `"month"`, or `"year"`. |
| `include_domains` | `[]string` | No | `[]` | Only return results matching these hostnames/subdomains. At most 20; each must be a host name (letters, digits, `-`, `.`). A scheme, path, port, `www.` or `*.` prefix is ignored. |
| `exclude_domains` | `[]string` | No | `[]` | Exclude any results matching these hostnames/subdomains. Same rules as `include_domains`. |
| `country` | `string` | No | `""` | 2-letter ISO 3166-1 alpha-2 country code (e.g. `"us"`, `"gb"`). |
| `language` | `string` | No | `""` | 2-letter ISO 639-1 language code (e.g. `"en"`, `"de"`). |
| `extract` | `object` | No | `null` | Optional webpage content extraction configuration. |

#### `extract` Options

| Field | Type | Default | Description |
|---|---|---|---|
| `enabled` | `boolean` | `false` | When `true`, fetches and cleans content for top results. |
| `mode` | `string` | `"highlights"` | Format: `"markdown"` (fills `content.markdown`), `"highlights"` (fills `content.highlights`, falling back to `content.text`), `"text"` (fills `content.text`), or `"metadata"` (title/description/author/date). |
| `max_pages` | `integer` | `3` | Maximum number of top results to extract (max `10`). |
| `max_chars_per_page` | `integer` | `4000` | Maximum character length per extracted page (max `20000`). Longer pages are cut to the intro plus the passages most relevant to the query, in page order, with `[…]` marking omitted text; `content.truncated` and `content.total_chars` report this. PDFs are extracted too (first 150 pages, up to 15 MB, up to 20 s each) when the server has `pdftotext` (poppler-utils). |

**Result depth.** Each engine returns roughly 7–10 results per page. For windows (`offset + limit`) deeper than 10, every engine fetches further pages, up to three. That is slower (pages are fetched one after another) and best-effort: three engines typically yield 30–45 unique results, so deep pages can come back short. `metadata.stats.deduped_count` is the number of unique results available for the query.

**Stable pagination.** While the query's results are cached, pages never overlap or skip results. Each query's whole ranked list is cached per depth (1, 2 or 3 engine pages), independent of `offset`, `limit` and `extract`, and every page is cut from it. When a deeper page needs more engine pages, the earlier results keep their order and positions, and the results the deeper fetch adds are appended after them in its own order. So `ranking_score` decreases within that ordering but can rise again across the point where new results were appended. Pages served from a cached list have `metadata.cached: true`.

**Caching.** Responses are cached for `PLEWTUS_CACHE_TTL_SECONDS`. A response in which any engine failed is cached for at most one minute, and so is the ranked list behind it.

Request bodies are limited to 1 MiB and must contain exactly one JSON value. Search-engine HTML responses are capped at 4 MiB. Usage counters and the frontend proxy limiter are process-local in-memory guards; use a shared gateway/store for limits that must span replicas or survive restarts.

---

#### Response Body (`SearchResponse`)

```json
{
  "query": "golang concurrency patterns",
  "results": [
    {
      "id": "res_1",
      "title": "Go Concurrency Patterns: Pipelines and cancellation",
      "url": "https://go.dev/blog/pipelines",
      "snippet": "Go Concurrency Patterns (video) presents the basics of Go's concurrency primitives...",
      "rank": 1,
      "score": 0.049180,
      "relevance_score": 1.0,
      "ranking_score": 1.0,
      "engines": [
        { "name": "duckduckgo", "position": 1 },
        { "name": "bing", "position": 1 },
        { "name": "yahoo", "position": 1 }
      ],
      "published_date": "2014-03-13",
      "content": {
        "markdown": "# Go Concurrency Patterns: Pipelines and cancellation\n\n...",
        "extracted_at": "2026-11-03T10:00:00Z"
      }
    }
  ],
  "metadata": {
    "total_results": 1,
    "took_ms": 1150,
    "providers": {
      "queried": ["duckduckgo", "bing", "yahoo"],
      "successful": ["duckduckgo", "bing", "yahoo"],
      "failed": [],
      "timing_ms": {"duckduckgo": 420, "bing": 510, "yahoo": 630}
    },
    "stats": {
      "raw_count": 6,
      "deduped_count": 4,
      "relevance_rejected_count": 0,
      "domain_rejected_count": 0,
      "invalid_url_count": 0,
      "duplicate_count": 2,
      "provider_discarded_count": 0
    },
    "timestamp": "2026-11-03T10:00:00Z"
  }
}
```

Notes on optional fields:

- `metadata.filters` appears only when a filter or an offset was applied, and echoes it.
- `metadata.cached` appears (as `true`) only when the response came from the cache.
- `metadata.total_results` is the number of results in this response; `stats.deduped_count` is the number available. `raw_count` equals `deduped_count` plus the five rejection and merge counters, except after a deeper page extended an earlier list (see *Stable pagination*): the stats then describe the deeper fetch, and `deduped_count` also counts earlier results it did not return again.
- `published_date` is `YYYY-MM-DD` whichever engine or page supplied it ("Mar 13, 2014", "19 August 2026" and ISO timestamps are converted; "3 days ago" is resolved when the search runs). A date that cannot be read is passed through unchanged.
- `content_error` appears on a result when extraction was attempted for it but produced no content, with the reason (blocked address, non-HTML page, timeout).

---

### 2. `POST /scrape`

Reads one page whole and returns it as Markdown with its metadata, the way a reader sees it. Unlike extraction in `/search` (which keeps the one article that answers the query), nothing is cut down to a container or a query: feature grids, cards, testimonials, link lists and data tables all stay. Only site chrome and overlays are removed: `<header>`/`<footer>` outside the article, `<nav>`, `<aside>`, scripts and styles, cookie banners and modals, short decorative `aria-hidden` elements, language menus, and footnote "jump back up" links. Logos keep their names (an SVG's `<title>`), data tables keep their captions and links, and tables used only for page layout become plain lines. Charged as one request.

```bash
curl -sS http://localhost:8080/scrape -H 'Content-Type: application/json' -d '{"url": "https://github.com"}'
```

```json
{
  "markdown": "Skip to content\n\n…\n\n# Software still starts with you\n\n…\n\n## Featured repositories\n\n[facebookresearch / faiss A library for efficient similarity search …](https://github.com/facebookresearch/faiss)\n…",
  "metadata": {
    "title": "GitHub · Change is constant. GitHub keeps you ahead. · GitHub",
    "language": "en",
    "favicon": "https://github.githubassets.com/favicons/favicon.png",
    "image": "https://images.ctfassets.net/8aevphvgewt8/76epZKB2wF998m4e4bLLXn/c505f20b00ec70b88b1be5aec42c4be4/OG_image.jpg",
    "site_name": "GitHub",
    "source_url": "https://github.com",
    "url": "https://github.com",
    "status_code": 200,
    "content_type": "text/html",
    "depth": 0,
    "tags": { "og:title": "…", "twitter:card": "summary_large_image" },
    "scraped_at": "2026-11-30T15:20:11Z",
    "total_chars": 6123
  }
}
```

| Field | Type | Default | Description |
|---|---|---|---|
| `url` | string | **required** | Page to read; `https://` is assumed without a scheme. |
| `formats` | array | `["markdown"]` | Any of `markdown`, `text`, `links` (every link on the page as an absolute URL). |
| `max_chars` | integer | `500000` | Cap on markdown and text; `truncated` is set when the page was longer. |

Errors: `400` for invalid options or a URL that is not public HTTP(S); `502 scrape_failed` when the page cannot be read (the message gives the reason, e.g. `upstream server responded with status 403 Forbidden`). A page that draws its content with JavaScript returns `200` with little text and a `warning`: Plewtus reads HTML and does not run a browser. The warning appears only when the page has almost no text *and* looks like a script-driven app (it loads scripts and is large, or has an empty app mount point such as `#root` or `#__next`, or a "enable JavaScript" notice); a short static page such as example.com gets none.

---

### 3. Crawling: `POST /crawl`, `GET /crawl/{id}`, `DELETE /crawl/{id}`

Reads a website, or one section of it: the crawl starts at `url`, follows links breadth first (and the site's sitemap), and reads every page it reaches the way `POST /scrape` does. It runs in the background: `POST /crawl` answers `202` with an ID at once, and you poll `GET /crawl/{id}` for progress and pages.

What a crawl visits:

- Only the start site (`www.` ignored), and by default only pages **under the start URL's path**: `https://go.dev/doc/` covers `/doc/…`, not `/blog/`. Set `entire_site: true` to follow links anywhere on the site, `allow_subdomains: true` to include subdomains.
- Pages that robots.txt allows (the `*` group, or a group naming `plewtus`). A Crawl-delay is honoured up to 5 s. A start URL that robots.txt forbids fails the crawl.
- Never private or local addresses, on any page or redirect (the same SSRF guard as extraction), and never obvious non-pages (images, archives, scripts, office files). PDFs are read.
- Two URLs for the same page (redirects, tracking parameters, trailing slashes) count once.

Pages whose content is drawn by JavaScript come back with little text and a `warning`; Plewtus does not run a browser.

#### `POST /crawl` body (`CrawlRequest`)

| Field | Type | Default | Description |
|---|---|---|---|
| `url` | string | **required** | Page to start from; `https://` is assumed without a scheme. |
| `limit` | integer | `10` | Most pages to return, failed pages included. Capped per tier: `PLEWTUS_CRAWL_FREE_MAX_PAGES` (25) for anonymous and free callers, `PLEWTUS_CRAWL_MAX_PAGES` (100) for pro keys. The response says which limit applies. |
| `max_depth` | integer | `3` | Links away from the start page (max 10). |
| `include_paths` / `exclude_paths` | array of regex | – | RE2 patterns matched against each URL's path and query, e.g. `["^/docs/"]`, `["/changelog/"]` (20 each). |
| `entire_site` | boolean | `false` | Follow links outside the start path. |
| `allow_subdomains` | boolean | `false` | Follow links to subdomains. |
| `ignore_sitemap` | boolean | `false` | Discover pages only through links. |
| `formats` | array | `["markdown"]` | Any of `markdown`, `text`, `links` (every link on the page as an absolute URL). |
| `max_chars_per_page` | integer | `100000` | Cap on each page's markdown and text (max 500000). |

Responses: `202` with `{"id", "status": "scraping", "url": "/crawl/{id}", "limit"}` and a `Location` header; `400` for invalid options or a non-public URL; `409 crawl_in_progress` when the caller already has a crawl running (one per API key or IP); `503 crawler_busy` with `Retry-After` when the server is running `PLEWTUS_CRAWL_MAX_JOBS` crawls; `401`/`429` as for `/search`. Starting a crawl is charged as one request.

#### `GET /crawl/{id}?skip=0&limit=25`

Not charged. Returns the job and a window of its pages, in the order they finished:

```json
{
  "id": "abe83ff161742779f6f4cff786647dab",
  "status": "completed",
  "url": "https://go.dev/doc/",
  "limit": 10,
  "completed": 10,
  "failed": 0,
  "discovered": 98,
  "created_at": "2026-11-30T14:48:43Z",
  "finished_at": "2026-11-30T14:48:47Z",
  "expires_at": "2026-11-30T15:48:47Z",
  "data": [
    {
      "markdown": "# Download and install\n\nDownload and install Go quickly with the steps described here. …",
      "metadata": {
        "title": "Download and install - The Go Programming Language",
        "language": "en",
        "canonical_url": "https://go.dev/doc/install",
        "favicon": "https://go.dev/images/favicon-gopher.png",
        "image": "https://go.dev/doc/gopher/gopher5logo.jpg",
        "source_url": "https://go.dev/doc/install",
        "url": "https://go.dev/doc/install",
        "status_code": 200,
        "content_type": "text/html",
        "depth": 1,
        "tags": { "og:title": "Download and install - The Go Programming Language", "twitter:site": "@golang" },
        "scraped_at": "2026-11-30T14:44:13Z",
        "total_chars": 3466
      }
    }
  ],
  "next": 1
}
```

- `status` is `scraping`, `completed`, `failed` (with `error`, e.g. robots.txt forbids the start URL) or `cancelled`. A crawl that reaches `PLEWTUS_CRAWL_TIMEOUT_SECONDS` ends `completed` with an `error` saying so.
- `next` is the `skip` for the next window when more pages are already available; `limit` takes at most 100.
- A failed page has `error` (and `metadata.status_code` for HTTP errors) instead of content; `truncated` marks a page cut to `max_chars_per_page`; `warning` marks a page with almost no text in its HTML.
- Results are kept in memory for `PLEWTUS_CRAWL_JOB_TTL_SECONDS` (one hour) after the crawl ends, and are lost when the server restarts.

#### `DELETE /crawl/{id}`

Cancels a running crawl; the pages already finished stay retrievable. Returns the job's status.

---

### 4. `POST /map`

Lists a site's URLs without reading them: the sitemaps (robots.txt `Sitemap:` lines, else `/sitemap.xml`, gzipped or not, following sitemap indexes) plus the links on the start page, keeping same-site URLs that robots.txt allows. Charged as one request.

```bash
curl -sS http://localhost:8080/map -H 'Content-Type: application/json' \
  -d '{"url": "https://nextjs.org", "search": "routing", "limit": 5}'
```

```json
{
  "url": "https://nextjs.org",
  "links": [
    "https://nextjs.org/docs/pages/building-your-application/routing/api-routes",
    "https://nextjs.org/docs/pages/building-your-application/routing/dynamic-routes"
  ],
  "took_ms": 472
}
```

Fields: `url` (required), `search` (keep URLs containing one of its words, best matches first), `limit` (default 100, max 5000), `allow_subdomains`, `ignore_sitemap`. A site without a sitemap only yields its start page's links.

---

### 5. `POST /mcp`

The MCP tools (`search`, `extract`, `scrape`, `crawl`, `map`) over MCP's Streamable HTTP transport (JSON-RPC 2.0 in the request body, `application/json` responses), for MCP clients that connect by URL. Enabled by default (`PLEWTUS_MCP_HTTP_ENABLED`); it has its own auth setting and tool-call limits. See [MCP.md](MCP.md#remote-server-streamable-http-no-install).

---

### 6. `GET /health` & `GET /healthz`

Health check probes for monitoring systems, load balancers, and orchestrators.

#### Response

```json
{
  "status": "ok",
  "version": "0.1.0",
  "commit": "4f509bb28980",
  "uptime_seconds": 345.12,
  "timestamp": "2026-11-03T10:00:00Z"
}
```

---

## Error Handling

Standardized JSON error responses are returned on failures:

```json
{
  "error": "rate_limit_exceeded",
  "message": "rate limit exceeded: limit 10 req/min for tier 'free' (retry in 12s)",
  "code": 429
}
```

| HTTP Status | Error Token | Cause |
|---|---|---|
| `400 Bad Request` | `invalid_json` | Malformed JSON in request payload |
| `400 Bad Request` | `validation_error` | Missing or overlong query, invalid ISO codes, unknown provider, invalid extract mode, or more than 20 / malformed domain filters |
| `401 Unauthorized` | `unauthorized` | Missing API key when `PLEWTUS_AUTH_REQUIRED=true`, or invalid key |
| `404 Not Found` | `not_found` | Unknown endpoint |
| `405 Method Not Allowed` | `method_not_allowed` | Wrong HTTP method for the endpoint |
| `408 Request Timeout` | `request_cancelled` | The client cancelled the request |
| `429 Too Many Requests` | `rate_limit_exceeded` | Token bucket exhausted; check `Retry-After` header |
| `429 Too Many Requests` | `quota_exceeded` | Daily request quota reached; resets at 00:00:00 UTC |
| `500 Internal Error` | `search_error` | All providers failed, or an unexpected downstream failure |
| `504 Gateway Timeout` | `request_timeout` | The search exceeded its time budget |

Malformed or invalid requests are rejected before rate limits and quotas are charged; authentication is checked first.

---

## Example Requests

### 1. Simple Search
```bash
curl -X POST http://localhost:8080/search \
  -H "Content-Type: application/json" \
  -d '{"query": "kubernetes best practices", "limit": 5}'
```

### 2. Domain Whitelisting with Recency
```bash
curl -X POST http://localhost:8080/search \
  -H "Content-Type: application/json" \
  -d '{
    "query": "transformer architectures",
    "freshness": "month",
    "include_domains": ["arxiv.org", "paperswithcode.com"],
    "limit": 5
  }'
```

### 3. Search with AI Markdown Extraction
```bash
curl -X POST http://localhost:8080/search \
  -H "Content-Type: application/json" \
  -d '{
    "query": "go standard library net/http",
    "limit": 3,
    "extract": {
      "enabled": true,
      "mode": "markdown",
      "max_pages": 3,
      "max_chars_per_page": 5000
    }
  }'
```

### 4. Authenticated Request with Pro API Key
```bash
curl -X POST http://localhost:8080/search \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer pro-api-key" \
  -d '{"query": "distributed consensus algorithms"}'
```
