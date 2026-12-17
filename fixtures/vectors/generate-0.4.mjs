// Generates fixtures/vectors/cache-0.4.json — the cross-language decision
// tables and vectors for the 0.4 cache flow. Contract: docs/contract-0.4.md.
// Run: node fixtures/vectors/generate-0.4.mjs. Never hand-edit the JSON.
import { createHash } from "node:crypto";
import { writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const base = { scope: true, disabled: false, store: true, bypass: false, get: "miss", decode: "ok", compute: "ok", put: "ok" };
const c = (name, inp, exp) => ({ name, input: { ...base, ...inp }, expect: exp });
const E = (compute_calls, put_calls, recorded_status, recorded_synthetic, result) =>
  ({ compute_calls, put_calls, recorded_status, recorded_synthetic, result });

// §4 Fetch. result: "cached" (value from store), "computed", "error" (compute's error).
const fetch = [
  c("no scope computes, records nothing", { scope: false }, E(1, 0, null, false, "computed")),
  c("no scope propagates compute error", { scope: false, compute: "error" }, E(1, 0, null, false, "error")),
  c("disabled scope computes, records nothing", { disabled: true }, E(1, 0, null, false, "computed")),
  c("no store for group computes, records nothing", { store: false }, E(1, 0, null, false, "computed")),
  c("bypass computes and refreshes; put entry relabelled bypass", { bypass: true }, E(1, 1, "bypass", false, "computed")),
  c("bypass with put error records synthetic bypass", { bypass: true, put: "error" }, E(1, 1, "bypass", true, "computed")),
  c("bypass with compute error records nothing", { bypass: true, compute: "error" }, E(1, 0, null, false, "error")),
  c("get error fails open without put", { get: "error" }, E(1, 0, "bypass", true, "computed")),
  c("get error and compute error", { get: "error", compute: "error" }, E(1, 0, null, false, "error")),
  c("hit returns cached value, compute not called", { get: "hit" }, E(0, 0, "hit", false, "cached")),
  c("hit with decode error is treated as miss", { get: "hit", decode: "error" }, E(1, 1, "miss", false, "computed")),
  c("miss computes and stores", {}, E(1, 1, "miss", false, "computed")),
  c("miss with put error records synthetic bypass", { put: "error" }, E(1, 1, "bypass", true, "computed")),
  c("miss with compute error records nothing and never stores", { compute: "error" }, E(1, 0, null, false, "error")),
];

// §5 Invalidate. tags given; purge_keys = unique sorted entity:id.
const tags = [{ entity: "user", id: "42" }, { entity: "org", id: "7" }, { entity: "user", id: "42" }];
const iv = (name, inp, exp) => ({ name, input: { scope: true, invalidator: "ok", purger: "ok", tags, ...inp }, expect: exp });
const invalidate = [
  iv("no scope", { scope: false }, { invalidator_calls: 0, purge_calls: 0, purge_keys: null, error: "no_cache_scope" }),
  iv("nothing wired", { invalidator: "none", purger: "none" }, { invalidator_calls: 0, purge_calls: 0, purge_keys: null, error: null }),
  iv("purger only", { invalidator: "none" }, { invalidator_calls: 0, purge_calls: 1, purge_keys: ["org:7", "user:42"], error: null }),
  iv("invalidator only", { purger: "none" }, { invalidator_calls: 1, purge_calls: 0, purge_keys: null, error: null }),
  iv("both", {}, { invalidator_calls: 1, purge_calls: 1, purge_keys: ["org:7", "user:42"], error: null }),
  iv("invalidator error skips purge", { invalidator: "error" }, { invalidator_calls: 1, purge_calls: 0, purge_keys: null, error: "invalidator" }),
  iv("purger error is returned after bump", { purger: "error" }, { invalidator_calls: 1, purge_calls: 1, purge_keys: ["org:7", "user:42"], error: "purger" }),
];

// §7 Render precedence. meta_cache: which source wins. surrogate: header source.
const rv = (name, inp, exp) => ({ name, input: { scope: true, option: null, handler_meta: false, entries: 1, surrogate_option: null, ...inp }, expect: exp });
const render = [
  rv("option WithCacheMeta beats everything", { option: "cache_meta", handler_meta: true }, { meta_cache: "option", surrogate: "auto" }),
  rv("option WithoutCacheMeta beats handler and scope", { option: "no_cache_meta", handler_meta: true }, { meta_cache: "null", surrogate: "auto" }),
  rv("handler-set meta.cache beats scope", { handler_meta: true }, { meta_cache: "handler", surrogate: "auto" }),
  rv("scope entries aggregate", {}, { meta_cache: "aggregate", surrogate: "auto" }),
  rv("no entries leaves meta.cache unchanged", { entries: 0 }, { meta_cache: "unchanged", surrogate: "none" }),
  rv("no scope leaves everything unchanged", { scope: false }, { meta_cache: "unchanged", surrogate: "none" }),
  rv("explicit WithCacheMeta applies without a scope", { scope: false, option: "cache_meta" }, { meta_cache: "option", surrogate: "none" }),
  rv("explicit WithoutCacheMeta applies without a scope", { scope: false, option: "no_cache_meta", handler_meta: true }, { meta_cache: "null", surrogate: "none" }),
  rv("explicit surrogate option applies without a scope", { scope: false, surrogate_option: "explicit" }, { meta_cache: "unchanged", surrogate: "explicit" }),
  rv("explicit surrogate option wins over scope", { surrogate_option: "explicit" }, { meta_cache: "aggregate", surrogate: "explicit" }),
  rv("WithoutSurrogateKeys suppresses the header", { surrogate_option: "without" }, { meta_cache: "aggregate", surrogate: "none" }),
];

// §6 Revalidate etag = W/"md5(sorted unique vtags joined by \n)".
const etagOf = (vtags) => `W/"${createHash("md5").update([...new Set(vtags)].sort().join("\n"), "utf8").digest("hex")}"`;
const revalidate_etag = [
  { name: "single", vtags: ["user:42@v3"] },
  { name: "sorted and deduplicated", vtags: ["user:42@v3", "org:7@v1", "user:42@v3"] },
  { name: "decimal FK/1 versions", vtags: ["User:42@v1748000000000.1"] },
  { name: "empty", vtags: [] },
].map((v) => ({ ...v, etag: etagOf(v.vtags) }));
const e1 = revalidate_etag[1].etag;
const opaque = e1.slice(2); // the quoted part without W/
const revalidate_match = [
  { name: "exact weak etag", if_none_match: e1, etag: e1, not_modified: true },
  { name: "strong form matches under weak comparison", if_none_match: opaque, etag: e1, not_modified: true },
  { name: "in a list", if_none_match: `"x", ${e1}`, etag: e1, not_modified: true },
  { name: "star", if_none_match: "*", etag: e1, not_modified: true },
  { name: "different", if_none_match: revalidate_etag[0].etag, etag: e1, not_modified: false },
  { name: "absent header", if_none_match: null, etag: e1, not_modified: false },
];

writeFileSync(resolve(here, "cache-0.4.json"), JSON.stringify({
  _note: "Generated by fixtures/vectors/generate-0.4.mjs. Contract: docs/contract-0.4.md. Implement a fake Store/Invalidator/Purger driven by each case's input and assert the expected counters.",
  fetch, invalidate, render, revalidate_etag, revalidate_match,
}, null, 2) + "\n");
console.log("wrote cache-0.4.json");
