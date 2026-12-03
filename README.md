<div align="center">

# Plewtus

### Federated Metasearch & Extraction Engine for AI Agents

**Zero search API keys required.** Query multiple search engines concurrently, deduplicate URLs, rank results with Reciprocal Rank Fusion (RRF), safely extract full page content into LLM-ready Markdown, and connect directly to AI agents via the Model Context Protocol (MCP).

<p align="center">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="Next.js" src="https://img.shields.io/badge/Next.js-16-black?style=flat-square&logo=next.js">
  <img alt="React" src="https://img.shields.io/badge/React-19-61DAFB?style=flat-square&logo=react&logoColor=black">
  <img alt="Protocol" src="https://img.shields.io/badge/MCP-Protocol-8A2BE2?style=flat-square">
  <img alt="Docker" src="https://img.shields.io/badge/Docker-Ready-2496ED?style=flat-square&logo=docker&logoColor=white">
  <img alt="License" src="https://img.shields.io/badge/License-MIT-blue?style=flat-square">
</p>

[Quickstart](#quickstart) • [Architecture](#architecture) • [MCP Integration](#model-context-protocol-mcp-integration) • [Search & Extraction](#search--page-extraction) • [Configuration](#configuration-reference)

</div>

---

## Key Capabilities

- **Zero Search API Keys Required** — Built-in scrapers for DuckDuckGo, Bing, and Yahoo (queried by default) that detect and report captchas and decoy pages instead of failing silently. Opt-in engines: Marginalia (official API), Brave (official API with `PLEWTUS_BRAVE_API_KEY`, otherwise its HTML page) and Qwant (JSON API, some countries only).
- **Concurrent Search** — Fan-out queries across all providers in parallel (typically 1–2.5 s uncached, milliseconds from cache) with per-engine timeouts, circuit breakers, a cut-off for one hung engine, and graceful fallback.
- **Consensus ranking** — Deduplicates by canonical URL, removes off-topic results (including decoy result pages some engines serve to bots), then ranks with Reciprocal Rank Fusion ($k=60$): agreement between engines decides the order, and query relevance only separates near-ties.
- **On-The-Fly Web Extraction** — Automatically strips boilerplate, adverts, and scripts, converting target web pages into clean Markdown, Highlights, or plain text.
- **Whole-Page Scraping & Crawling** — Give it a URL and get the whole page as Markdown with its metadata; or crawl a site (following links and the sitemap, obeying robots.txt) as a background job, or list its URLs.
- **Native Model Context Protocol (MCP)** — Connect Claude, Cursor, Antigravity and other MCP clients to a running server by URL (Streamable HTTP at `/mcp`, nothing to install), or run it locally over stdio with `npx -y plewtus@1 mcp` for ChatGPT Desktop, OpenAI Codex CLI, Claude Desktop, Cursor, Google Antigravity, and local LLM harnesses such as Ollama.
- **Production-Grade Reliability** — Full SSRF protection (loopback and private IP blocking), thread-safe in-memory TTL caching, token bucket rate limits, and zero external database dependencies.

---

## Architecture

```mermaid
flowchart TD
    subgraph Clients["Clients & AI Agents"]
        Agent["AI Agent (ChatGPT / Codex / Claude / Cursor / DSH)"]
        Playground["Next.js Web Playground (Port 3000)"]
        APIClient["Direct REST Client (cURL / SDK)"]
    end

    subgraph PlewtusEngine["Plewtus Core Engine (Go · Port 8080)"]
        Router{"Protocol Gateway"}
        Cache[("In-Memory TTL Cache")]
        Breakers["Circuit Breakers & Concurrency Limiters"]
        
        subgraph Providers["Concurrent Search Providers"]
            DDG["DuckDuckGo Scraper"]
            Bing["Bing Scraper"]
            Yahoo["Yahoo Scraper"]
            OptIn["Opt-in: Marginalia · Brave · Qwant"]
        end

        Fusion["URL Deduplication & Reciprocal Rank Fusion (RRF)"]
        
        subgraph Extractor["Safe Content Extractor"]
            SSRF["SSRF & Private IP Guard"]
            Sanitize["HTML Sanitizer & Readability Engine"]
            Formatter["Markdown / Highlights Formatter"]
        end
    end

    Agent -- "MCP (stdio or HTTP /mcp)" --> Router
    Playground -- "REST Proxy" --> Router
    APIClient -- "POST /search" --> Router

    Router <--> Cache
    Router --> Breakers
    Breakers --> DDG & Bing & Yahoo & OptIn
    DDG & Bing & Yahoo & OptIn --> Fusion
    Fusion --> SSRF --> Sanitize --> Formatter
    Formatter --> Router
```

---

## Quickstart

### Install

| Route | Command | Gives you |
| :--- | :--- | :--- |
| **npx** (Node 18+) | `npx -y plewtus@1 mcp` | The MCP server for any stdio MCP client, nothing else to install |
| **Homebrew** (macOS, Linux) | `brew install 7eshaan/tap/plewtus` | The `plewtus` binary, plus Poppler for reading PDFs |
| **Docker** | `docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/7eshaan/plewtus:1` | The HTTP API and remote MCP endpoint on port 8080 |
| **Binary** | [GitHub Releases](https://github.com/7Eshaan/Plewtus/releases) | Archives for macOS, Linux (x64, arm64) and Windows (x64), with `checksums.txt` |

The `plewtus` binary has three commands: `plewtus serve` (the default) runs the HTTP API, `plewtus mcp` runs the MCP server over stdio, and `plewtus version` prints the version. Reading PDFs needs Poppler's `pdftotext` on the `PATH` (Homebrew and the Docker image include it).

When run directly, the server listens on `127.0.0.1` (this machine only); set `PLEWTUS_HOST=0.0.0.0` to serve the network. The Docker image already listens on all interfaces.

### Option 1: Docker Compose with the published images (Recommended)

Run the full stack (Go Search API + Next.js Playground) without cloning:

```bash
curl -fsSLO https://raw.githubusercontent.com/7Eshaan/Plewtus/main/docker-compose.ghcr.yml
echo "PLEWTUS_API_KEY=$(openssl rand -hex 32)" > .env
docker compose -f docker-compose.ghcr.yml up -d
```

| Service | Address | Description |
| :--- | :--- | :--- |
| **Playground UI** | [http://localhost:3000](http://localhost:3000) | Interactive web interface with live JSON inspector |
| **Search API** | [http://localhost:8080](http://localhost:8080) | High-performance Go REST API |
| **Health Check** | [http://localhost:8080/healthz](http://localhost:8080/healthz) | Liveness and readiness probe |

The ports are published on `127.0.0.1`; set `PLEWTUS_BIND=0.0.0.0` in `.env` to serve other machines.

### Option 2: Docker Compose from a clone

Builds the images from source:

```bash
git clone https://github.com/7Eshaan/Plewtus.git
cd Plewtus
cp .env.example .env         # then set PLEWTUS_API_KEY to a long random key
docker compose up --build -d
```

---

### Option 3: Native Binary / Local Development

```bash
# Run backend (reads backend/.env if present; real env vars take precedence)
cd backend
cp .env.example .env         # defines the demo API key the frontend uses
go run ./cmd/plewtus serve   # or just: go run ./cmd/plewtus

# In another terminal, run frontend
cd frontend
cp .env.example .env.local   # points at http://localhost:8080 with the same demo key
npm install
npm run dev
```

The frontend authenticates to the backend with `PLEWTUS_API_KEY`, which must appear in the backend's `PLEWTUS_API_KEYS`; the two example files are already paired. Their demo key is public: use it on your own machine only.

---

## Model Context Protocol (MCP) Integration

Plewtus includes a native [Model Context Protocol](https://modelcontextprotocol.io/) server, turning Plewtus into a private real-time search engine for any LLM. Use it remotely by URL, or run it locally over stdio. It is built on the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk), so it speaks every protocol revision (`2024-11-05` through `2026-07-28`).

### Remote: connect by URL (no install)

The HTTP server also serves the MCP tools at `POST /mcp` (Streamable HTTP):

```bash
# Claude Code
claude mcp add --transport http plewtus https://your-plewtus-host/mcp
```

- **Cursor:** add `{ "mcpServers": { "plewtus": { "url": "https://your-plewtus-host/mcp" } } }` to `.cursor/mcp.json`.
- **Google Antigravity:** add `{ "mcpServers": { "plewtus": { "serverUrl": "https://your-plewtus-host/mcp" } } }` to `~/.gemini/config/mcp_config.json`.
- **Claude (web or desktop):** Settings → Connectors → Add custom connector, and paste the URL.

Anonymous tool calls are rate limited (5 per minute and 50 per day per client by default); API keys work as for `/search`. If `PLEWTUS_AUTH_REQUIRED=true`, `/mcp` needs a key too unless `PLEWTUS_MCP_AUTH_REQUIRED=false`. See [backend/docs/MCP.md](backend/docs/MCP.md#remote-server-streamable-http-no-install).

### Local: run it with npx

Every client below launches `npx -y plewtus@1 mcp`, which downloads the prebuilt binary for your platform on first use (Node 18+). `@1` keeps you on the newest 1.x release. If you installed with Homebrew or downloaded a binary, use `plewtus` as the command and `["mcp"]` as the arguments instead; with Docker, `docker` and `["run", "-i", "--rm", "ghcr.io/7eshaan/plewtus:1", "mcp"]`.

> On Windows, clients that cannot start `npx` directly need `"command": "cmd"` and `"args": ["/c", "npx", "-y", "plewtus@1", "mcp"]`.

### 1. Claude Code
```bash
claude mcp add plewtus -- npx -y plewtus@1 mcp
```

### 2. ChatGPT Desktop (GUI)
Under **Settings → MCP Servers → Connect to a custom MCP**:
- **Name:** `plewtus`
- **Type:** `STDIO`
- **Command to launch:** `npx -y plewtus@1 mcp`

### 3. OpenAI Codex / ChatGPT CLI (`~/.codex/config.toml`)
Add to `~/.codex/config.toml`:
```toml
[mcp_servers.plewtus]
enabled = true
command = "npx"
args = ["-y", "plewtus@1", "mcp"]

[mcp_servers.plewtus.env]
PLEWTUS_CACHE_ENABLED = "true"
PLEWTUS_CACHE_TTL_SECONDS = "600"
```

### 4. Claude Desktop
Add to your `claude_desktop_config.json`:
```json
{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"],
      "env": {
        "PLEWTUS_CACHE_ENABLED": "true",
        "PLEWTUS_CACHE_TTL_SECONDS": "600"
      }
    }
  }
}
```

### 5. Cursor / VS Code
Add to your workspace `.cursor/mcp.json` or MCP Extension config:
```json
{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"]
    }
  }
}
```

### 6. Google Antigravity (`mcp_config.json`)
Add to `~/.gemini/config/mcp_config.json` for every project, or to `.agents/mcp_config.json` in one workspace. The Antigravity app, IDE and CLI share these files. In the IDE, open it from the **…** menu at the top of the agent panel → **MCP Servers** → **Manage MCP Servers** → **View raw config**.
```json
{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"],
      "env": {
        "PLEWTUS_CACHE_ENABLED": "true",
        "PLEWTUS_CACHE_TTL_SECONDS": "600"
      }
    }
  }
}
```
To use a running server instead, replace `command`, `args` and `env` with `"serverUrl": "https://your-plewtus-host/mcp"` (add `"headers": { "Authorization": "Bearer YOUR_API_KEY" }` if the endpoint needs a key). Restart the server from the MCP Servers list after editing. Antigravity loads MCP tools lazily by default and asks before running one unless you allow it.

### From source

To run your own build, `cd backend && go build -o bin/plewtus ./cmd/plewtus`, then use `/absolute/path/to/Plewtus/backend/bin/plewtus` as the command with `["mcp"]` as the arguments. Rebuild after pulling changes: MCP clients launch the binary, not the source.

### Available MCP Tools
- **`search`**: Multi-engine search with provider selection, freshness and domain filters, and optional extraction of the top pages (`markdown`, `highlights`, `text`, `metadata`). Returns a compact text listing by default, or full JSON with `format: "json"`.
- **`extract`**: SSRF-safe content extraction from up to 10 URLs, with a per-URL error when a page can't be read.
- **`scrape`**: Reads one page whole as Markdown with its metadata (the playground's Crawl tab), cut at 20,000 characters by default.
- **`crawl`**: Reads a site or section from a start URL (following links, obeying robots.txt) and returns each page's Markdown.
- **`map`**: Lists a site's URLs from its sitemap and start page, optionally filtered by words.

See [backend/docs/MCP.md](backend/docs/MCP.md) for all parameters.

---

## Search & Page Extraction

Execute a search with automated Markdown extraction:

```bash
curl -sS http://localhost:8080/search \
  -H 'Content-Type: application/json' \
  -H "Authorization: Bearer $PLEWTUS_API_KEY" \
  -d '{
    "query": "golang concurrency patterns",
    "limit": 3,
    "extract": {
      "enabled": true,
      "mode": "markdown",
      "max_pages": 2
    }
  }'
```

### Response Preview

```json
{
  "query": "golang concurrency patterns",
  "results": [
    {
      "id": "res_1",
      "title": "Go Concurrency Patterns: Pipelines and cancellation",
      "url": "https://go.dev/blog/pipelines",
      "snippet": "Go's concurrency primitives make it easy to construct streaming data pipelines...",
      "score": 0.032787,
      "ranking_score": 0.6667,
      "engines": [
        {"name": "duckduckgo", "position": 1},
        {"name": "yahoo", "position": 1}
      ],
      "content": {
        "markdown": "# Go Concurrency Patterns: Pipelines\n\nGo provides primitives that facilitate building concurrent pipelines...",
        "author": "Sameer Ajmani",
        "extracted_at": "2026-11-06T16:30:14Z"
      }
    }
  ],
  "metadata": {
    "took_ms": 1820,
    "providers": {
      "queried": ["duckduckgo", "bing", "yahoo"],
      "successful": ["bing", "duckduckgo", "yahoo"]
    }
  }
}
```

### Extraction Modes

| Mode | Output Format | Recommended Use Case |
| :--- | :--- | :--- |
| `markdown` | Clean GitHub Flavored Markdown | Deep synthesis and technical documentation |
| `highlights` | High-signal excerpt sentences | Fast fact verification and lightweight context |
| `text` | Cleaned plain readable text | General classification or summarization |
| `metadata` | Title, description, author, publication date | Source vetting and cataloging |

---

## Reading a Whole Page

`POST /scrape` returns one page whole, as Markdown with its metadata: everything a reader sees except the site's header, navigation, footer and overlays.

```bash
curl -sS http://localhost:8080/scrape -H 'Content-Type: application/json' \
  -d '{"url": "https://github.com"}'
# {"markdown":"Skip to content\n\n# Software still starts with you\n…","metadata":{"title":"…","status_code":200,…}}
```

To read many pages of a site, `POST /crawl` follows its links (and sitemap, obeying robots.txt) as a background job you poll with `GET /crawl/{id}`, and `POST /map` lists a site's URLs without reading them. Pages that draw their content with JavaScript come back nearly empty with a `warning`: Plewtus reads HTML and does not run a browser. Details in [backend/docs/API.md](backend/docs/API.md#2-post-scrape).

---

## Configuration Reference

Plewtus is configured via environment variables:

| Variable | Default | Description |
| :--- | :--- | :--- |
| `PLEWTUS_HOST` (or `HOST`) | `127.0.0.1` | Interface to listen on; `0.0.0.0` serves the network (the Docker image sets it) |
| `PLEWTUS_PORT` (or `PORT`) | `8080` | HTTP listening port for the REST API |
| `PLEWTUS_AUTH_REQUIRED` | `false` | When `true`, rejects requests lacking a valid API key |
| `PLEWTUS_API_KEYS` | `""` | Comma-delimited list of authorized keys with tiers (e.g. `key1:free,key2:pro`) |
| `PLEWTUS_DEFAULT_PROVIDERS` | `duckduckgo,bing,yahoo` | Default providers queried per search (`marginalia`, `brave` and `qwant` are also available) |
| `PLEWTUS_MARGINALIA_API_KEY` | `public` | Marginalia Search API key; `public` is shared and heavily rate limited |
| `PLEWTUS_BRAVE_API_KEY` | _(empty)_ | Brave Search API key; without it Brave's HTML page usually serves a captcha |
| `PLEWTUS_DEFAULT_LIMIT` | `10` | Results returned when `limit` is omitted |
| `PLEWTUS_CACHE_ENABLED` | `true` | Enables the in-memory LRU search cache |
| `PLEWTUS_CACHE_TTL_SECONDS` | `600` | Search result cache expiration in seconds |
| `PLEWTUS_DEFAULT_TIMEOUT_MS` | `6000` | Max duration per upstream search provider request |
| `PLEWTUS_EXTRACT_TIMEOUT_MS` | `8000` | Time budget for page extraction (each page is capped at 5 s) |
| `PLEWTUS_STRAGGLER_GRACE_MS` | `1500` | How long the last engine may take once the others have answered (`0` disables) |
| `PLEWTUS_FREE_TIER_RATE_LIMIT` | `10` | Free tier requests allowed per minute |
| `PLEWTUS_FREE_TIER_DAILY_QUOTA` | `100` | Free tier requests allowed per UTC day |
| `PLEWTUS_MCP_HTTP_ENABLED` | `true` | Serve the MCP tools over HTTP at `POST /mcp` |
| `PLEWTUS_MCP_AUTH_REQUIRED` | `PLEWTUS_AUTH_REQUIRED` | Require an API key on `/mcp` (set `false` for a public demo endpoint) |
| `PLEWTUS_MCP_FREE_RATE_LIMIT` | `5` | Anonymous/free tool calls per minute on `/mcp` |
| `PLEWTUS_CRAWL_ENABLED` | `true` | Serve `/scrape`, `/crawl` and `/map` and the `scrape`, `crawl` and `map` MCP tools |
| `PLEWTUS_CRAWL_FREE_MAX_PAGES` | `25` | Most pages per crawl for anonymous/free callers (pro: `PLEWTUS_CRAWL_MAX_PAGES`, 100) |

The full list is in [backend/docs/CONFIGURATION.md](backend/docs/CONFIGURATION.md).

---

## Repository Structure

```text
Plewtus/
├── backend/
│   ├── cmd/
│   │   ├── plewtus/         # The plewtus binary: serve, mcp, version
│   │   └── plewtus-mcp/     # Older stdio-only entry point (same as `plewtus mcp`)
│   ├── internal/
│   │   ├── app/             # Wiring shared by the HTTP and MCP servers
│   │   ├── cache/           # Thread-safe in-memory LRU cache with TTL
│   │   ├── config/          # Environment configuration
│   │   ├── crawler/         # Site crawling and mapping: robots.txt, sitemaps, crawl jobs
│   │   ├── extractor/       # SSRF-safe fetcher, HTML cleaner & Markdown converter
│   │   ├── mcp/             # MCP tools on the official Go SDK (stdio and Streamable HTTP)
│   │   ├── model/           # Request and response types
│   │   ├── orchestrator/    # Concurrent provider dispatch and response assembly
│   │   ├── pipeline/        # URL normalization, deduplication, relevance, RRF ranking
│   │   ├── provider/        # DuckDuckGo, Bing, Yahoo, Brave scrapers + Marginalia, Brave, Qwant API clients
│   │   ├── reliability/     # Circuit breakers
│   │   ├── server/          # HTTP routes and middleware
│   │   └── usage/           # API keys, rate limits, daily quotas
│   └── docs/                # OpenAPI specification and API manuals
├── frontend/
│   ├── src/app/             # Next.js 16 App Router UI & API proxy
│   └── src/components/      # Playground, filters, and JSON viewer
├── npm/                     # npm launcher package and release scripts
├── .goreleaser.yaml         # Release builds, archives and the Homebrew cask
├── docker-compose.yml       # Builds and runs the API and the playground
└── docker-compose.ghcr.yml  # Runs them from the published images
```

---

## License

Distributed under the MIT License. See [LICENSE](LICENSE) for more information.
