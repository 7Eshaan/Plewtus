# Plewtus Configuration Reference

Plewtus is configured via environment variables. Sane defaults are provided so the service operates out of the box with zero required configuration.

For local development, Plewtus also reads an optional `.env` file from the working directory (or the path in `PLEWTUS_ENV_FILE`). Values from the real environment always take precedence, and container images exclude `.env` files.

**Startup checks.** A value that cannot be used (not a number, below its minimum, an invalid port, a boolean other than `true/false/1/0/yes/no/on/off`, an unknown log level, a malformed `PLEWTUS_TRUSTED_PROXIES` entry, an unknown key tier) falls back to its default and is logged as a warning that names the variable. API keys copied from this repository's examples (such as `pro_live_agent123` or `free_demo_key`) are logged as a `SECURITY` warning, since anyone can use them. An unknown engine in `PLEWTUS_DEFAULT_PROVIDERS` is logged as an error, because every search that uses the defaults would be rejected.

**Build metadata.** `/health`, the MCP server and `plewtus version` report `version` (`dev` unless set; release builds take it from the git tag) and, when known, `commit`. Set them at build time with `-ldflags "-X plewtus/internal/config.Version=1.2.3 -X plewtus/internal/config.commit=<sha>"` (the Dockerfile takes `VERSION` and `COMMIT` build args, and docker compose passes `PLEWTUS_COMMIT`). Otherwise the git revision embedded by `go build` is used, then `PLEWTUS_COMMIT` or Render's `RENDER_GIT_COMMIT` from the environment.

---

## Environment Variables

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_HOST` (or `HOST`) | `string` | `127.0.0.1` | IP interface to bind the HTTP server. The default accepts connections from this machine only; set `0.0.0.0` to serve the network (the Docker image already does). |
| `PLEWTUS_PORT` | `integer` | `8080` | Port to listen on. |
| `PLEWTUS_ENV` | `string` | `development` | Environment mode (`development` or `production`). In production, logs format as JSON. |
| `PLEWTUS_LOG_LEVEL` | `string` | `info` | Logging verbosity (`debug`, `info`, `warn`, `error`). |
| `PLEWTUS_DEFAULT_PROVIDERS` | `string` | `duckduckgo,bing,yahoo` | Comma-separated list of active providers queried by default. Available: `duckduckgo`, `bing`, `yahoo`, `marginalia`, `brave`, `qwant`. |
| `PLEWTUS_MARGINALIA_API_KEY` | `string` | `public` | Key for the Marginalia Search API. `public` is shared and heavily rate limited; free personal keys are available from Marginalia. Free-key results are CC-BY-NC-SA 4.0. |
| `PLEWTUS_BRAVE_API_KEY` | `string` | `""` | Key for Brave's official Search API. When set, the `brave` provider uses the API (billed per request after Brave's monthly credit). When empty it reads the public HTML results page, which Brave usually answers with a captcha for non-browser clients; that is reported as a failed engine, not worked around. |
| `PLEWTUS_DEFAULT_TIMEOUT_MS` | `integer` | `6000` | Per-provider scrape timeout in milliseconds (default 6s). |
| `PLEWTUS_EXTRACT_TIMEOUT_MS` | `integer` | `8000` | Time budget for the page-extraction stage of a search. A single page fetch is capped at the smaller of this value and 5 seconds, so one slow site cannot hold back the others. The HTTP server's write timeout grows with this value and `PLEWTUS_DEFAULT_TIMEOUT_MS` (at least 30 s), so a long budget never cuts a finished response off. |
| `PLEWTUS_STRAGGLER_GRACE_MS` | `integer` | `1500` | When three or more engines are queried and all but one have returned results, how long to keep waiting for the last one before answering without it. It bounds tail latency when one engine hangs; `0` always waits for the full timeout. A cut-off engine is listed under `providers.failed` and does not count against its circuit breaker. |
| `PLEWTUS_TRUSTED_PROXIES` | `string` | `""` | Comma-separated IP addresses/CIDRs allowed to supply `X-Forwarded-For`. When empty, forwarded headers are ignored and the socket peer identifies anonymous callers. |
| `PLEWTUS_DEFAULT_LIMIT` | `integer` | `10` | Default results count when `limit` is omitted. |
| `PLEWTUS_MAX_LIMIT` | `integer` | `50` | Maximum allowed results limit in a single request (capped at the 50-result window). |
| `PLEWTUS_USER_AGENT` | `string` | Standard Chrome User-Agent | Polite desktop User-Agent string sent to search engines and extraction targets. |

---

## Caching Configuration

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_CACHE_ENABLED` | `boolean` | `true` | Enables in-memory LRU search response cache. |
| `PLEWTUS_CACHE_TTL_SECONDS` | `integer` | `600` | Time-to-live for cached search results in seconds (default 10 minutes). |
| `PLEWTUS_CACHE_MAX_ENTRIES` | `integer` | `1000` | Maximum number of cached queries before LRU eviction. |

---

## Usage Management & Authentication

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_AUTH_REQUIRED` | `boolean` | `false` | When `true`, requests without a registered API key are rejected (`401 Unauthorized`). |
| `PLEWTUS_API_KEYS` | `string` | `""` | Comma-separated list of valid API keys. Can specify tier mapping (e.g. `key1:pro,key2:free`). Untagged keys default to `pro`. |
| `PLEWTUS_FREE_TIER_RATE_LIMIT` | `integer` | `10` | Requests allowed per minute for anonymous clients and free tier keys. |
| `PLEWTUS_FREE_TIER_DAILY_QUOTA` | `integer` | `100` | Requests allowed per UTC calendar day for the free tier (0 = unlimited; responses then carry no `X-Quota-*` headers). |
| `PLEWTUS_PRO_TIER_RATE_LIMIT` | `integer` | `60` | Requests allowed per minute for pro tier API keys. |
| `PLEWTUS_PRO_TIER_DAILY_QUOTA` | `integer` | `2000` | Requests allowed per UTC calendar day for pro tier keys (0 = unlimited). |

---

## MCP over HTTP (`/mcp`)

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_MCP_HTTP_ENABLED` | `boolean` | `true` | Serve the MCP tools over Streamable HTTP at `POST /mcp`, so MCP clients can connect by URL. See [MCP.md](MCP.md#remote-server-streamable-http-no-install). |
| `PLEWTUS_MCP_AUTH_REQUIRED` | `boolean` | value of `PLEWTUS_AUTH_REQUIRED` | When `true`, `/mcp` requests without a valid API key are rejected (`401`). Set `false` to open a public demo endpoint while `/search` stays locked. |
| `PLEWTUS_MCP_FREE_RATE_LIMIT` | `integer` | `5` | Tool calls per minute for anonymous and free-tier callers on `/mcp` (counted separately from `/search`; pro keys use `PLEWTUS_PRO_TIER_RATE_LIMIT`). |
| `PLEWTUS_MCP_FREE_DAILY_QUOTA` | `integer` | `50` | Tool calls per UTC day for anonymous and free-tier callers on `/mcp` (0 = unlimited; pro keys use `PLEWTUS_PRO_TIER_DAILY_QUOTA`). |
| `PLEWTUS_MCP_ALLOWED_ORIGINS` | `string` | `""` | Comma-separated browser origins (`https://example.com`) allowed to call `/mcp`; `*` allows any. Requests without an `Origin` header (non-browser MCP clients) are always allowed; others are refused with `403`. |

---

## Scraping & Crawling (`/scrape`, `/crawl`, `/map`)

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_CRAWL_ENABLED` | `boolean` | `true` | Serve `POST /scrape`, `POST /crawl`, `GET`/`DELETE /crawl/{id}` and `POST /map`, and add the `scrape`, `crawl` and `map` MCP tools. See [API.md](API.md#3-crawling-post-crawl-get-crawlid-delete-crawlid). |
| `PLEWTUS_CRAWL_MAX_PAGES` | `integer` | `100` | Most pages one crawl may return for pro API keys. |
| `PLEWTUS_CRAWL_FREE_MAX_PAGES` | `integer` | `25` | Most pages one crawl may return for anonymous and free-tier callers (and one HTTP MCP `crawl` call, at most 10). |
| `PLEWTUS_CRAWL_MAX_JOBS` | `integer` | `2` | Crawls running at once on this server; more get `503 crawler_busy`. Each caller (API key or IP) may also run only one at a time. |
| `PLEWTUS_CRAWL_CONCURRENCY` | `integer` | `2` | Pages one crawl fetches at once (robots.txt `Crawl-delay` is honoured up to 5 s). |
| `PLEWTUS_CRAWL_TIMEOUT_SECONDS` | `integer` | `600` | Longest a crawl may run; it then ends with the pages finished so far. |
| `PLEWTUS_CRAWL_JOB_TTL_SECONDS` | `integer` | `3600` | How long a finished crawl's results stay retrievable. Results live in memory and are lost on restart. |

---

## Reliability & Circuit Breaking

| Variable | Type | Default | Description |
|---|---|---|---|
| `PLEWTUS_CIRCUIT_BREAKER_THRESHOLD` | `integer` | `3` | Consecutive failures required to trip a search engine's circuit breaker to `Open`. Errors, captchas, and responses discarded as off-topic all count. |
| `PLEWTUS_CIRCUIT_BREAKER_COOLDOWN_MS` | `integer` | `30000` | Cooldown in milliseconds (default 30s) before an open breaker allows a trial probe. |

When every requested engine's breaker is open, up to two healthy stand-ins are queried instead, in this order: the engines in `PLEWTUS_DEFAULT_PROVIDERS`, then Marginalia, then Brave only when `PLEWTUS_BRAVE_API_KEY` is set. Qwant is never used as a stand-in because it only serves some countries.

---

## Example `.env` File

```bash
# Server settings
PLEWTUS_HOST=0.0.0.0
PLEWTUS_PORT=8080
PLEWTUS_ENV=production
PLEWTUS_LOG_LEVEL=info

# Providers & Timeouts
PLEWTUS_DEFAULT_PROVIDERS=duckduckgo,bing,yahoo
PLEWTUS_DEFAULT_TIMEOUT_MS=6000
PLEWTUS_EXTRACT_TIMEOUT_MS=8000
PLEWTUS_STRAGGLER_GRACE_MS=1500
PLEWTUS_TRUSTED_PROXIES=10.0.0.0/8
PLEWTUS_DEFAULT_LIMIT=10
PLEWTUS_MAX_LIMIT=50

# Caching
PLEWTUS_CACHE_ENABLED=true
PLEWTUS_CACHE_TTL_SECONDS=600
PLEWTUS_CACHE_MAX_ENTRIES=2000

# Authentication & Rate Limiting
PLEWTUS_AUTH_REQUIRED=false
PLEWTUS_API_KEYS=sk_live_agent123:pro,sk_test_free456:free
PLEWTUS_FREE_TIER_RATE_LIMIT=10
PLEWTUS_FREE_TIER_DAILY_QUOTA=100
PLEWTUS_PRO_TIER_RATE_LIMIT=60
PLEWTUS_PRO_TIER_DAILY_QUOTA=2000

# Circuit Breakers
PLEWTUS_CIRCUIT_BREAKER_THRESHOLD=3
PLEWTUS_CIRCUIT_BREAKER_COOLDOWN_MS=30000
```
