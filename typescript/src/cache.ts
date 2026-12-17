// cache.ts — contract-0.3 section 4: cache metadata (SPEC.md section 13).
// Owns: aggregateCache, itemCache, withItemCache, cacheDiagnostics,
// formatVtag, parseVtag, surrogateKeys, cdnTagHeader.
// Works with: standard fetch globals only — no node:* imports.
// Invariant: this module BUILDS meta.cache; it never stores anything.

import type { CacheMeta } from "./meta.js";
import type { HeaderSource } from "./requestid.js";

export type CacheStatus = "hit" | "miss" | "stale" | "revalidated" | "bypass";
export type CacheInvalidation = CacheMeta["invalidation"][number];

/** One cache lookup's facts (contract 4.1). */
export interface CacheEntry {
  status: CacheStatus;
  layer: string;
  stored_at: string;
  expires_at: string | null;
  ttl_s: number | null;
  invalidation: CacheInvalidation[];
  origin_request_id: string;
  vtags?: string[];
}

export interface AggregateCacheOptions {
  /** The reference time for age_s: Date, epoch ms or RFC 3339 string. */
  now: Date | number | string;
  /** Include the vtag union. Default false (omitted from the output). */
  vtags?: boolean;
}

const ms = (v: Date | number | string): number => (v instanceof Date ? v.getTime() : typeof v === "number" ? v : Date.parse(v));

/** Aggregate entries into one `meta.cache` object; null for an empty list. */
export function aggregateCache(entries: readonly CacheEntry[], opts: AggregateCacheOptions): CacheMeta | null {
  if (entries.length === 0) return null;
  const now = ms(opts.now);
  const status = entries.every((e) => e.status === entries[0].status) ? entries[0].status : "partial";

  const layers: string[] = [];
  for (const e of entries) if (!layers.includes(e.layer)) layers.push(e.layer);

  let earliest = entries[0];
  for (const e of entries) if (ms(e.stored_at) < ms(earliest.stored_at)) earliest = e;

  let expires: string | null = null;
  for (const e of entries) {
    if (e.expires_at !== null && (expires === null || ms(e.expires_at) < ms(expires))) expires = e.expires_at;
  }
  const ttls = entries.map((e) => e.ttl_s).filter((t): t is number => t !== null);

  const out: CacheMeta = {
    status,
    layer: layers.join("+"),
    stored_at: earliest.stored_at,
    expires_at: expires,
    ttl_s: ttls.length > 0 ? Math.min(...ttls) : null,
    age_s: Math.max(0, Math.floor((now - ms(earliest.stored_at)) / 1000)),
    invalidation: [...new Set(entries.flatMap((e) => e.invalidation))].sort(),
    origin_request_id: earliest.origin_request_id,
  };
  if (opts.vtags === true) out.vtags = [...new Set(entries.flatMap((e) => e.vtags ?? []))].sort();
  return out;
}

/** The per-item `_cache` object for one entry (never `partial`). */
export function itemCache(entry: CacheEntry, opts: AggregateCacheOptions): CacheMeta {
  return aggregateCache([entry], opts) as CacheMeta;
}

/** Copies of `items` with `_cache` added; `entries[i]` goes on `items[i]`. */
export function withItemCache<T extends object>(
  items: readonly T[],
  entries: readonly CacheEntry[],
  opts: AggregateCacheOptions,
): Array<T & { _cache: CacheMeta }> {
  if (items.length !== entries.length) {
    throw new RangeError(`withItemCache: ${items.length} items but ${entries.length} entries`);
  }
  return items.map((item, i) => ({ ...item, _cache: itemCache(entries[i], opts) }));
}

// ── request diagnostics (contract 4.2) ──────────────────────────────

export interface CacheDiagnostics {
  items: boolean;
  vtags: boolean;
  bypass: boolean;
  vary: string[];
}

export interface CacheDiagnosticsOptions {
  allowVtags?: boolean;
  allowBypass?: boolean;
}

/** Case-insensitive header lookup over any HeaderSource (internal helper, not re-exported from index). */
export function headerGetter(headers: HeaderSource): (name: string) => string | null {
  if (headers instanceof Headers) return (n) => headers.get(n);
  const lower = new Map<string, string>();
  const entries: Iterable<[string, string]> = Array.isArray(headers) ? headers : Object.entries(headers);
  for (const [k, v] of entries) {
    const key = k.toLowerCase();
    lower.set(key, lower.has(key) ? `${lower.get(key)}, ${v}` : v);
  }
  return (n) => lower.get(n.toLowerCase()) ?? null;
}

/** Read the SPEC 13 diagnostics switches off a request (`Request` or `{ url, headers }`). */
export function cacheDiagnostics(
  request: { url: string; headers: HeaderSource },
  opts: CacheDiagnosticsOptions = {},
): CacheDiagnostics {
  const { allowVtags = false, allowBypass = true } = opts;
  const get = headerGetter(request.headers);
  const include = new URL(request.url, "http://diag.invalid").searchParams
    .getAll("include")
    .flatMap((v) => v.split(","))
    .map((v) => v.trim());
  const diag = get("x-cache-diagnostic");
  const items = include.includes("cache.items") || (diag !== null && diag.trim().toLowerCase() === "items");
  const vtags = include.includes("cache.vtags") && allowVtags;
  const cc = get("cache-control");
  const bypass =
    allowBypass &&
    cc !== null &&
    cc.split(",").some((d) => d.trim().toLowerCase() === "no-cache");
  const vary: string[] = [];
  if (diag !== null) vary.push("X-Cache-Diagnostic");
  if (bypass) vary.push("Cache-Control");
  return { items, vtags, bypass, vary };
}

// ── vtags and CDN tags (contract 4.3) ───────────────────────────────

/** `entity:id@v<version>`. */
export function formatVtag(entity: string, id: string, version: number | string): string {
  if (typeof version === "string" && !VTAG_VERSION.test(version)) {
    throw new TypeError(`formatVtag: version "${version}" must match [0-9]+(\\.[0-9]+)?`);
  }
  return `${entity}:${id}@v${version}`;
}

/** Version grammar after the last `@v`: digits, optionally one `.` and more digits. */
const VTAG_VERSION = /^[0-9]+(\.[0-9]+)?$/;

export interface Vtag {
  entity: string;
  id: string;
  /** Integer for digit-only versions; `Number(versionText)` for decimal ones. */
  version: number;
  /** The exact version text (authoritative; `"5.0"` and `"5"` differ here). */
  versionText: string;
}

/** Parse `entity:id@v<n>` (n integer or decimal); throws TypeError when malformed. */
export function parseVtag(tag: string): Vtag {
  const colon = tag.indexOf(":");
  const at = tag.lastIndexOf("@v");
  if (colon > 0 && at > colon + 1) {
    const text = tag.slice(at + 2);
    if (VTAG_VERSION.test(text)) {
      return { entity: tag.slice(0, colon), id: tag.slice(colon + 1, at), version: Number(text), versionText: text };
    }
  }
  throw new TypeError(`parseVtag: malformed vtag "${tag}"`);
}

/** Unversioned `entity:id` tags, unique and sorted. */
export function surrogateKeys(vtags: readonly string[]): string[] {
  return [...new Set(vtags.map((t) => { const v = parseVtag(t); return `${v.entity}:${v.id}`; }))].sort();
}

export type CdnTagHeader = "Surrogate-Key" | "Cache-Tag";

/** `[name, value]` for the CDN header: Surrogate-Key is space-separated, Cache-Tag comma-separated. */
export function cdnTagHeader(vtags: readonly string[], header: CdnTagHeader = "Surrogate-Key"): [string, string] {
  const keys = surrogateKeys(vtags);
  return [header, keys.join(header === "Cache-Tag" ? "," : " ")];
}
