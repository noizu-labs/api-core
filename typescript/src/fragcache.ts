// fragcache.ts — contract-0.4 sections 1-6: fragment-aware caching flow.
// Owns: Tag/Fragment/Lookup, CacheStore/Invalidator/Purger/Codec/CachePolicy/
// Versioned, CacheConfig, createCacheScope (fetch/invalidate/revalidate),
// NoCacheScopeError.
// Works with: cache.ts (CacheEntry, diagnostics, surrogateKeys), md5.ts,
// server.ts etagMatches. No node:* imports — safe for edge/browser bundles.
// Invariant: api-core owns the FLOW only; a CacheStore owns keys and bytes.

import { cacheDiagnostics, headerGetter, type CacheDiagnostics, type CacheEntry } from "./cache.js";
import { md5Hex } from "./md5.js";
import type { HeaderSource } from "./requestid.js";
import { etagMatches } from "./server.js";

/** One dimension of a fragment, e.g. `{ entity: "user", id: "42" }`. */
export interface Tag {
  entity: string;
  id: string;
}

/** What to cache. Stores canonicalise tag order themselves. */
export interface Fragment {
  name: string;
  tags?: readonly Tag[];
  /** Time to live in seconds; 0 or absent = the store default. */
  ttlSeconds?: number;
  /** Store group; "" or absent = the default store. */
  group?: string;
}

/** What a store returns on a hit. */
export interface Lookup {
  value: Uint8Array;
  entry: CacheEntry;
}

/** Per-call context handed to stores. */
export interface CacheContext {
  /** The request ID of the request being served ("unknown" when none). */
  requestId: string;
}

export interface CacheStore {
  /** A miss is `null`. Rejecting means the backend failed (fail open). */
  get(fragment: Fragment, ctx: CacheContext): Promise<Lookup | null>;
  put(fragment: Fragment, value: Uint8Array, ctx: CacheContext): Promise<CacheEntry>;
}

export interface Invalidator {
  invalidate(tags: readonly Tag[], ctx: CacheContext): Promise<void>;
}

export interface Purger {
  purge(surrogateKeys: readonly string[], ctx: CacheContext): Promise<void>;
}

/** Optional store capability that enables `revalidate`. */
export interface Versioned {
  versions(fragment: Fragment, ctx: CacheContext): Promise<string[]>;
}

export interface Codec {
  encode(value: unknown): Uint8Array;
  decode<T = unknown>(bytes: Uint8Array): T;
}

export interface CachePolicy {
  /** Default true. */
  allowBypass?(request: CacheRequest): boolean;
  /** Default false (SPEC 13.2). */
  allowVtags?(request: CacheRequest): boolean;
}

export interface CacheRequest {
  url: string;
  headers: HeaderSource;
}

/** The zero value `{}` is pass-through: no stores, so every fetch just computes. */
export interface CacheConfig {
  /** Group name to store; "" is the default group. */
  stores?: Readonly<Record<string, CacheStore>>;
  invalidator?: Invalidator;
  purger?: Purger;
  codec?: Codec;
  policy?: CachePolicy;
}

export interface CreateCacheScopeOptions {
  /** Request ID from the 0.2 identity; default "unknown". */
  requestId?: string;
  /** Injectable clock (default `() => new Date()`). */
  now?: () => Date;
}

export interface RevalidateResult {
  /** `W/"<md5>"`, or "" when not available. */
  etag: string;
  notModified: boolean;
}

export class NoCacheScopeError extends Error {
  readonly code = "no_cache_scope";
  constructor() {
    super("no_cache_scope");
    this.name = "NoCacheScopeError";
  }
}

export interface CacheScope {
  readonly cache: CacheConfig;
  readonly request: CacheRequest;
  readonly requestId: string;
  /** SPEC 13 diagnostics computed with the Policy gates. */
  readonly diagnostics: CacheDiagnostics;
  readonly disabled: boolean;
  now(): Date;
  fetch<T>(fragment: Fragment, compute: () => T | Promise<T>): Promise<T>;
  invalidate(...tags: Tag[]): Promise<void>;
  revalidate(...fragments: Fragment[]): Promise<RevalidateResult>;
  /** A copy of the entries recorded so far, in order. */
  entries(): CacheEntry[];
  /** Later fetches compute and record nothing. */
  disable(): void;
}

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder();

/** Default codec: JSON text as UTF-8. */
export const jsonCodec: Codec = {
  encode: (value) => textEncoder.encode(JSON.stringify(value)),
  decode: <T>(bytes: Uint8Array): T => JSON.parse(textDecoder.decode(bytes)) as T,
};

function storeFor(cache: CacheConfig, group: string): CacheStore | undefined {
  const stores = cache.stores;
  return stores !== undefined && Object.hasOwn(stores, group) ? stores[group] : undefined;
}

function isVersioned(store: CacheStore): store is CacheStore & Versioned {
  return typeof (store as Partial<Versioned>).versions === "function";
}

/** Strip RFC 3339 milliseconds: `2026-12-17T12:00:00Z`. */
const rfc3339 = (d: Date): string => d.toISOString().replace(/\.\d{3}Z$/, "Z");

/** Create the per-request scope (contract 3). */
export function createCacheScope(
  cache: CacheConfig,
  request: CacheRequest,
  opts: CreateCacheScopeOptions = {},
): CacheScope {
  const clock = opts.now ?? (() => new Date());
  const requestId = opts.requestId ?? "unknown";
  const policy = cache.policy ?? {};
  const allowBypass = policy.allowBypass ? policy.allowBypass(request) : true;
  const allowVtags = policy.allowVtags ? policy.allowVtags(request) : false;
  const diagnostics = cacheDiagnostics(request, { allowVtags, allowBypass });
  const codec = cache.codec ?? jsonCodec;
  const ctx: CacheContext = { requestId };
  const recorded: CacheEntry[] = [];
  let disabled = false;

  const synthetic = (group: string): CacheEntry => ({
    status: "bypass",
    layer: group === "" ? "default" : group,
    stored_at: rfc3339(clock()),
    expires_at: null,
    ttl_s: null,
    invalidation: [],
    origin_request_id: requestId,
    vtags: [],
  });

  /** Encode + put (contract 4 steps 2 and 5). Returns the entry, or null on any failure. */
  async function store<T>(s: CacheStore, fragment: Fragment, value: T): Promise<CacheEntry | null> {
    try {
      return await s.put(fragment, codec.encode(value), ctx);
    } catch {
      return null;
    }
  }

  const scope: CacheScope = {
    cache,
    request,
    requestId,
    diagnostics,
    get disabled() {
      return disabled;
    },
    now: () => clock(),

    async fetch<T>(fragment: Fragment, compute: () => T | Promise<T>): Promise<T> {
      const group = fragment.group ?? "";
      const s = storeFor(cache, group);
      if (disabled || s === undefined) return await compute();

      if (diagnostics.bypass) {
        const value = await compute();
        const put = await store(s, fragment, value);
        recorded.push(put === null ? synthetic(group) : { ...put, status: "bypass" });
        return value;
      }

      let lookup: Lookup | null | undefined;
      try {
        lookup = await s.get(fragment, ctx);
      } catch {
        const value = await compute();
        recorded.push(synthetic(group));
        return value;
      }

      if (lookup) {
        try {
          const value = codec.decode<T>(lookup.value);
          recorded.push(lookup.entry);
          return value;
        } catch {
          // Decode error: treat as a miss.
        }
      }

      const value = await compute();
      const put = await store(s, fragment, value);
      recorded.push(put === null ? synthetic(group) : put);
      return value;
    },

    async invalidate(...tags: Tag[]): Promise<void> {
      if (cache.invalidator) await cache.invalidator.invalidate(tags, ctx);
      if (cache.purger) {
        const keys = [...new Set(tags.map((t) => `${t.entity}:${t.id}`))].sort();
        await cache.purger.purge(keys, ctx);
      }
    },

    async revalidate(...fragments: Fragment[]): Promise<RevalidateResult> {
      const none: RevalidateResult = { etag: "", notModified: false };
      const stores = fragments.map((f) => storeFor(cache, f.group ?? ""));
      const versioned: Array<[Fragment, CacheStore & Versioned]> = [];
      for (let i = 0; i < fragments.length; i++) {
        const s = stores[i];
        if (s === undefined || !isVersioned(s)) return none;
        versioned.push([fragments[i], s]);
      }
      const vtags: string[] = [];
      for (const [f, s] of versioned) vtags.push(...(await s.versions(f, ctx)));
      const hash = md5Hex([...new Set(vtags)].sort().join("\n"));
      const etag = `W/"${hash}"`;
      return { etag, notModified: etagMatches(headerGetter(request.headers)("if-none-match"), hash) };
    },

    entries: () => [...recorded],
    disable: () => {
      disabled = true;
    },
  };
  return scope;
}
