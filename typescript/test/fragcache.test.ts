import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  createCacheScope, envelopeResponse, one, MemoryStore, NoCacheScopeError, VERSION,
} from "../src/index.js";
import type {
  CacheConfig, CacheEntry, CacheMeta, CacheStore, Codec, Fragment, Resource, Tag,
} from "../src/index.js";
import { md5Hex } from "../src/md5.js";
import {
  runWithCacheScope, currentCacheScope, fetchFragment, invalidateTags,
  envelopeResponse as nodeEnvelopeResponse, respond as nodeRespond,
} from "../src/node.js";

const v = JSON.parse(readFileSync(new URL("../../fixtures/vectors/cache-0.4.json", import.meta.url), "utf8"));
const REQ = { url: "https://api.test/things", headers: {} as Record<string, string> };
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const json = async (r: Response): Promise<any> => r.json();
const NOW = new Date("2026-12-17T12:00:00Z");
const frag: Fragment = { name: "profile", tags: [{ entity: "user", id: "42" }], ttlSeconds: 60 };

function entry(status: CacheEntry["status"]): CacheEntry {
  return {
    status, layer: "fake", stored_at: "2026-12-17T11:59:00Z", expires_at: null, ttl_s: null,
    invalidation: ["vtag"], origin_request_id: "origin", vtags: ["user:42@v1"],
  };
}

describe("md5 (RFC 1321 test suite)", () => {
  const rfc: Array<[string, string]> = [
    ["", "d41d8cd98f00b204e9800998ecf8427e"],
    ["a", "0cc175b9c0f1b6a831c399e269772661"],
    ["abc", "900150983cd24fb0d6963f7d28e17f72"],
    ["message digest", "f96b697d7cb7938d525a2f31aaf161d0"],
    ["abcdefghijklmnopqrstuvwxyz", "c3fcd3d76192e4007dfb496cca67e13b"],
    ["ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", "d174ab98d277d9f5a5611c2c9f419d9f"],
    ["12345678901234567890123456789012345678901234567890123456789012345678901234567890", "57edf4a22be3c955ac49da2e2107b67a"],
  ];
  for (const [input, hex] of rfc) it(`md5(${JSON.stringify(input.slice(0, 20))})`, () => expect(md5Hex(input)).toBe(hex));
  it("handles the 55/56/63/64/65 byte padding boundaries", () => {
    // Reference values from node:crypto (test-only import).
    return import("node:crypto").then(({ createHash }) => {
      for (const n of [54, 55, 56, 57, 63, 64, 65, 119, 120, 1000]) {
        const s = "x".repeat(n);
        expect(md5Hex(s)).toBe(createHash("md5").update(s).digest("hex"));
      }
      expect(md5Hex("héllo ✓")).toBe(createHash("md5").update("héllo ✓").digest("hex"));
    });
  });
});

describe("fetch decision table (vectors)", () => {
  for (const c of v.fetch) {
    it(c.name, async () => {
      const i = c.input;
      const counters = { compute: 0, put: 0 };
      const fake: CacheStore = {
        async get() {
          if (i.get === "error") throw new Error("get failed");
          if (i.get === "miss") return null;
          return { value: new TextEncoder().encode(JSON.stringify("cached")), entry: entry("hit") };
        },
        async put() {
          counters.put++;
          if (i.put === "error") throw new Error("put failed");
          return entry("miss");
        },
      };
      const codec: Codec = {
        encode: (x) => new TextEncoder().encode(JSON.stringify(x)),
        decode: <T,>(b: Uint8Array): T => {
          if (i.decode === "error") throw new Error("decode failed");
          return JSON.parse(new TextDecoder().decode(b)) as T;
        },
      };
      const cfg: CacheConfig = { stores: i.store ? { "": fake } : {}, codec };
      const headers: Record<string, string> = i.bypass ? { "cache-control": "no-cache" } : {};
      const scope = createCacheScope(cfg, { url: REQ.url, headers }, { requestId: "req1", now: () => NOW });
      if (i.disabled) scope.disable();
      const compute = async () => {
        counters.compute++;
        if (i.compute === "error") throw new Error("compute failed");
        return "computed";
      };

      let result: string;
      try {
        // "scope: false" == the caller has no scope; fetching without one just computes.
        result = i.scope ? await scope.fetch(frag, compute) : await compute();
      } catch {
        result = "error";
      }
      expect(result).toBe(c.expect.result);
      expect(counters.compute).toBe(c.expect.compute_calls);
      expect(counters.put).toBe(c.expect.put_calls);
      const rec = scope.entries();
      if (c.expect.recorded_status === null) {
        expect(rec).toHaveLength(0);
      } else {
        expect(rec).toHaveLength(1);
        expect(rec[0].status).toBe(c.expect.recorded_status);
        const isSynthetic = rec[0].layer === "default" && rec[0].vtags?.length === 0 && rec[0].invalidation.length === 0;
        expect(isSynthetic).toBe(c.expect.recorded_synthetic);
        if (isSynthetic) {
          expect(rec[0]).toEqual({
            status: "bypass", layer: "default", stored_at: "2026-12-17T12:00:00Z", expires_at: null,
            ttl_s: null, invalidation: [], origin_request_id: "req1", vtags: [],
          });
        }
      }
    });
  }

  it("synthetic entry uses the group name as layer", async () => {
    const bad: CacheStore = { get: async () => { throw new Error("x"); }, put: async () => entry("miss") };
    const scope = createCacheScope({ stores: { edge: bad } }, REQ, { now: () => NOW });
    await scope.fetch({ name: "n", group: "edge" }, () => 1);
    expect(scope.entries()[0].layer).toBe("edge");
    expect(scope.entries()[0].origin_request_id).toBe("unknown");
  });

  it("a group named like an Object.prototype key has no store", async () => {
    const scope = createCacheScope({ stores: {} }, REQ);
    expect(await scope.fetch({ name: "n", group: "constructor" }, () => 7)).toBe(7);
    expect(scope.entries()).toHaveLength(0);
  });
});

describe("invalidate decision table (vectors)", () => {
  for (const c of v.invalidate) {
    it(c.name, async () => {
      const i = c.input;
      let invCalls = 0;
      let purgeCalls = 0;
      let purgeKeys: readonly string[] | null = null;
      const cfg: CacheConfig = {};
      if (i.invalidator !== "none") {
        cfg.invalidator = { invalidate: async () => { invCalls++; if (i.invalidator === "error") throw new Error("invalidator"); } };
      }
      if (i.purger !== "none") {
        cfg.purger = { purge: async (keys) => { purgeCalls++; purgeKeys = keys; if (i.purger === "error") throw new Error("purger"); } };
      }
      const scope = createCacheScope(cfg, REQ);
      let error: string | null = null;
      try {
        if (!i.scope) await invalidateTags(...(i.tags as Tag[])); // /node, no scope installed
        else await scope.invalidate(...(i.tags as Tag[]));
      } catch (e) {
        error = e instanceof NoCacheScopeError ? (e as NoCacheScopeError).code : (e as Error).message;
      }
      expect(error).toBe(c.expect.error);
      expect(invCalls).toBe(c.expect.invalidator_calls);
      expect(purgeCalls).toBe(c.expect.purge_calls);
      expect(purgeKeys).toEqual(c.expect.purge_keys);
    });
  }
});

describe("revalidate (vectors)", () => {
  const storeWith = (vtags: string[]) => ({ get: async () => null, put: async () => entry("miss"), versions: async () => vtags });
  for (const c of v.revalidate_etag) {
    it(`etag: ${c.name}`, async () => {
      // One fragment per vtag to prove the union is sorted + de-duplicated.
      const stores: Record<string, CacheStore> = {};
      const frags: Fragment[] = c.vtags.map((t: string, idx: number) => { stores[`g${idx}`] = storeWith([t]); return { name: "n", group: `g${idx}` }; });
      const scope = createCacheScope({ stores }, REQ);
      const r = await scope.revalidate(...frags);
      expect(r.etag).toBe(c.etag);
      expect(r.notModified).toBe(false);
    });
  }
  for (const c of v.revalidate_match) {
    it(`match: ${c.name}`, async () => {
      const headers: Record<string, string> = c.if_none_match === null ? {} : { "if-none-match": c.if_none_match };
      const scope = createCacheScope({ stores: { "": storeWith(["user:42@v3", "org:7@v1"]) } }, { url: REQ.url, headers });
      const r = await scope.revalidate({ name: "n" });
      expect(r.etag).toBe(c.etag);
      expect(r.notModified).toBe(c.not_modified);
    });
  }
  it("a store without Versioned yields no etag", async () => {
    const plain: CacheStore = { get: async () => null, put: async () => entry("miss") };
    const scope = createCacheScope({ stores: { "": plain } }, REQ);
    expect(await scope.revalidate({ name: "n" })).toEqual({ etag: "", notModified: false });
  });
  it("a Versions error propagates", async () => {
    const bad = { get: async () => null, put: async () => entry("miss"), versions: async () => { throw new Error("boom"); } };
    const scope = createCacheScope({ stores: { "": bad } }, REQ);
    await expect(scope.revalidate({ name: "n" })).rejects.toThrow("boom");
  });
});

describe("render integration (vectors)", () => {
  const user = (): Resource => ({ kind: "user", ref: "ref.user.42", version: "v1" });
  const handlerMeta: CacheMeta = {
    status: "hit", layer: "handler", stored_at: "2026-12-17T11:00:00Z", expires_at: null, ttl_s: null,
    age_s: 1, invalidation: [], origin_request_id: "h",
  };
  const optionMeta: CacheMeta = { ...handlerMeta, layer: "option" };

  for (const c of v.render) {
    it(c.name, async () => {
      const i = c.input;
      const store = new MemoryStore({ now: () => NOW });
      const scope = createCacheScope({ stores: { "": store } }, REQ, { now: () => NOW, requestId: "r1" });
      for (let n = 0; n < i.entries; n++) {
        await scope.fetch({ name: `f${n}`, tags: [{ entity: "user", id: "42" }] }, () => n);
      }
      const env = one(user(), { meta: { cache: i.handler_meta ? handlerMeta : null } });
      const init: Parameters<typeof envelopeResponse>[1] = {};
      if (i.scope) init.cacheScope = scope;
      if (i.option === "cache_meta") init.cacheMeta = optionMeta;
      if (i.option === "no_cache_meta") init.noCacheMeta = true;
      if (i.surrogate_option === "explicit") init.vtags = ["org:7@v1"];
      if (i.surrogate_option === "without") init.noSurrogateKeys = true;
      const res = envelopeResponse(env, init);
      const body = await json(res);
      const expectCache = {
        option: optionMeta, null: null, handler: handlerMeta, unchanged: null,
      } as Record<string, CacheMeta | null>;
      if (c.expect.meta_cache === "aggregate") {
        expect(body.meta.cache).toMatchObject({ status: "miss", layer: "memory", origin_request_id: "r1" });
      } else {
        expect(body.meta.cache).toEqual(expectCache[c.expect.meta_cache]);
      }
      const sk = res.headers.get("surrogate-key");
      if (c.expect.surrogate === "auto") expect(sk).toBe("user:42");
      else if (c.expect.surrogate === "explicit") expect(sk).toBe("org:7");
      else expect(sk).toBeNull();
    });
  }
});

describe("MemoryStore end to end", () => {
  it("miss, hit, invalidate, miss with vtags v1 -> v2, then render", async () => {
    let clock = NOW;
    const store = new MemoryStore({ now: () => clock });
    const cfg: CacheConfig = { stores: { "": store }, invalidator: store, policy: { allowVtags: () => true } };
    const user: Fragment = { name: "profile", tags: [{ entity: "user", id: "42" }], ttlSeconds: 300 };
    let calls = 0;
    const compute = () => ({ n: ++calls });

    const r1 = createCacheScope(cfg, { url: `${REQ.url}?include=cache.vtags`, headers: {} }, { requestId: "r1", now: () => clock });
    expect(await r1.fetch(user, compute)).toEqual({ n: 1 });
    expect(r1.entries()[0]).toMatchObject({
      status: "miss", layer: "memory", ttl_s: 300, invalidation: ["ttl", "vtag"], vtags: ["user:42@v1"],
      origin_request_id: "r1", stored_at: "2026-12-17T12:00:00Z", expires_at: "2026-12-17T12:05:00Z",
    });

    clock = new Date(NOW.getTime() + 10_000);
    const r2 = createCacheScope(cfg, { url: `${REQ.url}?include=cache.vtags`, headers: {} }, { requestId: "r2", now: () => clock });
    expect(await r2.fetch(user, compute)).toEqual({ n: 1 });
    expect(r2.entries()[0]).toMatchObject({ status: "hit", origin_request_id: "r1", vtags: ["user:42@v1"] });

    await r2.invalidate({ entity: "user", id: "42" });
    const r3 = createCacheScope(cfg, { url: `${REQ.url}?include=cache.vtags`, headers: {} }, { requestId: "r3", now: () => clock });
    expect(await r3.fetch(user, compute)).toEqual({ n: 2 });
    expect(r3.entries()[0]).toMatchObject({ status: "miss", vtags: ["user:42@v2"] });

    const res = envelopeResponse(
      one({ kind: "user", ref: "ref.user.42", version: "v2" }),
      { cacheScope: r3, cdnTagHeader: "Cache-Tag" },
    );
    const body = await json(res);
    expect(body.meta.cache).toMatchObject({ status: "miss", layer: "memory", age_s: 0, vtags: ["user:42@v2"] });
    expect(res.headers.get("cache-tag")).toBe("user:42");
    expect(res.headers.get("surrogate-key")).toBeNull();

    // TTL expiry via the injectable clock.
    clock = new Date(NOW.getTime() + 301_000 + 10_000);
    const r4 = createCacheScope(cfg, REQ, { requestId: "r4", now: () => clock });
    await r4.fetch(user, compute);
    expect(r4.entries()[0].status).toBe("miss");
  });

  it("Surrogate-Key and Vary through the real render path; vtags hidden without policy", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const scope = createCacheScope(
      { stores: { "": store } },
      { url: `${REQ.url}?include=cache.vtags`, headers: { "x-cache-diagnostic": "items" } },
      { now: () => NOW },
    );
    await scope.fetch({ name: "a", tags: [{ entity: "user", id: "42" }, { entity: "org", id: "7" }] }, () => 1);
    const res = envelopeResponse(one({ kind: "user", ref: "ref.user.42", version: "v1" }), { cacheScope: scope });
    const body = await json(res);
    expect(res.headers.get("surrogate-key")).toBe("org:7 user:42");
    expect(res.headers.get("vary")).toContain("X-Cache-Diagnostic");
    expect(body.meta.cache.vtags).toBeUndefined();
  });

  it("cache hit paths equal values for tagless fragments and default store ttl", async () => {
    const store = new MemoryStore({ now: () => NOW, defaultTtlSeconds: 30 });
    const scope = createCacheScope({ stores: { "": store } }, REQ, { now: () => NOW });
    await scope.fetch({ name: "plain" }, () => "x");
    expect(scope.entries()[0]).toMatchObject({ ttl_s: 30, invalidation: ["ttl"], vtags: [] });
  });

  it("Bypass refreshes the stored value and relabels the entry", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const cfg: CacheConfig = { stores: { "": store } };
    const f: Fragment = { name: "b", tags: [{ entity: "user", id: "1" }] };
    await createCacheScope(cfg, REQ).fetch(f, () => "old");
    const bypass = createCacheScope(cfg, { url: REQ.url, headers: { "cache-control": "no-cache" } });
    expect(await bypass.fetch(f, () => "new")).toBe("new");
    expect(bypass.entries()[0].status).toBe("bypass");
    const after = createCacheScope(cfg, REQ);
    expect(await after.fetch(f, () => "never")).toBe("new");
  });

  it("Policy.allowBypass false ignores no-cache", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const cfg: CacheConfig = { stores: { "": store }, policy: { allowBypass: () => false } };
    const f: Fragment = { name: "b" };
    await createCacheScope(cfg, REQ).fetch(f, () => "old");
    const s = createCacheScope(cfg, { url: REQ.url, headers: { "cache-control": "no-cache" } });
    expect(await s.fetch(f, () => "new")).toBe("old");
  });
});

describe("concurrency", () => {
  it("N concurrent fetches record N entries", async () => {
    const scope = createCacheScope({ stores: { "": new MemoryStore({ now: () => NOW }) } }, REQ, { now: () => NOW });
    const N = 200;
    const out = await Promise.all(
      Array.from({ length: N }, (_, i) => scope.fetch({ name: `f${i % 7}`, tags: [{ entity: "t", id: String(i % 3) }] }, async () => {
        await Promise.resolve();
        return i;
      })),
    );
    expect(out).toHaveLength(N);
    expect(scope.entries()).toHaveLength(N);
  });

  it("concurrent MemoryStore.invalidate bumps exactly once per call", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const t: Tag = { entity: "user", id: "42" };
    const N = 500;
    await Promise.all(Array.from({ length: N }, () => store.invalidate([t, t])));
    expect(await store.versions({ name: "n", tags: [t] }, { requestId: "x" })).toEqual([`user:42@v${1 + N}`]);
  });
});

describe("/node entry: AsyncLocalStorage scope", () => {
  it("fetchFragment/invalidateTags use the current scope across awaits", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const scope = createCacheScope({ stores: { "": store }, invalidator: store }, REQ, { now: () => NOW });
    expect(currentCacheScope()).toBeUndefined();
    await runWithCacheScope(scope, async () => {
      expect(currentCacheScope()).toBe(scope);
      const f: Fragment = { name: "p", tags: [{ entity: "user", id: "9" }] };
      await fetchFragment(f, () => "a");
      await Promise.resolve();
      await invalidateTags({ entity: "user", id: "9" });
      await fetchFragment(f, () => "b");
    });
    expect(scope.entries().map((e) => e.vtags)).toEqual([["user:9@v1"], ["user:9@v2"]]);
  });

  it("fetchFragment without a scope just computes; invalidateTags rejects", async () => {
    expect(await fetchFragment({ name: "p" }, () => 5)).toBe(5);
    await expect(invalidateTags({ entity: "a", id: "b" })).rejects.toBeInstanceOf(NoCacheScopeError);
  });

  it("node envelopeResponse and respond fall back to currentCacheScope; main entry does not", async () => {
    const store = new MemoryStore({ now: () => NOW });
    const scope = createCacheScope({ stores: { "": store } }, REQ, { now: () => NOW });
    const env = one({ kind: "user", ref: "ref.user.1", version: "v1" });
    await runWithCacheScope(scope, async () => {
      await fetchFragment({ name: "p", tags: [{ entity: "user", id: "1" }] }, () => 1);
      const viaNode = nodeEnvelopeResponse(env);
      expect(viaNode.headers.get("surrogate-key")).toBe("user:1");
      expect((await json(viaNode)).meta.cache.layer).toBe("memory");
      expect(nodeRespond(undefined, env).headers.get("surrogate-key")).toBe("user:1");
      expect(envelopeResponse(env).headers.get("surrogate-key")).toBeNull();
    });
  });
});

describe("version", () => {
  it("is 0.4.0", () => expect(VERSION).toBe("0.4.0"));
});
