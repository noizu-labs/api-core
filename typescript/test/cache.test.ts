import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  aggregateCache, itemCache, withItemCache, cacheDiagnostics, formatVtag, parseVtag, surrogateKeys, cdnTagHeader,
  envelopeResponse, one,
} from "../src/index.js";
import type { CacheEntry, Resource } from "../src/index.js";

const v = JSON.parse(readFileSync(new URL("../../fixtures/vectors/cache.json", import.meta.url), "utf8"));

describe("cache vectors (contract 4)", () => {
  for (const c of v.aggregate) {
    it(`aggregate: ${c.name}`, () => {
      expect(aggregateCache(c.entries, { now: c.now, vtags: c.vtags })).toEqual(c.expect);
    });
  }
  it("aggregate: empty list is null", () => {
    expect(aggregateCache([], { now: "2026-12-17T12:00:00Z" })).toBeNull();
  });
  it("aggregate: output key order", () => {
    const out = aggregateCache(v.aggregate[1].entries, { now: v.aggregate[1].now, vtags: true });
    expect(Object.keys(out as object)).toEqual([
      "status", "layer", "stored_at", "expires_at", "ttl_s", "age_s", "invalidation", "origin_request_id", "vtags",
    ]);
  });

  for (const d of v.diagnostics) {
    it(`diagnostics: ${d.name}`, () => {
      const qs = new URLSearchParams();
      for (const [k, vals] of Object.entries(d.query as Record<string, string[]>)) for (const x of vals) qs.append(k, x);
      const url = `http://api.example.com/users?${qs}`;
      const expected = d.expect;
      // plain { url, headers } and a real Request must agree
      expect(cacheDiagnostics({ url, headers: d.headers }, { allowVtags: d.allow_vtags })).toEqual(expected);
      const req = new Request(url, { headers: d.headers });
      expect(cacheDiagnostics(req, { allowVtags: d.allow_vtags })).toEqual(expected);
    });
  }
  it("diagnostics: allowBypass=false ignores no-cache", () => {
    const r = cacheDiagnostics({ url: "/x", headers: { "Cache-Control": "no-cache" } }, { allowBypass: false });
    expect(r).toEqual({ items: false, vtags: false, bypass: false, vary: [] });
  });

  for (const f of v.vtags.format) {
    it(`formatVtag ${f.tag}`, () => expect(formatVtag(f.entity, f.id, f.version_text ?? f.version)).toBe(f.tag));
  }
  for (const p of v.vtags.parse_ok) {
    it(`parseVtag ok ${p.tag}`, () => expect(parseVtag(p.tag)).toEqual({
      entity: p.entity, id: p.id, version: p.version ?? Number(p.version_text), versionText: p.version_text,
    }));
  }
  it("formatVtag rejects a malformed version string", () => {
    for (const bad of ["", "1.", ".5", "1.2.3", "1e5", "-1", " 1"]) expect(() => formatVtag("a", "1", bad)).toThrow(TypeError);
  });
  for (const tag of v.vtags.parse_error) {
    it(`parseVtag error ${tag}`, () => expect(() => parseVtag(tag)).toThrow(TypeError));
  }
  it("surrogate keys / cache tags", () => {
    const s = v.vtags.surrogate_keys;
    expect(surrogateKeys(s.vtags).join(" ")).toBe(s.surrogate_key);
    expect(cdnTagHeader(s.vtags)).toEqual(["Surrogate-Key", s.surrogate_key]);
    expect(cdnTagHeader(s.vtags, "Cache-Tag")).toEqual(["Cache-Tag", s.cache_tag]);
  });
});

describe("item cache and CDN headers", () => {
  const entry: CacheEntry = {
    status: "hit", layer: "redis", stored_at: "2026-12-17T11:59:00Z", expires_at: null, ttl_s: null,
    invalidation: ["vtag"], origin_request_id: "7Xq9mPz2KcB4", vtags: ["user:42@v17"],
  };
  const now = "2026-12-17T12:00:00Z";
  it("itemCache and withItemCache", () => {
    expect(itemCache(entry, { now }).age_s).toBe(60);
    const out = withItemCache([{ a: 1 }, { a: 2 }], [entry, { ...entry, status: "miss" }], { now, vtags: true });
    expect(out[0]).toMatchObject({ a: 1, _cache: { status: "hit", vtags: ["user:42@v17"] } });
    expect(out[1]._cache.status).toBe("miss");
    expect(() => withItemCache([{}], [], { now })).toThrow(RangeError);
  });
  it("envelopeResponse emits Surrogate-Key by default and Cache-Tag on request", () => {
    const u: Resource = { kind: "user", ref: "ref.user.42", version: "17" };
    const env = one(u);
    const vtags = ["user:42@v17", "org:7@v3", "user:42@v18"];
    const a = envelopeResponse(env, { vtags });
    expect(a.headers.get("surrogate-key")).toBe("org:7 user:42");
    expect(a.headers.get("cache-tag")).toBeNull();
    const b = envelopeResponse(env, { vtags, cdnTagHeader: "Cache-Tag" });
    expect(b.headers.get("cache-tag")).toBe("org:7,user:42");
    expect(envelopeResponse(env).headers.get("surrogate-key")).toBeNull();
  });
});
