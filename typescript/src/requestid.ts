// requestid.ts — SPEC.md section 12.2: request identity and tracing at the edge.
// Owns: ID generation, short-id format checks, header sanitizing, traceparent
// parse/create, and the full resolveRequestIdentity edge procedure.
// Works with: standard fetch globals only (crypto.getRandomValues, Headers).
// No node:* imports — safe for Next.js route handlers and edge workers.
// Invariant: an untrusted caller-supplied ID NEVER becomes the request id
// (kept as parent_id, and only when it passes the short-id format check, per
// section 12 footnote 2); all echoed caller strings are control-char-stripped
// and capped at 128 characters (section 12.4).

import { emitStart } from "./observer.js";

/** Base62 alphabet for request IDs (section 12.1 example: `7Xq9mPz2KcB4`). */
const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";

/** A short request ID: exactly 12 base62 characters (section 12.1). */
export const SHORT_ID_REGEX = /^[0-9A-Za-z]{12}$/;

/** The W3C Trace Context header format: `00-<32 hex>-<16 hex>-<2 hex flags>`. */
const TRACEPARENT_REGEX = /^[0-9a-fA-F]{2}-([0-9a-fA-F]{32})-([0-9a-fA-F]{16})-([0-9a-fA-F]{2})$/;

/** Control characters (C0 + DEL + C1), stripped from echoed caller strings. */
const CONTROL_CHARS = /[\u0000-\u001f\u007f-\u009f]/g;

/** The longest echoed caller string: reason, device, session (section 12.4). */
const MAX_ECHO_LENGTH = 128;

/**
 * Generate a fresh request ID: 12 base62 characters via
 * `crypto.getRandomValues` (a global in Node >= 19 — no node:crypto import).
 */
export function generateRequestId(): string {
  const bytes = new Uint8Array(12);
  globalThis.crypto.getRandomValues(bytes);
  let out = "";
  for (let i = 0; i < 12; i++) out += ALPHABET[bytes[i] % ALPHABET.length];
  return out;
}

/** True when `v` is a string in the short request ID format. */
export function isShortId(v: unknown): v is string {
  return typeof v === "string" && SHORT_ID_REGEX.test(v);
}

/**
 * The format check applied to a caller-supplied ID from a trusted caller
 * (section 12.2 step 2). Same rule as isShortId; named for the procedure.
 */
export function isTrustedFormat(v: unknown): v is string {
  return isShortId(v);
}

/**
 * Sanitize a caller-supplied free-text value before logging or echoing it
 * (section 12.4): strip control characters, cap at 128 characters.
 */
export function sanitizeReason(v: string | undefined): string {
  if (typeof v !== "string") return "";
  return v.replace(CONTROL_CHARS, "").slice(0, MAX_ECHO_LENGTH);
}

/** sanitizeReason for `X-Request-Device` / `X-Request-Session` values. */
export const sanitizeIdentifier = sanitizeReason;

/** A parsed W3C traceparent value. */export interface Traceparent {
  /** 32 lowercase hex characters. */
  traceId: string;
  /** 16 lowercase hex characters. */
  spanId: string;
  /** 2 hex characters, for example `01` (sampled). */
  flags: string;
}

/**
 * Parse a `traceparent` header value. Returns null for anything that is not
 * a well-formed W3C Trace Context value; hex is normalized to lowercase.
 */
export function parseTraceparent(v: string | undefined | null): Traceparent | null {
  if (typeof v !== "string") return null;
  const m = TRACEPARENT_REGEX.exec(v.trim());
  if (!m) return null;
  return { traceId: m[1].toLowerCase(), spanId: m[2].toLowerCase(), flags: m[3].toLowerCase() };
}

/** @internal Random lowercase hex of `bytes` bytes. */
export function randomHex(bytes: number): string {
  const buf = new Uint8Array(bytes);
  globalThis.crypto.getRandomValues(buf);
  let out = "";
  for (const b of buf) out += b.toString(16).padStart(2, "0");
  return out;
}

/**
 * Build a `traceparent` header value with the sampled flag (`01`).
 * Falls back to a freshly generated id when an argument is missing or
 * malformed. With no arguments this is a fresh trace root.
 */
export function makeTraceparent(traceId?: string, spanId?: string): string {
  const t = typeof traceId === "string" && /^[0-9a-fA-F]{32}$/.test(traceId)
    ? traceId.toLowerCase()
    : randomHex(16);
  const s = typeof spanId === "string" && /^[0-9a-fA-F]{16}$/.test(spanId)
    ? spanId.toLowerCase()
    : randomHex(8);
  return `00-${t}-${s}-01`;
}

/** The resolved request identity for one inbound request (section 12.2). */
export interface RequestIdentity {
  /** The authoritative request ID for this request. */
  id: string;
  /** The caller-supplied ID, when it was not adopted (untrusted caller). */
  parentId?: string;
  /** The trace ID from the (created or passed-through) traceparent. */
  traceId: string;
  /** The traceparent value to send downstream and in the response. */
  traceparent: string;
  /** The sanitized `X-Request-Reason`. Omitted when absent/empty. */
  reason?: string;
  /** The sanitized `X-Request-Device`. Omitted when absent/empty. */
  deviceId?: string;
  /** The sanitized `X-Request-Session`. Omitted when absent/empty. */
  sessionId?: string;
  /** When the identity was resolved at the edge (ISO 8601 UTC, millisecond precision). */
  receivedAt?: string;
}

export interface ResolveIdentityOptions {
  /** Whether the caller is trusted (API key with the trusted scope, etc.). */
  trusted: boolean;
  /** HTTP method, reported on observer events (contract 5). Optional. */
  method?: string;
  /** Request path, reported on observer events (contract 5). Optional. */
  path?: string;
}

/**
 * Header input for identity resolution. `HeadersInit` is not declared in the
 * TS global scope under this project's `lib` setting, so spell out the
 * accepted shapes; all construct a standard `Headers`.
 */
export type HeaderSource = Headers | Record<string, string> | [string, string][];

/**
 * The section 12.2 edge procedure:
 *
 * 1. Read `X-Request-Id`.
 * 2. Trusted caller + valid short-id format -> keep it.
 * 3. Untrusted caller + a value present -> keep it as `parent_id`, generate a
 *    new request ID. A malformed value is dropped, not echoed (fn 2).
 * 4. No value -> generate a new request ID.
 * 5. Read the `traceparent` header, or create a fresh one.
 * 6/7. The caller sends `id` + `traceparent` downstream and `id` back in
 *    `X-Request-Id` (see requestIdHeaders / envelopeResponse).
 *
 * `reason`, `device_id` and `session_id` are sanitized per section 12.4 and
 * omitted when empty.
 */
function toHeaders(headers: HeaderSource): Headers {
  if (headers instanceof Headers) return headers;
  const h = new Headers();
  const entries: Iterable<[string, string]> = Array.isArray(headers)
    ? headers
    : Object.entries(headers);
  for (const [key, value] of entries) h.append(key, value);
  return h;
}

export function resolveRequestIdentity(
  headers: HeaderSource,
  opts: ResolveIdentityOptions,
): RequestIdentity {
  const receivedMs = Date.now();
  const h = toHeaders(headers);
  const rawId = h.get("x-request-id") ?? undefined;

  let id: string;
  let parentId: string | undefined;
  if (opts.trusted && isTrustedFormat(rawId)) {
    id = rawId;
  } else if (rawId !== undefined && rawId !== "") {
    // Untrusted (or malformed) caller value: correlation only, never authority.
    if (isShortId(rawId)) parentId = rawId;
    id = generateRequestId();
  } else {
    id = generateRequestId();
  }

  const parsed = parseTraceparent(h.get("traceparent"));
  const traceparent = parsed ? `00-${parsed.traceId}-${parsed.spanId}-${parsed.flags}` : makeTraceparent();
  const traceId = parsed ? parsed.traceId : traceparent.slice(3, 35);

  const identity: RequestIdentity = { id, traceId, traceparent, receivedAt: new Date(receivedMs).toISOString() };
  if (parentId !== undefined) identity.parentId = parentId;
  const reason = sanitizeReason(h.get("x-request-reason") ?? undefined);
  const deviceId = sanitizeIdentifier(h.get("x-request-device") ?? undefined);
  const sessionId = sanitizeIdentifier(h.get("x-request-session") ?? undefined);
  if (reason !== "") identity.reason = reason;
  if (deviceId !== "") identity.deviceId = deviceId;
  if (sessionId !== "") identity.sessionId = sessionId;
  emitStart({
    request_id: identity.id,
    parent_id: identity.parentId ?? null,
    trace_id: identity.traceId,
    method: opts.method ?? "",
    path: opts.path ?? "",
    received_at: identity.receivedAt as string,
  });
  return identity;
}
