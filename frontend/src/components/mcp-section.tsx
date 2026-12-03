"use client";

import { useState } from "react";
import { CodePanel, type CodeLanguage } from "./ui/code-panel";
import { SectionHeader } from "./ui/section-header";

type McpClientTab = "remote" | "claude" | "cursor" | "codex" | "antigravity" | "cli";

/**
 * The backend's public /mcp URL (Streamable HTTP). Set at build time; it is a
 * public address, not a credential. Defaults to a local backend, like the
 * API examples.
 */
const MCP_URL = process.env.NEXT_PUBLIC_PLEWTUS_MCP_URL || "http://localhost:8080/mcp";

const CLIENT_SNIPPETS: Record<McpClientTab, { label: string; language: CodeLanguage; code: string }> = {
  remote: {
    label: "Remote URL",
    language: "bash",
    code: `# Nothing to install: connect to a running server by URL.

# Claude Code
claude mcp add --transport http plewtus ${MCP_URL}

# Cursor: .cursor/mcp.json
#   { "mcpServers": { "plewtus": { "url": "${MCP_URL}" } } }

# Antigravity: ~/.gemini/config/mcp_config.json
#   { "mcpServers": { "plewtus": { "serverUrl": "${MCP_URL}" } } }

# Claude (web or desktop): Settings → Connectors →
#   Add custom connector, then paste the URL above`,
  },
  claude: {
    label: "Claude",
    language: "json",
    code: `{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"]
    }
  }
}`,
  },
  cursor: {
    label: "Cursor",
    language: "json",
    code: `{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"]
    }
  }
}`,
  },
  codex: {
    label: "Codex",
    language: "toml",
    code: `# ~/.codex/config.toml
[mcp_servers.plewtus]
command = "npx"
args = ["-y", "plewtus@1", "mcp"]`,
  },
  antigravity: {
    label: "Antigravity",
    language: "json",
    code: `{
  "mcpServers": {
    "plewtus": {
      "command": "npx",
      "args": ["-y", "plewtus@1", "mcp"]
    }
  }
}`,
  },
  cli: {
    label: "Terminal",
    language: "bash",
    code: `# Start the stdio server (Node 18+)
npx -y plewtus@1 mcp

# Or install the binary, then run: plewtus mcp
brew install 7eshaan/tap/plewtus

# Or run the HTTP API and /mcp endpoint in Docker
docker run --rm -p 127.0.0.1:8080:8080 ghcr.io/7eshaan/plewtus:1`,
  },
};

const TAB_ORDER: McpClientTab[] = ["remote", "claude", "cursor", "codex", "antigravity", "cli"];

const TOOLS = [
  { name: "search", body: "Search the web and get ranked, deduplicated results." },
  { name: "extract", body: "Read any page or PDF as clean Markdown." },
  { name: "scrape", body: "Read one whole page as Markdown, nothing left out." },
  { name: "crawl", body: "Read a whole site or section, following its links." },
  { name: "map", body: "List a site's pages from its sitemap and links." },
];

export function McpSection() {
  const [activeTab, setActiveTab] = useState<McpClientTab>("remote");
  const snippet = CLIENT_SNIPPETS[activeTab];

  return (
    <section
      id="mcp"
      className="flex min-h-[calc(100vh-4rem)] min-h-[calc(100dvh-4rem)] w-full scroll-mt-16 flex-col justify-center py-20"
    >
      <div className="grid grid-cols-1 items-center gap-12 lg:grid-cols-[minmax(0,0.85fr)_minmax(0,1.15fr)] lg:gap-16">
        <div className="flex flex-col gap-10">
          <SectionHeader eyebrow="MCP server" title="Give your agent the web">
            Connect Claude, Cursor or any MCP client by URL, or run Plewtus locally with{" "}
            <code className="font-mono">npx -y plewtus@1 mcp</code> for Codex, Antigravity and other stdio clients. Your
            agent gets five tools.
          </SectionHeader>

          <ul className="flex flex-col gap-3">
            {TOOLS.map((tool) => (
              <li key={tool.name} className="flex flex-col gap-1.5 rounded-corner-lg bg-surface-container-low/80 p-5 backdrop-blur-sm">
                <code className="font-mono text-title-md text-primary">{tool.name}</code>
                <span className="text-body-lg text-on-surface-variant">{tool.body}</span>
              </li>
            ))}
          </ul>
        </div>

        <CodePanel
          code={snippet.code}
          language={snippet.language}
          tabs={TAB_ORDER.map((value) => ({ value, label: CLIENT_SNIPPETS[value].label }))}
          activeTab={activeTab}
          onTabChange={setActiveTab}
          tabsLabel="MCP client"
          copyLabel="Copy MCP config to clipboard"
        />
      </div>
    </section>
  );
}
