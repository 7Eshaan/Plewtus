import { checkRateLimit, getClientIp } from "@/lib/rate-limiter";
import { sanitizeScrapeRequest } from "@/lib/sanitize-request";
import { errorResponse, forwardToBackend, MAX_REQUEST_BYTES, missingApiKey, readBoundedBody } from "@/lib/backend-proxy";

export const maxDuration = 45;

/** Reads one page whole: POST /scrape on the backend. Counted against the visitor's rate limit. */
export async function POST(req: Request) {
  const rateLimitMax = parseInt(process.env.PLEWTUS_RATE_LIMIT_PER_MINUTE || "20", 10);
  const rateLimit = checkRateLimit(getClientIp(req), rateLimitMax);
  const headers = {
    "X-RateLimit-Limit": String(rateLimit.limit),
    "X-RateLimit-Remaining": String(rateLimit.remaining),
    "X-RateLimit-Reset": String(rateLimit.reset),
  };
  if (!rateLimit.success) {
    return errorResponse(
      429,
      "rate_limit_exceeded",
      `Frontend rate limit exceeded (${rateLimit.limit} req/min). Please retry in ${rateLimit.reset}s.`,
      { ...headers, "Retry-After": String(rateLimit.reset) }
    );
  }
  const noKey = missingApiKey(headers);
  if (noKey) return noKey;

  let body: unknown;
  try {
    body = await readBoundedBody(req);
  } catch (error) {
    return error instanceof RangeError
      ? errorResponse(413, "payload_too_large", `Request body exceeds ${MAX_REQUEST_BYTES} bytes.`, headers)
      : errorResponse(400, "invalid_json", "Malformed JSON in request payload.", headers);
  }
  const sanitized = sanitizeScrapeRequest(body);
  if (!sanitized.ok) return errorResponse(400, "validation_error", sanitized.message, headers);

  return forwardToBackend("/scrape", { method: "POST", body: sanitized.request, timeoutMs: 40_000, headers });
}
