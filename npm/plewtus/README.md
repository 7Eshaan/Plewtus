# plewtus

Federated metasearch and page extraction for AI agents. Plewtus queries several search engines at once, removes duplicates, ranks the results by agreement between engines, and reads pages (and PDFs) as clean Markdown. No search API keys needed.

This package runs the prebuilt `plewtus` binary for your platform (macOS, Linux and Windows on x64; macOS and Linux on arm64). It needs Node 18 or later and nothing else.

## MCP server

Add it to any MCP client that launches stdio servers:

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

```bash
# Claude Code
claude mcp add plewtus -- npx -y plewtus@1 mcp
```

Your agent gets five tools: `search`, `extract`, `scrape`, `crawl` and `map`.

## HTTP API

```bash
npx -y plewtus@1 serve          # http://127.0.0.1:8080
npx -y plewtus@1 version
```

Configuration is by `PLEWTUS_*` environment variables (pass them in the MCP client's `env` block). Reading PDFs needs Poppler's `pdftotext` on the `PATH`.

Documentation: https://github.com/7Eshaan/Plewtus
