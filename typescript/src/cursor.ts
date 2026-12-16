// cursor.ts — contract-0.3 section 1: signed cursor codec, filter hash,
// page parameters and the RFC 8288 Link header (SPEC.md section 11).
// Owns: createCursorCodec, filterHash, parsePageParams, linkHeader, cursorProblem.
// Works with: Web Crypto only (globalThis.crypto.subtle) — no node:* imports,
// so the main entry stays edge/browser safe. The cost is that encode/decode/
// filterHash are async.
// Invariant: verification never re-serialises JSON; the HMAC covers the text
// that was transmitted (contract 1.2). Signature checks use subtle.verify,
// which is constant-time.

import type { Page } from "./page.js";
import type { Problem } from "./problem.js";
import { problem } from "./build.js";

const encoder = new TextEncoder();
const MAX_TOKEN_BYTES = 2048;
const MIN_KEY_BYTES = 32;
type HmacKey = Awaited<ReturnType<typeof globalThis.crypto.subtle.importKey>>;

/** One scalar of a cursor sort key. Floats are not supported (stringify them). */
export type CursorScalar = string | number | boolean | null;

/** The decoded cursor payload (contract 1.1). */
export interface Cursor {
  /** Direction. */
  d: "next" | "prev";
  /** Filter hash (see filterHash). */
  h: string;
  /** Last item ID. */
  id: string;
  /** Sort key. */
  k: CursorScalar[];
  /** Pinned anchor ID (SPEC 11.5 include mode). */
  p?: string;
}

export type CursorErrorCode = "request.invalid_cursor" | "request.cursor_mismatch";

export type CursorDecodeResult =
  | { ok: true; cursor: Cursor }
  | { ok: false; code: CursorErrorCode };

export interface CursorCodecOptions {
  /** keys[0] signs; every key verifies (rotation). Strings are UTF-8 bytes. Signing key >= 32 bytes. */
  keys: ReadonlyArray<string | Uint8Array>;
}

export interface CursorCodec {
  /** Mint a `c1.` token. Throws on a malformed cursor (programmer error). */
  encode(cursor: Cursor): Promise<string>;
  /** Verify and parse a token; never throws on bad input. */
  decode(token: string, opts?: { expectedHash?: string }): Promise<CursorDecodeResult>;
}

// ── base64url (RFC 4648 section 5, no padding) ──────────────────────

export function b64urlEncode(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/** Strict base64url decode (no padding, URL alphabet). Returns null on any violation. */
export function b64urlDecode(text: string): Uint8Array | null {
  if (!/^[A-Za-z0-9_-]*$/.test(text) || text.length % 4 === 1) return null;
  const padded = text.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((text.length + 3) % 4);
  try {
    const bin = atob(padded);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  } catch {
    return null;
  }
}

const keyBytes = (k: string | Uint8Array): Uint8Array => (typeof k === "string" ? encoder.encode(k) : k);

// ── codec ───────────────────────────────────────────────────────────

const isScalar = (v: unknown): v is CursorScalar =>
  v === null || typeof v === "string" || typeof v === "boolean" || (typeof v === "number" && Number.isSafeInteger(v));

function assertCursor(c: Cursor): void {
  const okShape =
    (c.d === "next" || c.d === "prev") &&
    typeof c.h === "string" &&
    typeof c.id === "string" &&
    Array.isArray(c.k) &&
    c.k.every(isScalar) &&
    (c.p === undefined || typeof c.p === "string");
  if (!okShape) throw new TypeError("cursor: expected {d: next|prev, h: string, id: string, k: scalar[] (strings, integers, booleans, null), p?: string}");
}

/**
 * Build a cursor codec (contract 1.1/1.2). `keys[0]` signs (>= 32 bytes);
 * every key verifies, so rotation = prepend the new key.
 */
export function createCursorCodec(opts: CursorCodecOptions): CursorCodec {
  if (!opts || !Array.isArray(opts.keys) || opts.keys.length === 0) {
    throw new TypeError("createCursorCodec: keys must be a non-empty array");
  }
  const raw = opts.keys.map(keyBytes);
  if (raw[0].length < MIN_KEY_BYTES) {
    throw new RangeError(`createCursorCodec: signing key must be at least ${MIN_KEY_BYTES} bytes`);
  }
  const imported = new Map<number, Promise<HmacKey>>();
  const cryptoKey = (i: number): Promise<HmacKey> => {
    let p = imported.get(i);
    if (p === undefined) {
      p = globalThis.crypto.subtle.importKey("raw", raw[i], { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
      imported.set(i, p);
    }
    return p;
  };

  return {
    async encode(cursor) {
      assertCursor(cursor);
      const payload: Record<string, unknown> = { d: cursor.d, h: cursor.h, id: cursor.id, k: cursor.k };
      if (cursor.p !== undefined) payload.p = cursor.p;
      const body = "c1." + b64urlEncode(encoder.encode(JSON.stringify(payload)));
      const sig = await globalThis.crypto.subtle.sign("HMAC", await cryptoKey(0), encoder.encode(body));
      return `${body}.${b64urlEncode(new Uint8Array(sig))}`;
    },

    async decode(token, dopts = {}) {
      const invalid = { ok: false, code: "request.invalid_cursor" } as const;
      if (typeof token !== "string" || encoder.encode(token).length > MAX_TOKEN_BYTES) return invalid;
      if (!token.startsWith("c1.")) return invalid;
      const parts = token.slice(3).split(".");
      if (parts.length !== 2 || parts[0] === "" || parts[1] === "") return invalid;
      const sig = b64urlDecode(parts[1]);
      if (sig === null) return invalid;
      const body = encoder.encode("c1." + parts[0]);
      let verified = false;
      for (let i = 0; i < raw.length; i++) {
        if (await globalThis.crypto.subtle.verify("HMAC", await cryptoKey(i), sig, body)) {
          verified = true;
          break;
        }
      }
      if (!verified) return invalid;

      const bytes = b64urlDecode(parts[0]);
      if (bytes === null) return invalid;
      let parsed: unknown;
      try {
        parsed = JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
      } catch {
        return invalid;
      }
      if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) return invalid;
      const o = parsed as Record<string, unknown>;
      if (
        (o.d !== "next" && o.d !== "prev") ||
        typeof o.h !== "string" ||
        typeof o.id !== "string" ||
        !Array.isArray(o.k) ||
        !o.k.every(isScalar) ||
        (o.p !== undefined && typeof o.p !== "string")
      ) {
        return invalid;
      }
      const cursor: Cursor = { d: o.d, h: o.h, id: o.id, k: o.k as CursorScalar[] };
      if (o.p !== undefined) cursor.p = o.p;
      if (dopts.expectedHash !== undefined && dopts.expectedHash !== cursor.h) {
        return { ok: false, code: "request.cursor_mismatch" };
      }
      return { ok: true, cursor };
    },
  };
}

/** The catalog Problem (status 400) for a failed decode; `parameter` defaults to `after`. */
export function cursorProblem(code: CursorErrorCode, parameter = "after"): Problem {
  return problem(code, { parameter });
}

// ── filter hash (contract 1.3) ──────────────────────────────────────

const PAGINATION_KEYS = new Set(["after", "before", "limit", "anchor", "anchor_mode", "anchor_side", "anchor_at", "include"]);

/** Query parameters: `map<string, list<string>>`, a single string per key, or URLSearchParams. */
export type QueryParams = Record<string, string | readonly string[]> | URLSearchParams;

function entriesOf(params: QueryParams): Array<[string, string]> {
  const out: Array<[string, string]> = [];
  if (params instanceof URLSearchParams) {
    params.forEach((v, k) => out.push([k, v]));
    return out;
  }
  for (const [k, v] of Object.entries(params)) {
    if (typeof v === "string") out.push([k, v]);
    else for (const item of v) out.push([k, item]);
  }
  return out;
}

function compareBytes(a: Uint8Array, b: Uint8Array): number {
  const n = Math.min(a.length, b.length);
  for (let i = 0; i < n; i++) if (a[i] !== b[i]) return a[i] - b[i];
  return a.length - b.length;
}

const netstring = (b: Uint8Array): Uint8Array => {
  const head = encoder.encode(`${b.length}:`);
  const out = new Uint8Array(head.length + b.length + 1);
  out.set(head, 0);
  out.set(b, head.length);
  out[out.length - 1] = 0x2c; // ","
  return out;
};

/** SHA-256 over the canonical, pagination-free query; 22-character base64url (contract 1.3). */
export async function filterHash(params: QueryParams): Promise<string> {
  const pairs = entriesOf(params)
    .filter(([k]) => !PAGINATION_KEYS.has(k))
    .map(([k, v]) => [encoder.encode(k), encoder.encode(v)] as const)
    .sort((a, b) => compareBytes(a[0], b[0]) || compareBytes(a[1], b[1]));
  const chunks: Uint8Array[] = [];
  for (const [k, v] of pairs) chunks.push(netstring(k), netstring(v));
  const buf = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0));
  let off = 0;
  for (const c of chunks) {
    buf.set(c, off);
    off += c.length;
  }
  const digest = await globalThis.crypto.subtle.digest("SHA-256", buf);
  return b64urlEncode(new Uint8Array(digest).subarray(0, 16));
}

// ── page parameters (contract 1.4) ──────────────────────────────────

export interface PageParamsOptions {
  defaultLimit: number;
  maxLimit: number;
}

export type PageParamsResult =
  | { ok: true; limit: number; after: string | null; before: string | null }
  | { ok: false; code: "request.malformed"; parameter: "limit" | "after" | "before"; message: string };

function first(params: QueryParams, key: string): string | null {
  if (params instanceof URLSearchParams) return params.get(key);
  const v = params[key];
  if (v === undefined) return null;
  if (typeof v === "string") return v;
  return v.length > 0 ? v[0] : null;
}

/** Parse `limit` / `after` / `before` (SPEC 11.2). `limit` is clamped to `maxLimit`. */
export function parsePageParams(query: QueryParams, opts: PageParamsOptions): PageParamsResult {
  const limitRaw = first(query, "limit");
  const after = first(query, "after");
  const before = first(query, "before");
  let limit = opts.defaultLimit;
  if (limitRaw !== null) {
    if (!/^[0-9]+$/.test(limitRaw) || Number(limitRaw) < 1) {
      return { ok: false, code: "request.malformed", parameter: "limit", message: "limit must be a positive integer" };
    }
    limit = Math.min(Number(limitRaw), opts.maxLimit);
  }
  if (after !== null && before !== null) {
    return { ok: false, code: "request.malformed", parameter: "before", message: "after and before cannot be combined" };
  }
  return { ok: true, limit, after, before };
}

/** The 400 Problem for a failed parsePageParams. */
export function pageParamsProblem(r: Extract<PageParamsResult, { ok: false }>): Problem {
  return problem(r.code, { message: r.message, parameter: r.parameter });
}

// ── Link header (contract 1.5) ──────────────────────────────────────

/**
 * RFC 8288 `Link` value with rel="next" / rel="prev" built from `pagination`
 * (SPEC 11.4). Existing query params of `baseUrl` are kept except `after`,
 * `before` and `limit`. Returns "" when neither cursor exists.
 */
export function linkHeader(baseUrl: string, pagination: Pick<Page, "limit" | "next" | "prev">): string {
  const absolute = /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(baseUrl);
  const build = (name: "after" | "before", cursor: string): string => {
    const u = new URL(baseUrl, "http://link.invalid");
    u.searchParams.delete("after");
    u.searchParams.delete("before");
    u.searchParams.delete("limit");
    u.searchParams.set(name, cursor);
    u.searchParams.set("limit", String(pagination.limit));
    u.hash = "";
    return absolute ? u.href : u.pathname + u.search;
  };
  const links: string[] = [];
  if (pagination.next) links.push(`<${build("after", pagination.next)}>; rel="next"`);
  if (pagination.prev) links.push(`<${build("before", pagination.prev)}>; rel="prev"`);
  return links.join(", ");
}
