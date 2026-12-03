# Model Context Protocol (MCP) Guide

Plewtus includes a built-in [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) server. This enables AI agent environments (such as Claude Desktop, Cursor, Continue, Antigravity, and custom LLM agent harnesses) to use Plewtus's search and extraction capabilities, either as a local `stdio` process or, with nothing to install, from a running Plewtus server over Streamable HTTP at `/mcp`.

---

## Remote Server (Streamable HTTP, no install)

The HTTP server (`plewtus` / `plewtus serve`) also serves the tools at `POST /mcp`, using MCP's Streamable HTTP transport. Point any client that accepts a server URL at it:

```bash
# Claude Code
claude mcp add --transport http plewtus https://your-plewtus-host/mcp

# With an API key (when the endpoint requires one, or for pro-tier limits)
claude mcp add --transport http plewtus https://your-plewtus-host/mcp --header "Authorization: Bearer YOUR_API_KEY"
```

```jsonc
// Cursor (~/.cursor/mcp.json or .cursor/mcp.json)
{
  "mcpServers": {
    "plewtus": {
      "url": "https://your-plewtus-host/mcp"
    }
  }
}
```

```jsonc
// Google Antigravity (~/.gemini/config/mcp_config.json or .agents/mcp_config.json)
{
  "mcpServers": {
    "plewtus": {
      "serverUrl": "https://your-plewtus-host/mcp"
    }
  }
}
```

In Claude (web or desktop), add it under **Settings → Connectors → Add custom connector** with the same URL. Claude's custom connectors connect without credentials or with OAuth, so for them the endpoint must allow anonymous calls (`PLEWTUS_MCP_AUTH_REQUIRED=false`).

**How it behaves**

- **Protocol versions:** every MCP revision, through the official [Go SDK](https://github.com/modelcontextprotocol/go-sdk): the stateless `2026-07-28` (no handshake; `server/discover` and per-request metadata) and the handshake-era `2025-11-25`, `2025-06-18`, `2025-03-26` and `2024-11-05`. Clients pick; an unknown version gets `400` with the versions that are supported. Tested with the official Python (2.3.0, negotiates `2026-07-28`) and TypeScript (1.32.2, negotiates `2025-11-25`) client SDKs.
- **Stateless:** every request is answered on its own; there is no `Mcp-Session-Id`, so restarts and multiple instances need nothing special. Responses are plain `application/json`, `GET` and `DELETE` return `405`, and notifications return `202 Accepted`. Requests must send `Accept: application/json, text/event-stream` (MCP clients do; add it when testing with curl). JSON-RPC batches are only accepted from `2025-03-26` and older clients, as the spec removed them afterwards.
- **Limits:** only tool calls are charged (the handshake and `tools/list` are free). Anonymous and free-tier callers get `PLEWTUS_MCP_FREE_RATE_LIMIT` calls per minute (default 5) and `PLEWTUS_MCP_FREE_DAILY_QUOTA` per UTC day (default 50), counted separately from `/search`; pro keys get the pro tier's limits. A refused call comes back as a failed tool result that says when to retry, with the usual `X-RateLimit-*` and `Retry-After` headers. `extract` takes at most 5 URLs per call over HTTP (10 over stdio). Each tool call has the server's time budget minus 5 seconds (at least 25 s), and at most 8 run at once.
- **Authentication:** the same keys as the REST API (`Authorization: Bearer <key>` or `X-API-Key`). An unknown key is always a `401`; a missing one is a `401` only when `PLEWTUS_MCP_AUTH_REQUIRED` is `true` (it defaults to `PLEWTUS_AUTH_REQUIRED`).
- **Origins:** as the MCP spec requires (against DNS rebinding), requests carrying a browser `Origin` header are refused with `403` unless the origin is listed in `PLEWTUS_MCP_ALLOWED_ORIGINS`. Clients that are not browsers send no `Origin` and are unaffected. Add a browser-based client's origin there if it is refused (for example the MCP Inspector at `http://localhost:6274`). This check is the endpoint's DNS-rebinding protection (the SDK's own localhost Host-header check is turned off, because reverse proxies such as Render's deliver every request over loopback with the public `Host`), so avoid `*` on a server reachable at `localhost`.
- **Turning it off:** `PLEWTUS_MCP_HTTP_ENABLED=false`.

> [!NOTE]
> On hosts that put idle services to sleep (such as Render's free tier), the first call after a quiet period waits for the server to start (up to about a minute). Some clients time out on that first call; retrying works.

---

## Running the Local MCP Server (stdio)

`plewtus mcp` runs the MCP server over stdio. Get the binary any of these ways:

| Route | Command for MCP clients |
| :--- | :--- |
| **npx** (Node 18+; downloads the prebuilt binary for your platform on first use) | `npx -y plewtus@1 mcp` |
| **Homebrew** (`brew install 7eshaan/tap/plewtus`) | `plewtus mcp` |
| **Docker** | `docker run -i --rm ghcr.io/7eshaan/plewtus:1 mcp` |
| **Release archive** ([GitHub Releases](https://github.com/7Eshaan/Plewtus/releases)) | `/path/to/plewtus mcp` |
| **From source** (`go build -o bin/plewtus ./cmd/plewtus` in `backend/`) | `/absolute/path/to/Plewtus/backend/bin/plewtus mcp` |

`@1` follows the newest 1.x release. The examples below use npx; for the other routes, replace `"command"` and `"args"` with the command and arguments above (for example `"command": "plewtus", "args": ["mcp"]`). On Windows, clients that cannot start `npx` directly need `"command": "cmd"` and `"args": ["/c", "npx", "-y", "plewtus@1", "mcp"]`.

`backend/cmd/plewtus-mcp` (a binary that only runs the stdio server) still builds for existing setups, but releases ship the single `plewtus` binary.

> [!NOTE]
> All diagnostic logs in MCP mode are automatically routed to `stderr`. The `stdout` stream is strictly reserved for clean JSON-RPC 2.0 messages. The npm launcher passes stdin, stdout and stderr straight to the binary, and forwards signals and the exit code.

**Protocol details:** the protocol is implemented by the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk), so the server speaks every revision from `2024-11-05` to `2026-07-28` and the client chooses. The process exits promptly on `SIGINT`/`SIGTERM` or when stdin closes.

> [!IMPORTANT]
> A source build is what MCP clients launch, not the source: after changing or pulling code, rebuild it with `go build -o bin/plewtus ./cmd/plewtus` (from `backend/`).

---

## Configuration for AI Clients

### 0. Claude Code

```bash
claude mcp add plewtus -- npx -y plewtus@1 mcp
```

### 1. OpenAI Codex / ChatGPT CLI (`~/.codex/config.toml`)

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

### 2. ChatGPT Desktop (GUI)

Navigate to **Settings → MCP Servers → Connect to a custom MCP**:
- **Name:** `plewtus`
- **Type:** `STDIO`
- **Command to launch:** `npx -y plewtus@1 mcp`

### 3. Claude Desktop

Add Plewtus to your `claude_desktop_config.json`:

- **macOS:** `~/Library/Application Support/Claude/claude_desktop_config.json`
- **Linux:** `~/.config/Claude/claude_desktop_config.json`
- **Windows:** `%APPDATA%\Claude\claude_desktop_config.json`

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

### 4. Cursor / VS Code MCP Extensions

Add to your MCP settings:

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

### 5. Google Antigravity (`mcp_config.json`)

Add Plewtus to Antigravity's MCP config. The Antigravity app, IDE and CLI share these files:

- **All projects:** `~/.gemini/config/mcp_config.json`
- **One workspace:** `.agents/mcp_config.json` in the workspace

In the IDE, open it from the **…** menu at the top of the agent panel → **MCP Servers** → **Manage MCP Servers** → **View raw config**. In the app it is under **Customizations → Installed → MCP Servers**, and in the CLI under `/mcp`.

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

To use a running server instead, replace `command`, `args` and `env` with `"serverUrl": "https://your-plewtus-host/mcp"`, and add `"headers": { "Authorization": "Bearer YOUR_API_KEY" }` if the endpoint needs a key. Antigravity speaks Streamable HTTP, which `/mcp` serves; it does not support the older `httpUrl` field or the HTTP+SSE transport.

Restart the server from the MCP Servers list after editing. By default Antigravity loads MCP tools lazily (the agent calls them through its built-in `call_mcp_tool`) and asks before running one unless a permission rule allows it; set a tool to `"eager": true` to register it directly as `mcp_plewtus_<tool>`. Its default timeouts (5 minutes to connect, 3 per tool call) cover a sleeping host's cold start.

---

## Available MCP Tools

### 1. `search`
Searches DuckDuckGo, Bing, and Yahoo, removes duplicate and off-topic results, and ranks the rest by agreement between engines. Can also extract content from the top results.

**Parameters:**
- `query` (`string`, **required**): The search query.
- `limit` (`integer`, optional): Results to return (default `PLEWTUS_DEFAULT_LIMIT`, 10; max 50). Windows deeper than 10 make each engine fetch more pages, which is slower and best-effort.
- `offset` (`integer`, optional): Pagination offset (default 0); `offset + limit` cannot exceed 50. Pages of one query do not overlap or skip results while it is cached.
- `providers` (`array<string>`, optional): Any of `duckduckgo`, `bing`, `yahoo`, `marginalia`, `brave`, `qwant` (default: `PLEWTUS_DEFAULT_PROVIDERS`, i.e. the first three). Marginalia is an independent small-web index queried through its official API. Brave uses its official API when `PLEWTUS_BRAVE_API_KEY` is set (its HTML page usually serves a captcha otherwise). Qwant only serves some countries.
- `freshness` (`string`, optional): Recency filter (`"day"`, `"week"`, `"month"`, `"year"`).
- `include_domains` / `exclude_domains` (`array<string>`, optional): Domain allow/deny lists (subdomains included; at most 20 each, host names only).
- `country` / `language` (`string`, optional): 2-letter ISO codes (e.g. `"us"`, `"en"`).
- `extract_mode` (`string`, optional): Extract page content as `"markdown"`, `"highlights"`, `"text"`, or `"metadata"`.
- `max_pages` (`integer`, optional): Number of top results to extract (default 3, max 10).
- `max_chars_per_page` (`integer`, optional): Characters per extracted page (default 4000, max 20000). Longer pages are reduced to the passages most relevant to the query, with `[…]` marking omitted text.
- `format` (`string`, optional): `"text"` (default) for a compact, numbered listing that is cheap in tokens, or `"json"` for the full REST API response.

### 2. `extract`
Fetches specific URLs and returns clean content, with SSRF protection and size limits. Each URL is reported separately; failures (blocked address, non-HTML content, HTTP errors) include the reason.

**Parameters:**
- `urls` (`array<string>`, **required**): HTTP/HTTPS URLs to fetch (maximum 10 per call over stdio, 5 over HTTP).
- `mode` (`string`, optional): `"markdown"` (default), `"highlights"`, `"text"`, or `"metadata"`.
- `query` (`string`, optional): Focus for `"highlights"` mode.
- `max_chars` (`integer`, optional): Character limit per page (default 4000, maximum 20000). With `query`, longer pages are reduced to the most relevant passages; without it, to the start of the page. Works for web pages and PDFs (PDFs need `pdftotext` on the server).

### 3. `scrape`
Reads one page whole, the same way as `POST /scrape` and the playground's Crawl tab: everything a reader sees, minus the site's header, navigation, footer, cookie banners and overlays. Unlike `extract`, nothing is cut down to the passages that match a query, so use it when the agent needs the full page (a pricing page, a docs page, a table).

**Parameters:**
- `url` (`string`, **required**): Page to read (`https://` is assumed).
- `max_chars` (`integer`, optional): Character limit (default 20000, max 100000). A longer page is cut at the end and the output says so.
- `format` (`string`, optional): `"text"` (default: a short header with URL, title and description, then the Markdown) or `"json"` (the `POST /scrape` response: markdown plus all metadata).

### 4. `crawl`
Reads a website or one section of it: starts at `url`, follows links breadth first, and returns each page's Markdown with its title, description and depth. Stays under the start URL's path unless `entire_site` is set, and obeys robots.txt. The crawl runs inside the call (at most 90 s) and returns the pages finished by then.

**Parameters:**
- `url` (`string`, **required**): Page to start from (`https://` is assumed).
- `limit` (`integer`, optional): Most pages (default 5; at most 25 over stdio, 10 over HTTP).
- `max_depth` (`integer`, optional): Links away from the start page (default 3, max 10).
- `include_paths` / `exclude_paths` (`array<string>`, optional): Regular expressions on URL paths, e.g. `["^/docs/"]`.
- `entire_site` (`boolean`, optional): Follow links anywhere on the site.
- `max_chars_per_page` (`integer`, optional): Characters per page (default 3000, max 20000).
- `format` (`string`, optional): `"text"` (default) or `"json"` (an array of pages with full metadata, as in the REST API).

### 5. `map`
Lists a site's URLs from its sitemap and the links on its start page, without reading them. Good for finding the pages worth an `extract` call.

**Parameters:**
- `url` (`string`, **required**): Site or page to map.
- `search` (`string`, optional): Keep only URLs containing one of these words, best matches first.
- `limit` (`integer`, optional): Most URLs (default 100, max 1000).
- `allow_subdomains` (`boolean`, optional): Include subdomains.

`scrape`, `crawl` and `map` are present when `PLEWTUS_CRAWL_ENABLED` is `true` (the default). All tools are annotated `readOnlyHint: true` and `openWorldHint: true`.

---

## Example JSON-RPC Interaction

Request sent by AI client on `stdin`:
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "search",
    "arguments": {
      "query": "go net/http middleware patterns",
      "limit": 3,
      "extract_mode": "markdown"
    }
  }
}
```

Response emitted by Plewtus on `stdout` (text is abbreviated):
```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "content": [
      {
        "type": "text",
        "text": "Search results for \"go net/http middleware patterns\": 3 result(s) in 2140 ms · engines: bing, duckduckgo, yahoo\n\n1. Writing Middleware in Go\n   https://example.com/go-middleware\n   Found by: duckduckgo#1, yahoo#2\n   Middleware wraps an http.Handler...\n   Content (markdown):\n      # Writing Middleware in Go ..."
      }
    ]
  }
}
```
