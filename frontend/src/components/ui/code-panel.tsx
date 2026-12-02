"use client";

import { useMemo, type ReactNode } from "react";
import { CopyButton } from "./copy-button";
import { handleArrowNav } from "@/lib/arrow-nav";
import { cn } from "@/lib/cn";

export type CodeLanguage = "bash" | "typescript" | "python" | "go" | "json" | "toml" | "yaml";

export interface CodeTab<T extends string> {
  value: T;
  label: string;
}

interface CodePanelProps<T extends string> {
  code: string;
  language: CodeLanguage;
  /** Text shown at the left of the title bar when there are no tabs (a file name, a status line). */
  caption?: ReactNode;
  tabs?: readonly CodeTab<T>[];
  activeTab?: T;
  onTabChange?: (value: T) => void;
  tabsLabel?: string;
  copyLabel: string;
  /** Tailwind max-height class for the scrolling code area. */
  maxHeight?: string;
}

const KEYWORDS: Record<CodeLanguage, readonly string[]> = {
  bash: ["curl", "echo"],
  typescript: ["import", "from", "type", "const", "await", "for", "of", "new", "return"],
  python: ["import", "from", "for", "in", "print", "True", "False", "None"],
  go: ["package", "import", "func", "var", "if", "return", "defer", "nil", "map", "any", "string", "true", "false", "for", "range"],
  json: ["true", "false", "null"],
  toml: ["true", "false"],
  yaml: ["true", "false"],
};

const COMMENT: Record<CodeLanguage, string> = {
  bash: "#[^\\n]*",
  python: "#[^\\n]*",
  typescript: "\\/\\/[^\\n]*",
  go: "\\/\\/[^\\n]*",
  json: "(?!)",
  toml: "#[^\\n]*",
  yaml: "#[^\\n]*",
};

type Token = { text: string; className?: string };

/** Syntax colors for the always-dark code surface (matching json-viewer.tsx). */
const STYLES = {
  comment: "text-code-on-surface-variant/70 italic",
  string: "text-emerald-300",
  key: "text-violet-300",
  number: "text-amber-300",
  keyword: "text-sky-300",
} as const;

/** A deliberately small highlighter: strings, comments, numbers, keywords and JSON keys. */
function tokenize(code: string, language: CodeLanguage): Token[] {
  const pattern = new RegExp(
    [
      `(${COMMENT[language]})`,
      `("(?:\\\\.|[^"\\\\\\n])*"|'(?:\\\\.|[^'\\\\])*'|\`(?:\\\\.|[^\`\\\\])*\`)(\\s*:)?`,
      `(?<![\\w:/.-])(\\d+(?:\\.\\d+)?)\\b`,
      `\\b(${KEYWORDS[language].join("|")})\\b`,
    ].join("|"),
    "g"
  );

  const tokens: Token[] = [];
  let last = 0;
  for (const match of code.matchAll(pattern)) {
    const index = match.index ?? 0;
    if (index > last) tokens.push({ text: code.slice(last, index) });
    const [whole, comment, string, colon, number] = match;
    if (comment) tokens.push({ text: whole, className: STYLES.comment });
    else if (string) {
      const isKey = colon !== undefined;
      tokens.push({ text: string, className: isKey ? STYLES.key : STYLES.string });
      if (colon) tokens.push({ text: colon });
    } else if (number) tokens.push({ text: whole, className: STYLES.number });
    else tokens.push({ text: whole, className: STYLES.keyword });
    last = index + whole.length;
  }
  if (last < code.length) tokens.push({ text: code.slice(last) });
  return tokens;
}

/** Splits the tokens into lines, cutting a token that spans lines (a multi-line string) at each newline. */
function splitLines(tokens: Token[]): Token[][] {
  const lines: Token[][] = [[]];
  for (const token of tokens) {
    token.text.split("\n").forEach((part, i) => {
      if (i > 0) lines.push([]);
      if (part) lines[lines.length - 1].push({ text: part, className: token.className });
    });
  }
  if (lines.length > 1 && lines[lines.length - 1].length === 0) lines.pop();
  return lines;
}

/**
 * Long lines wrap instead of scrolling sideways. A wrapped line continues two
 * characters in from where its own text starts (a hanging indent), so it reads
 * as one line: the first row starts at the edge, the rest sit indented.
 */
function hangingIndent(line: Token[]) {
  const lead = line.map((t) => t.text).join("").match(/^[ \t]*/)?.[0] ?? "";
  const width = lead.replace(/\t/g, "    ").length + 2;
  return { paddingLeft: `${width}ch`, textIndent: `-${width}ch` };
}

/** A code window (dark in both themes) with optional tabs and a copy button. */
export function CodePanel<T extends string>({
  code,
  language,
  caption,
  tabs,
  activeTab,
  onTabChange,
  tabsLabel,
  copyLabel,
  maxHeight = "max-h-[420px]",
}: CodePanelProps<T>) {
  const lines = useMemo(() => splitLines(tokenize(code, language)), [code, language]);

  return (
    <div className="flex min-w-0 flex-col overflow-hidden code-panel-ring rounded-corner-xl shadow-elevation-3">
      {/* Tabs wrap onto a second row when they don't fit, instead of scrolling
          sideways and hiding the first or last tab; the copy button stays at
          the top right. Spacing is tight enough that the MCP panel's six tabs fit
          on one row at its desktop width. */}
      <div className="flex items-start justify-between gap-2 px-2.5 pt-2.5">
        {tabs && activeTab && onTabChange ? (
          <div
            role="tablist"
            aria-label={tabsLabel}
            onKeyDown={handleArrowNav}
            className="flex min-w-0 flex-wrap items-center"
          >
            {tabs.map((tab) => {
              const selected = tab.value === activeTab;
              return (
                <button
                  key={tab.value}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  tabIndex={selected ? 0 : -1}
                  onClick={() => onTabChange(tab.value)}
                  className={cn(
                    "state-layer focus-ring inline-flex h-8 shrink-0 cursor-pointer items-center rounded-corner-full px-2 text-label-lg whitespace-nowrap transition-colors motion-effects",
                    selected ? "bg-code-surface-high text-code-on-surface" : "text-code-on-surface-variant"
                  )}
                >
                  {tab.label}
                </button>
              );
            })}
          </div>
        ) : (
          <div className="truncate px-3 py-1.5 text-label-lg text-code-on-surface-variant">{caption}</div>
        )}
        <CopyButton size="sm" tone="code" getText={() => code} ariaLabel={copyLabel} />
      </div>

      <div className={cn("mr-1 overflow-y-auto", maxHeight)}>
        <pre className="min-h-[260px] pb-7 pl-6 pr-5 pt-5 font-mono text-[14px] leading-[1.8] whitespace-pre-wrap text-code-on-surface [overflow-wrap:anywhere] [tab-size:4] selection:bg-primary-container/60">
          <code>
            {lines.map((line, i) => (
              <span key={i} className="block" style={hangingIndent(line)}>
                {line.length === 0 ? (
                  <br />
                ) : (
                  line.map((token, j) =>
                    token.className ? (
                      <span key={j} className={token.className}>
                        {token.text}
                      </span>
                    ) : (
                      token.text
                    )
                  )
                )}
              </span>
            ))}
          </code>
        </pre>
      </div>
    </div>
  );
}
