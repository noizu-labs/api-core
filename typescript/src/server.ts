// server.ts — SPEC.md sections 9 and 14: envelope responses and the
// section 14.3 application/problem+json negotiation.
// Owns: envelopeResponse (headers per 14 + 9 method patterns), negotiateProblem,
// respond (the one-call route-handler helper).
// Works with: standard fetch globals only (Request/Response/Headers) — safe for
// Next.js route handlers and edge workers. No node:* imports.
// Invariant: success and partial responses are ALWAYS the application/json
// envelope (14.3 rule 5); problem+json is returned only for failures when the
// client asked for it and did not also accept application/json (14.3 rule 1).

import type { Envelope } from "./envelope.js";
import type { Problem, Resource } from "./index.js";
import type { HeaderSource } from "./requestid.js";
import { emitStop } from "./observer.js";
import { linkHeader } from "./cursor.js";
import { aggregateCache, cdnTagHeader, type CdnTagHeader } from "./cache.js";
import type { CacheScope } from "./fragcache.js";
import type { CacheMeta } from "./meta.js";

/** Extra header overrides a route handler can force onto the response. */
export interface EnvelopeInit {
  headers?: HeaderSource;
  /** Overrides for the `Location` header (POST create / 202, section 9.2). */
  location?: string;
  /** Overrides `Retry-After` (429/503, section 14). */
  retryAfter?: number | string;
  /** Overrides the `Deprecation` date (section 14). */
  deprecation?: string;
  /** Methods for the `Allow` header on a 405 response, emitted as "GET, POST". */
  allow?: string[];
  /**
   * Emit an RFC 8288 `Link` header (rel next/prev) for a list envelope, built
   * from `pagination` against this base URL (contract 1.5).
   */
  linkBaseUrl?: string;
  /**
   * Versioned cache tags (`entity:id@v<n>`) to publish to the CDN as unversioned
   * tags. Sent even when vtags are not shown in the body (SPEC 13.2).
   */
  vtags?: readonly string[];
  /** Header carrying the CDN tags: `Surrogate-Key` (default, space-separated) or `Cache-Tag` (comma-separated). */
  cdnTagHeader?: CdnTagHeader;
  /**
   * 0.4: the request's cache scope. Fills `meta.cache` from recorded entries,
   * `Surrogate-Key` from their vtags and `Vary` from the diagnostics.
   */
  cacheScope?: CacheScope;
  /** 0.4: force `meta.cache` to this value (beats everything). */
  cacheMeta?: CacheMeta;
  /** 0.4: force `meta.cache` to null (beats the handler's and the scope's). */
  noCacheMeta?: boolean;
  /** 0.4: do not derive a Surrogate-Key header from the scope. */
  noSurrogateKeys?: boolean;
}

const VARY = "Accept, Accept-Language, Authorization";

type AcceptSource = Request | Headers | string;

/** Extract the raw `Accept` header value from a Request, Headers or string. */
function acceptHeader(source: AcceptSource | undefined): string {
  if (source === undefined) return "";
  if (typeof source === "string") return source;
  if (source instanceof Headers) return source.get("accept") ?? "";
  return source.headers.get("accept") ?? "";
}

/** Media types in an Accept header, lowercased, parameters stripped. */
function acceptTypes(accept: string): string[] {
  return accept
    .split(",")
    .map((entry) => entry.split(";")[0].trim().toLowerCase())
    .filter((entry) => entry !== "");
}

function isResource(data: unknown): data is Resource {
  return (
    typeof data === "object" &&
    data !== null &&
    !Array.isArray(data) &&
    typeof (data as { version?: unknown }).version === "string"
  );
}

/**
 * Serialize an envelope as an HTTP Response (sections 4, 9 and 14).
 *
 * Headers: `Content-Type: application/json`; `Content-Language` from
 * `meta.locale`; `ETag` (quoted resource version) when `data` is one resource;
 * `Location` / `Retry-After` / `Deprecation` from init or derived
 * (`Retry-After` from the first issue with `retry_after_s`; `Deprecation`
 * from a deprecation-severity issue's `args.date`); `Vary`; `X-Request-Id`.
 * The status is `envelope.status` — init cannot override it.
 */
export function envelopeResponse(envelope: Envelope<unknown>, init: EnvelopeInit = {}): Response {
  const scope = init.cacheScope;
  const scoped = scope !== undefined ? applyCacheScope(envelope, init, scope) : null;
  if (scoped !== null) envelope = scoped.envelope;
  const headers = new Headers(init.headers);
  headers.set("content-type", "application/json");
  headers.set("vary", scoped !== null && scoped.vary.length > 0 ? `${VARY}, ${scoped.vary.join(", ")}` : VARY);
  if (envelope.meta?.locale) headers.set("content-language", envelope.meta.locale);
  if (envelope.meta?.request?.id) headers.set("x-request-id", envelope.meta.request.id);
  if (isResource(envelope.data)) headers.set("etag", `"${envelope.data.version}"`);

  const location = init.location;
  if (location !== undefined) headers.set("location", location);

  if (init.allow !== undefined && init.allow.length > 0) headers.set("allow", init.allow.join(", "));

  const retryAfter =
    init.retryAfter ?? envelope.issues.find((p) => p.retry_after_s !== undefined)?.retry_after_s;
  if (retryAfter !== undefined) headers.set("retry-after", String(retryAfter));

  const deprecation =
    init.deprecation ??
    envelope.issues.find((p) => p.severity === "deprecation")?.args?.date;
  if (deprecation !== undefined && typeof deprecation !== "object") {
    headers.set("deprecation", String(deprecation));
  }

  if (init.linkBaseUrl !== undefined && envelope.pagination) {
    const link = linkHeader(init.linkBaseUrl, envelope.pagination);
    if (link !== "") headers.set("link", link);
  }
  const tagSource = init.vtags !== undefined ? init.vtags : scoped?.vtags;
  if (tagSource !== undefined && tagSource.length > 0) {
    const [name, value] = cdnTagHeader(tagSource, init.cdnTagHeader);
    if (value !== "") headers.set(name, value);
  }

  fireStop(envelope);
  return new Response(JSON.stringify(envelope), { status: envelope.status, headers });
}

/**
 * Contract 0.4 section 7: meta.cache precedence (cacheMeta, noCacheMeta, the
 * handler's non-null value, scope aggregate, unchanged), the scope's vtag
 * union for Surrogate-Key (explicit init.vtags wins) and the Vary additions.
 */
function applyCacheScope(
  envelope: Envelope<unknown>,
  init: EnvelopeInit,
  scope: CacheScope,
): { envelope: Envelope<unknown>; vtags: string[] | undefined; vary: string[] } {
  const entries = scope.entries();
  let cache: CacheMeta | null | undefined;
  if (init.cacheMeta !== undefined) cache = init.cacheMeta;
  else if (init.noCacheMeta === true) cache = null;
  else if (envelope.meta?.cache != null) cache = undefined;
  else if (entries.length > 0) cache = aggregateCache(entries, { now: scope.now(), vtags: scope.diagnostics.vtags });
  const out = cache !== undefined && envelope.meta ? { ...envelope, meta: { ...envelope.meta, cache } } : envelope;
  const vtags = init.noSurrogateKeys === true ? undefined : [...new Set(entries.flatMap((e) => e.vtags ?? []))];
  return { envelope: out, vtags, vary: scope.diagnostics.vary };
}

/** Observer stop event (contract 5); fires at most once per request id. */
function fireStop(envelope: Envelope<unknown>, request?: AcceptSource): void {
  const req = request instanceof Request ? request : undefined;
  emitStop(
    envelope.meta?.request?.id ?? "",
    {
      status: envelope.status,
      outcome: envelope.outcome,
      kind: envelope.kind,
      codes: envelope.issues.map((p) => p.code),
      durationMs: envelope.meta?.request?.duration_ms ?? 0,
    },
    {
      parent_id: envelope.meta?.request?.parent_id ?? null,
      trace_id: envelope.meta?.request?.trace_id ?? "",
      method: req?.method ?? "",
      path: req ? new URL(req.url).pathname : "",
      received_at: envelope.meta?.request?.received_at ?? "",
    },
  );
}

const quoteEtag = (v: string): string => (/^(W\/)?"/.test(v) ? v : `"${v}"`);

/**
 * True when an `If-None-Match` value matches `version`: handles `*`, comma
 * lists, the `W/` weak prefix and surrounding quotes.
 */
export function etagMatches(ifNoneMatch: string | null | undefined, version: string): boolean {
  if (ifNoneMatch === null || ifNoneMatch === undefined) return false;
  return ifNoneMatch.split(",").some((raw) => {
    const t = raw.trim().replace(/^W\//, "");
    if (t === "") return false;
    if (t === "*") return true;
    return t.replace(/^"(.*)"$/, "$1") === version;
  });
}

/**
 * A 304 Not Modified Response: no body, no Content-Type; headers `ETag`
 * (quoted), `X-Request-Id` and the same `Vary` as the envelope responses.
 */
export function notModifiedResponse(etag: string, opts: { requestId?: string } = {}): Response {
  const headers = new Headers();
  headers.set("etag", quoteEtag(etag));
  headers.set("vary", VARY);
  if (opts.requestId) headers.set("x-request-id", opts.requestId);
  return new Response(null, { status: 304, headers });
}

/**
 * Section 14.3: build an RFC 9457 problem+json Response for a failure, or
 * return null when the negotiation says "send the envelope".
 *
 * Sends problem+json only when ALL hold: outcome is `failure`; the Accept
 * header contains `application/problem+json`; it does not also contain
 * `application/json` (14.3 rule 1). The body is the first issue with
 * severity `error`, plus `detail` (= message, rule 3) and `request_id`
 * (= meta.request.id, rule 4); there is no `meta` (rule 4).
 */
export function negotiateProblem(
  requestOrAccept: AcceptSource | undefined,
  envelope: Envelope<unknown>,
): Response | null {
  if (envelope.outcome !== "failure") return null;
  const types = acceptTypes(acceptHeader(requestOrAccept));
  if (!types.includes("application/problem+json")) return null;
  if (types.includes("application/json")) return null;

  const issue: Problem | undefined = envelope.issues.find((p) => p.severity === "error");
  // A failure envelope without an error issue violates SPEC.md section 6.1; fall back to the envelope rather than emit an empty problem.
  if (issue === undefined) return null;

  const requestId = envelope.meta?.request?.id ?? "";
  const body = {
    ...issue,
    detail: issue.message,
    request_id: requestId,
  };
  const headers = new Headers();
  headers.set("content-type", "application/problem+json");
  headers.set("vary", VARY);
  if (envelope.meta?.locale) headers.set("content-language", envelope.meta.locale);
  if (requestId !== "") headers.set("x-request-id", requestId);
  return new Response(JSON.stringify(body), { status: envelope.status, headers });
}

/**
 * The one-call helper for route handlers: negotiate problem+json when the
 * client asked for it (14.3), otherwise send the full envelope response.
 */
export function respond(
  request: AcceptSource | undefined,
  envelope: Envelope<unknown>,
  init: EnvelopeInit = {},
): Response {
  const problemResponse = negotiateProblem(request, envelope);
  if (problemResponse !== null) {
    fireStop(envelope, request);
    return problemResponse;
  }
  return envelopeResponse(envelope, init);
}
