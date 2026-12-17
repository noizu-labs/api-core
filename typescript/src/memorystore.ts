// memorystore.ts — contract-0.4 section 8: built-in in-process store.
// Owns: MemoryStore (CacheStore + Invalidator + Versioned), injectable clock.
// Works with: fragcache.ts types, cache.ts formatVtag. No node:* imports.
// Invariant: for tests, demos and single-process apps; it is not Fragmented Keys.

import { formatVtag, type CacheEntry } from "./cache.js";
import type { CacheContext, CacheStore, Fragment, Invalidator, Lookup, Tag, Versioned } from "./fragcache.js";

export interface MemoryStoreOptions {
  /** Injectable clock; default `() => new Date()`. */
  now?: () => Date;
  /** TTL in seconds applied when a fragment has none; 0 = no expiry. */
  defaultTtlSeconds?: number;
}

interface Stored {
  value: Uint8Array;
  storedAt: number;
  expiresAt: number | null;
  ttlSeconds: number;
  origin: string;
  vtags: string[];
  hasTags: boolean;
}

const rfc3339 = (ms: number): string => new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");

export class MemoryStore implements CacheStore, Invalidator, Versioned {
  private readonly now: () => Date;
  private readonly defaultTtl: number;
  private readonly versionMap = new Map<string, number>();
  private readonly data = new Map<string, Stored>();

  constructor(opts: MemoryStoreOptions = {}) {
    this.now = opts.now ?? (() => new Date());
    this.defaultTtl = opts.defaultTtlSeconds ?? 0;
  }

  private version(t: Tag): number {
    return this.versionMap.get(`${t.entity}:${t.id}`) ?? 1;
  }

  private vtags(f: Fragment): string[] {
    const set = new Set((f.tags ?? []).map((t) => formatVtag(t.entity, t.id, this.version(t))));
    return [...set].sort();
  }

  private key(f: Fragment): { key: string; vtags: string[] } {
    const vtags = this.vtags(f);
    return { key: `${f.name}|${vtags.join(",")}`, vtags };
  }

  private entry(status: "hit" | "miss", s: Stored): CacheEntry {
    const invalidation: CacheEntry["invalidation"] = [];
    if (s.ttlSeconds > 0) invalidation.push("ttl");
    if (s.hasTags) invalidation.push("vtag");
    return {
      status,
      layer: "memory",
      stored_at: rfc3339(s.storedAt),
      expires_at: s.expiresAt === null ? null : rfc3339(s.expiresAt),
      ttl_s: s.ttlSeconds > 0 ? s.ttlSeconds : null,
      invalidation,
      origin_request_id: s.origin,
      vtags: s.vtags,
    };
  }

  async get(fragment: Fragment, _ctx: CacheContext): Promise<Lookup | null> {
    const { key } = this.key(fragment);
    const s = this.data.get(key);
    if (s === undefined) return null;
    if (s.expiresAt !== null && this.now().getTime() >= s.expiresAt) {
      this.data.delete(key);
      return null;
    }
    return { value: s.value, entry: this.entry("hit", s) };
  }

  async put(fragment: Fragment, value: Uint8Array, ctx: CacheContext): Promise<CacheEntry> {
    const { key, vtags } = this.key(fragment);
    const ttl = fragment.ttlSeconds && fragment.ttlSeconds > 0 ? fragment.ttlSeconds : this.defaultTtl;
    const storedAt = this.now().getTime();
    const s: Stored = {
      value,
      storedAt,
      expiresAt: ttl > 0 ? storedAt + ttl * 1000 : null,
      ttlSeconds: ttl,
      origin: ctx.requestId,
      vtags,
      hasTags: vtags.length > 0,
    };
    this.data.set(key, s);
    return this.entry("miss", s);
  }

  async invalidate(tags: readonly Tag[], _ctx?: CacheContext): Promise<void> {
    for (const k of new Set(tags.map((t) => `${t.entity}:${t.id}`))) {
      this.versionMap.set(k, (this.versionMap.get(k) ?? 1) + 1);
    }
  }

  async versions(fragment: Fragment, _ctx: CacheContext): Promise<string[]> {
    return this.vtags(fragment);
  }
}
