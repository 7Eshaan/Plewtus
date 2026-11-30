import { NextResponse } from "next/server";
import type { components } from "@/types/api";

type ErrorResponse = components["schemas"]["ErrorResponse"];

export const MAX_REQUEST_BYTES = 1 << 20;

/** Reads a JSON body of at most MAX_REQUEST_BYTES; throws RangeError when larger. */
export async function readBoundedBody(req: Request): Promise<unknown> {
  const declaredLength = Number(req.headers.get("content-length"));
  if (Number.isFinite(declaredLength) && declaredLength > MAX_REQUEST_BYTES) {
    throw new RangeError("request body too large");
  }

  if (!req.body) return {};
  const reader = req.body.getReader();
  const chunks: Uint8Array[] = [];
  let total = 0;
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    total += value.byteLength;
    if (total > MAX_REQUEST_BYTES) {
      await reader.cancel();
      throw new RangeError("request body too large");
    }
    chunks.push(value);
  }

  const bytes = new Uint8Array(total);
  let offset = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, offset);
    offset += chunk.byteLength;
  }
  return JSON.parse(new TextDecoder().decode(bytes));
}

export function errorResponse(status: number, error: string, message: string, headers?: Record<string, string>) {
  return NextResponse.json<ErrorResponse>({ error, message, code: status }, { status, headers });
}

/** Backend headers passed on to the browser. */
const RELAYED_HEADERS = ["X-Quota-Limit", "X-Quota-Remaining", "X-Quota-Reset", "Retry-After"];

/**
 * Calls the Go backend with the server-side API key and relays its JSON
 * response, status, and quota headers. Never call it without the key: the
 * caller checks `PLEWTUS_API_KEY` first.
 */
export async function forwardToBackend(
  path: string,
  init: { method: string; body?: unknown; timeoutMs: number; headers?: Record<string, string> }
): Promise<NextResponse> {
  const apiKey = process.env.PLEWTUS_API_KEY ?? "";
  const backendBaseUrl = process.env.PLEWTUS_BACKEND_URL || "http://localhost:8080";
  const target = `${backendBaseUrl.replace(/\/+$/, "")}${path}`;
  const headers: Record<string, string> = { ...init.headers };
  try {
    const res = await fetch(target, {
      method: init.method,
      headers: {
        ...(init.body !== undefined ? { "Content-Type": "application/json" } : {}),
        Authorization: `Bearer ${apiKey}`,
      },
      body: init.body !== undefined ? JSON.stringify(init.body) : undefined,
      cache: "no-store",
      signal: AbortSignal.timeout(init.timeoutMs),
    });
    let data: unknown;
    try {
      data = JSON.parse(await res.text());
    } catch {
      return errorResponse(502, "invalid_backend_response", "The backend returned a non-JSON response.", headers);
    }
    for (const name of RELAYED_HEADERS) {
      const value = res.headers.get(name);
      if (value) headers[name] = value;
    }
    return NextResponse.json(data, { status: res.status, headers });
  } catch (error) {
    // Log details server-side; don't reveal internal hostnames to visitors.
    console.error(`backend request ${init.method} ${path} failed`, error);
    const timedOut = error instanceof Error && error.name === "TimeoutError";
    return errorResponse(
      502,
      timedOut ? "backend_timeout" : "backend_unavailable",
      timedOut ? "The backend took too long to respond. Please retry." : "The backend is unreachable right now. Please retry shortly.",
      headers
    );
  }
}

/** Refuses the request when the server-side API key is missing, so the backend is never called without it. */
export function missingApiKey(headers?: Record<string, string>): NextResponse | null {
  const apiKey = process.env.PLEWTUS_API_KEY;
  if (apiKey && apiKey.trim() !== "") return null;
  return errorResponse(500, "configuration_error", "Server API key is not configured. Backend cannot be contacted.", headers);
}
