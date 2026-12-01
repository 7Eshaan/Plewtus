"use client";

import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import { ArrowUp, Download, ExternalLink, FileJson, FileText, Globe, TriangleAlert, X } from "lucide-react";
import { markdownComponents } from "./content-viewer";
import { ErrorState } from "./error-state";
import { highlightJson } from "./json-viewer";
import { Button } from "./ui/button";
import { Chip, chipClasses } from "./ui/chip";
import { CopyButton } from "./ui/copy-button";
import { IconButton } from "./ui/icon-button";
import { CircularProgress, LinearProgress } from "./ui/progress";
import { SegmentedControl } from "./ui/segmented-control";
import { Tabs } from "./ui/tabs";
import type { components } from "@/types/api";

type ScrapedPage = components["schemas"]["ScrapedPage"];
type ErrorResponse = components["schemas"]["ErrorResponse"];
type OutputTab = "markdown" | "json";

const EXAMPLE_URLS = ["github.com", "go.dev/doc/", "en.wikipedia.org/wiki/Web_crawler"];

function isErrorResponse(value: unknown): value is ErrorResponse {
  return Boolean(value && typeof value === "object" && "error" in value && "message" in value && "code" in value);
}

function download(name: string, type: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

function fileName(page: ScrapedPage): string {
  try {
    const u = new URL(page.metadata.url || page.metadata.source_url);
    const path = u.pathname.replace(/\/+$/, "").replace(/[^a-z0-9]+/gi, "-").replace(/^-|-$/g, "");
    return `${u.hostname}${path ? `-${path}` : ""}`;
  } catch {
    return "page";
  }
}

/** Reads one URL in full and shows it as Markdown and JSON. */
export function CrawlPreview() {
  const [url, setUrl] = useState("");
  const [tab, setTab] = useState<OutputTab>("markdown");
  const [view, setView] = useState<"raw" | "rendered">("raw");
  const [loading, setLoading] = useState(false);
  const [page, setPage] = useState<ScrapedPage | null>(null);
  const [tookMs, setTookMs] = useState<number | null>(null);
  const [error, setError] = useState<ErrorResponse | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const baseId = useId();
  const panelId = `${baseId}-panel`;

  useEffect(() => () => abortRef.current?.abort(), []);

  const read = useCallback(
    async (target?: string) => {
      const pageUrl = (target ?? url).trim();
      if (!pageUrl) return;
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      setLoading(true);
      setError(null);
      const started = performance.now();
      try {
        const res = await fetch("/api/scrape", {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ url: pageUrl }),
          signal: controller.signal,
        });
        let data: unknown = null;
        try {
          data = await res.json();
        } catch {
          // Non-JSON body; handled below.
        }
        if (!res.ok || !data || isErrorResponse(data)) {
          setError(
            isErrorResponse(data)
              ? data
              : { error: "unexpected_response", message: `The proxy returned HTTP ${res.status}.`, code: res.status }
          );
          setPage(null);
          return;
        }
        setPage(data as ScrapedPage);
        setTookMs(Math.round(performance.now() - started));
      } catch (err) {
        if (controller.signal.aborted) return;
        setError({ error: "network_error", message: err instanceof Error ? err.message : "Failed to reach the proxy.", code: 0 });
        setPage(null);
      } finally {
        if (abortRef.current === controller) {
          abortRef.current = null;
          setLoading(false);
        }
      }
    },
    [url]
  );

  const markdown = page?.markdown ?? "";
  // The JSON view is the API response: the page's Markdown and its metadata.
  const jsonString = useMemo(() => (page ? JSON.stringify(page, null, 2) : ""), [page]);
  const highlighted = useMemo(() => (tab === "json" && jsonString ? highlightJson(jsonString) : ""), [tab, jsonString]);
  const meta = page?.metadata;
  const pageUrl = meta ? meta.url || meta.source_url : "";

  return (
    <div className="w-full max-w-4xl mx-auto overflow-hidden rounded-corner-xl bg-surface-container-low text-left text-on-surface shadow-elevation-3">
      <form
        // Bare hosts like "github.com" are fine: the backend assumes https.
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          void read();
        }}
        className="p-3"
      >
        <div className="flex h-14 items-center gap-1 rounded-corner-full bg-surface-container-high pl-4 pr-2 transition-shadow motion-effects focus-within:ring-2 focus-within:ring-primary">
          <Globe className="mr-2 size-5 shrink-0 text-on-surface-variant" aria-hidden="true" />
          <input
            ref={inputRef}
            type="url"
            inputMode="url"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder="https://example.com/page"
            aria-label="URL to crawl"
            enterKeyHint="go"
            autoComplete="url"
            spellCheck={false}
            className="min-w-0 flex-1 bg-transparent text-body-lg text-on-surface placeholder:text-on-surface-variant outline-none"
          />
          {url.length > 0 && (
            <IconButton
              label="Clear URL"
              size="xs"
              onClick={() => {
                setUrl("");
                inputRef.current?.focus();
              }}
            >
              <X />
            </IconButton>
          )}
          <IconButton type="submit" variant="filled" label="Crawl this page" disabled={!url.trim()}>
            {loading ? <CircularProgress size={20} color="current" decorative /> : <ArrowUp className="stroke-[2.5]" />}
          </IconButton>
        </div>
      </form>

      {/* 500px makes the whole panel as tall as the Search one (580px), so
          switching between them doesn't resize the hero. */}
      <div className="flex flex-col md:h-[500px]">
        <div className="relative flex shrink-0 items-center justify-between gap-2 border-y border-outline-variant sm:pr-4">
          <Tabs
            ariaLabel="Page output"
            idBase={baseId}
            panelId={panelId}
            value={tab}
            onChange={setTab}
            tabs={[
              { value: "markdown", label: "Markdown", icon: <FileText /> },
              { value: "json", label: "JSON", icon: <FileJson /> },
            ]}
          />
          <div className="hidden shrink-0 text-label-md text-on-surface-variant sm:block" aria-live="polite">
            {loading
              ? "Reading the page…"
              : page && `${(new Blob([markdown]).size / 1024).toFixed(1)} KB${tookMs !== null ? ` · ${tookMs} ms` : ""}`}
          </div>
          {loading && (
            <div className="absolute inset-x-0 -bottom-px">
              <LinearProgress label="Reading the page" />
            </div>
          )}
        </div>

        <div
          key={tab}
          id={panelId}
          role="tabpanel"
          aria-labelledby={`${baseId}-tab-${tab}`}
          aria-busy={loading}
          className="m3-view-in flex min-h-[360px] flex-1 flex-col overflow-hidden p-3 sm:p-4 md:min-h-0"
        >
          {error && !loading && (
            <div className="mb-3 shrink-0">
              <ErrorState error={error} onRetry={() => void read()} />
            </div>
          )}

          {page && meta && (
            <div className="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                {meta.status_code ? (
                  <span className={chipClasses({ interactive: false, dense: true, selected: meta.status_code < 400 })}>
                    {meta.status_code}
                  </span>
                ) : null}
                <a
                  href={pageUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex min-w-0 items-center gap-1 text-label-md text-primary hover:underline"
                  title={meta.title || pageUrl}
                >
                  <span className="truncate">{meta.title || pageUrl}</span>
                  <ExternalLink className="size-3 shrink-0" aria-hidden="true" />
                </a>
              </div>
              <div className="flex items-center gap-2">
                {tab === "markdown" && (
                  <SegmentedControl
                    ariaLabel="Markdown view"
                    size="sm"
                    value={view}
                    onChange={setView}
                    options={[
                      { value: "raw", label: "Raw" },
                      { value: "rendered", label: "Preview" },
                    ]}
                  />
                )}
                <Button
                  variant="outlined"
                  size="xs"
                  icon={<Download />}
                  onClick={() =>
                    tab === "markdown"
                      ? download(`${fileName(page)}.md`, "text/markdown", markdown)
                      : download(`${fileName(page)}.json`, "application/json", jsonString)
                  }
                  aria-label={tab === "markdown" ? "Download Markdown" : "Download JSON"}
                >
                  <span className="hidden sm:inline">{tab === "markdown" ? ".md" : ".json"}</span>
                </Button>
                <CopyButton
                  getText={() => (tab === "markdown" ? markdown : jsonString)}
                  ariaLabel={tab === "markdown" ? "Copy Markdown" : "Copy JSON"}
                />
              </div>
            </div>
          )}

          {page?.warning && tab === "markdown" && (
            <p className="mb-3 flex shrink-0 items-start gap-1.5 rounded-corner-sm bg-tertiary/10 px-3 py-2 text-body-sm text-on-surface">
              <TriangleAlert className="mt-0.5 size-4 shrink-0 text-tertiary" aria-hidden="true" />
              {page.warning}
            </p>
          )}

          {page && tab === "markdown" && view === "raw" && (
            <pre className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-words rounded-corner-md bg-code-surface p-4 font-mono text-[12px] leading-relaxed text-code-on-surface">
              {markdown || "(no text on this page)"}
            </pre>
          )}

          {page && tab === "markdown" && view === "rendered" && (
            <div className="min-h-0 flex-1 overflow-y-auto break-words pr-2 text-body-md text-on-surface">
              <ReactMarkdown components={markdownComponents}>{markdown}</ReactMarkdown>
            </div>
          )}

          {page && tab === "json" && (
            <div className="min-h-0 flex-1 overflow-auto rounded-corner-md bg-code-surface p-4">
              <pre
                className="whitespace-pre-wrap break-words font-mono text-[12px] leading-relaxed text-code-on-surface selection:bg-primary-container/60"
                dangerouslySetInnerHTML={{ __html: highlighted }}
              />
            </div>
          )}

          {!page && !error && !loading && (
            <div className="my-auto flex flex-col items-center justify-center gap-3 rounded-corner-lg border border-dashed border-outline-variant px-4 py-8 text-center">
              <p className="max-w-md text-body-md text-on-surface-variant">
                Enter a URL to get the whole page as clean Markdown, with its metadata in JSON.
              </p>
              <div className="flex flex-wrap items-center justify-center gap-2">
                {EXAMPLE_URLS.map((example) => (
                  <Chip
                    key={example}
                    icon={<Globe className="text-primary" />}
                    onClick={() => {
                      setUrl(example);
                      void read(example);
                    }}
                  >
                    {example}
                  </Chip>
                ))}
              </div>
            </div>
          )}

          {loading && !page && (
            <p className="my-auto text-center text-body-md text-on-surface-variant">Reading the page…</p>
          )}
        </div>
      </div>
    </div>
  );
}
