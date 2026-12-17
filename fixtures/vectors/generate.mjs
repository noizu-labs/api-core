// Generates fixtures/vectors/{cursor,cache}.json — the cross-language golden
// vectors for the 0.3.0 cursor codec and cache-meta aggregator.
// Contract: docs/contract-0.3.md. Run: node fixtures/vectors/generate.mjs
// The output files are committed; every language must reproduce them exactly.
import { createHmac, createHash } from "node:crypto";
import { writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const b64u = (buf) => Buffer.from(buf).toString("base64url");

// ---- filter hash (contract §1.3) ----
const EXCLUDED = new Set(["after", "before", "limit", "anchor", "anchor_mode", "anchor_side", "anchor_at", "include"]);
const net = (s) => `${Buffer.byteLength(s, "utf8")}:${s},`;
function filterHash(params) {
  const pairs = [];
  for (const [k, vs] of Object.entries(params)) {
    if (EXCLUDED.has(k)) continue;
    for (const v of vs) pairs.push([k, v]);
  }
  const cmp = (a, b) => Buffer.compare(Buffer.from(a, "utf8"), Buffer.from(b, "utf8"));
  pairs.sort((a, b) => cmp(a[0], b[0]) || cmp(a[1], b[1]));
  const canon = pairs.map(([k, v]) => net(k) + net(v)).join("");
  return b64u(createHash("sha256").update(canon, "utf8").digest().subarray(0, 16));
}

// ---- cursor (contract §1.1) ----
function payloadJson(c) {
  // Key order is fixed: d, h, id, k, p (p only when pinned).
  const o = { d: c.d, h: c.h, id: c.id, k: c.k };
  if (c.p != null) o.p = c.p;
  return JSON.stringify(o);
}
function sign(key, body) {
  return b64u(createHmac("sha256", Buffer.from(key, "utf8")).update(body, "utf8").digest());
}
function encode(key, c) {
  const body = "c1." + b64u(Buffer.from(payloadJson(c), "utf8"));
  return body + "." + sign(key, body);
}

const KEY = "api-core-test-key-0123456789abcdef";
const OLD_KEY = "api-core-old-key-fedcba9876543210";

const hashVectors = [
  { name: "empty", params: {} },
  { name: "pagination params excluded", params: { status: ["active"], sort: ["name"], limit: ["50"], after: ["c1.x"], include: ["total"] } },
  { name: "multi-valued, sorted by key then value", params: { tag: ["b", "a"], q: ["a b&c"] } },
  { name: "unicode and separators", params: { "näme": ["Zoë"], x: ["1:2,3"] } },
].map((v) => ({ ...v, hash: filterHash(v.params) }));

const h1 = hashVectors[1].hash;
const cursors = [
  { name: "next, string and int sort key", key: KEY, cursor: { d: "next", h: h1, id: "u_8Hk2pQ1x", k: ["Ada", 42] } },
  { name: "prev, pinned anchor, bool and null", key: KEY, cursor: { d: "prev", h: hashVectors[0].hash, id: "car_280zx", k: [7999, true, null], p: "car_280zx" } },
  { name: "unicode sort key", key: KEY, cursor: { d: "next", h: h1, id: "u_3Lm9zR2y", k: ["Zoë"] } },
].map((v) => ({ ...v, payload_json: payloadJson(v.cursor), token: encode(v.key, v.cursor) }));

const good = cursors[0].token;
const flip = (s) => s.slice(0, -1) + (s.at(-1) === "A" ? "B" : "A");
const badPayloadBody = "c1." + b64u(Buffer.from("[1]", "utf8"));
const badDirBody = "c1." + b64u(Buffer.from('{"d":"sideways","h":"x","id":"a","k":[]}', "utf8"));
const decode = [
  { name: "valid", token: good, keys: [KEY], expected_hash: h1, result: "ok", cursor: cursors[0].cursor },
  { name: "valid, no expected hash given", token: good, keys: [KEY], expected_hash: null, result: "ok", cursor: cursors[0].cursor },
  { name: "rotated: signed with old key, verify with [new, old]", token: encode(OLD_KEY, cursors[0].cursor), keys: [KEY, OLD_KEY], expected_hash: h1, result: "ok", cursor: cursors[0].cursor },
  { name: "old key no longer accepted", token: encode(OLD_KEY, cursors[0].cursor), keys: [KEY], expected_hash: h1, result: "request.invalid_cursor" },
  { name: "tampered signature", token: flip(good), keys: [KEY], expected_hash: h1, result: "request.invalid_cursor" },
  { name: "wrong version prefix", token: "c2." + good.slice(3), keys: [KEY], expected_hash: h1, result: "request.invalid_cursor" },
  { name: "garbage", token: "garbage", keys: [KEY], expected_hash: h1, result: "request.invalid_cursor" },
  { name: "missing signature segment", token: good.split(".").slice(0, 2).join("."), keys: [KEY], expected_hash: h1, result: "request.invalid_cursor" },
  { name: "validly signed non-object payload", token: badPayloadBody + "." + sign(KEY, badPayloadBody), keys: [KEY], expected_hash: null, result: "request.invalid_cursor" },
  { name: "validly signed bad direction", token: badDirBody + "." + sign(KEY, badDirBody), keys: [KEY], expected_hash: null, result: "request.invalid_cursor" },
  { name: "over 2048 bytes", token: "c1." + "A".repeat(2100) + ".x", keys: [KEY], expected_hash: null, result: "request.invalid_cursor" },
  { name: "filter changed", token: good, keys: [KEY], expected_hash: hashVectors[2].hash, result: "request.cursor_mismatch" },
];

const pageParams = [
  { name: "defaults", query: {}, opts: { default_limit: 20, max_limit: 100 }, result: { limit: 20, after: null, before: null } },
  { name: "limit clamped to max", query: { limit: ["500"] }, opts: { default_limit: 20, max_limit: 100 }, result: { limit: 100, after: null, before: null } },
  { name: "after", query: { limit: ["5"], after: ["c1.abc"] }, opts: { default_limit: 20, max_limit: 100 }, result: { limit: 5, after: "c1.abc", before: null } },
  { name: "after and before together", query: { after: ["a"], before: ["b"] }, opts: { default_limit: 20, max_limit: 100 }, error: "request.malformed" },
  { name: "limit zero", query: { limit: ["0"] }, opts: { default_limit: 20, max_limit: 100 }, error: "request.malformed" },
  { name: "limit not an integer", query: { limit: ["ten"] }, opts: { default_limit: 20, max_limit: 100 }, error: "request.malformed" },
  { name: "limit with sign", query: { limit: ["+5"] }, opts: { default_limit: 20, max_limit: 100 }, error: "request.malformed" },
];

writeFileSync(resolve(here, "cursor.json"), JSON.stringify({
  _note: "Generated by fixtures/vectors/generate.mjs. Contract: docs/contract-0.3.md §1. Keys are UTF-8 strings used as raw HMAC key bytes.",
  filter_hash: hashVectors, encode: cursors, decode, page_params: pageParams,
}, null, 2) + "\n");

// ---- cache aggregation (contract §4) ----
const NOW = "2026-12-17T12:00:00Z";
const e = (o) => ({ status: "hit", layer: "redis", stored_at: "2026-12-17T11:59:00Z", expires_at: "2026-12-17T12:09:00Z", ttl_s: 600, invalidation: ["ttl"], origin_request_id: "7Xq9mPz2KcB4", ...o });
const aggregate = [
  { name: "single hit", now: NOW, vtags: false, entries: [e({ vtags: ["user:42@v17"] })],
    expect: { status: "hit", layer: "redis", stored_at: "2026-12-17T11:59:00Z", expires_at: "2026-12-17T12:09:00Z", ttl_s: 600, age_s: 60, invalidation: ["ttl"], origin_request_id: "7Xq9mPz2KcB4" } },
  { name: "single hit with vtags requested", now: NOW, vtags: true, entries: [e({ vtags: ["user:42@v17"] })],
    expect: { status: "hit", layer: "redis", stored_at: "2026-12-17T11:59:00Z", expires_at: "2026-12-17T12:09:00Z", ttl_s: 600, age_s: 60, invalidation: ["ttl"], origin_request_id: "7Xq9mPz2KcB4", vtags: ["user:42@v17"] } },
  { name: "mixed hit/miss across layers is partial", now: NOW, vtags: true, entries: [
      e({ vtags: ["user:42@v17", "org:7@v3"] }),
      e({ status: "miss", layer: "ets", stored_at: "2026-12-17T12:00:00Z", expires_at: "2026-12-17T12:05:00Z", ttl_s: 300, invalidation: ["vtag", "ttl"], origin_request_id: "Kc2mPz9Xq7B4", vtags: ["user:43@v2"] }),
      e({ stored_at: "2026-12-17T11:50:30Z", expires_at: null, ttl_s: null, invalidation: ["manual"], origin_request_id: "Oldest000001", vtags: ["org:7@v3"] }),
    ],
    expect: { status: "partial", layer: "redis+ets", stored_at: "2026-12-17T11:50:30Z", expires_at: "2026-12-17T12:05:00Z", ttl_s: 300, age_s: 570, invalidation: ["manual", "ttl", "vtag"], origin_request_id: "Oldest000001", vtags: ["org:7@v3", "user:42@v17", "user:43@v2"] } },
  { name: "all stale stays stale; all-null expiry and ttl", now: NOW, vtags: false, entries: [
      e({ status: "stale", expires_at: null, ttl_s: null }), e({ status: "stale", expires_at: null, ttl_s: null, stored_at: "2026-12-17T11:58:00Z" })],
    expect: { status: "stale", layer: "redis", stored_at: "2026-12-17T11:58:00Z", expires_at: null, ttl_s: null, age_s: 120, invalidation: ["ttl"], origin_request_id: "7Xq9mPz2KcB4" } },
  { name: "stored_at in the future clamps age to 0", now: NOW, vtags: false, entries: [e({ stored_at: "2026-12-17T12:00:05Z" })],
    expect: { status: "hit", layer: "redis", stored_at: "2026-12-17T12:00:05Z", expires_at: "2026-12-17T12:09:00Z", ttl_s: 600, age_s: 0, invalidation: ["ttl"], origin_request_id: "7Xq9mPz2KcB4" } },
];
const vtagVectors = {
  format: [{ entity: "user", id: "42", version: 17, tag: "user:42@v17" }, { entity: "doc", id: "a:b", version: 1, tag: "doc:a:b@v1" },
    { entity: "User", id: "42", version_text: "1748000000000.1", tag: "User:42@v1748000000000.1" }],
  parse_ok: [{ tag: "user:42@v17", entity: "user", id: "42", version: 17 }, { tag: "doc:a:b@v1", entity: "doc", id: "a:b", version: 1 }]
    .map((p) => ({ ...p, version_text: String(p.version) }))
    .concat([
      { tag: "User:42@v1748000000000.1", entity: "User", id: "42", version: null, version_text: "1748000000000.1" },
      { tag: "doc:a:b@v5.199999999999999", entity: "doc", id: "a:b", version: null, version_text: "5.199999999999999" },
      { tag: "doc:a@v5.0", entity: "doc", id: "a", version: null, version_text: "5.0" },
    ]),
  parse_error: ["user42@v1", "user:42", "user:42@v", "user:42@vx", ":42@v1", "user:@v1", "user:42@v-1",
    "user:42@v1.", "user:42@v.5", "user:42@v1.2.3", "user:42@v1e5"],
  surrogate_keys: { vtags: ["user:42@v17", "org:7@v3", "user:42@v18", "User:42@v1748000000000.1", "doc:a:b@v5.199999999999999"], surrogate_key: "User:42 doc:a:b org:7 user:42", cache_tag: "User:42,doc:a:b,org:7,user:42" },
};
const diagnostics = [
  { name: "none", query: {}, headers: {}, allow_vtags: false, expect: { items: false, vtags: false, bypass: false, vary: [] } },
  { name: "items via include", query: { include: ["total,cache.items"] }, headers: {}, allow_vtags: false, expect: { items: true, vtags: false, bypass: false, vary: [] } },
  { name: "items via header (case-insensitive value)", query: {}, headers: { "x-cache-diagnostic": " Items " }, allow_vtags: false, expect: { items: true, vtags: false, bypass: false, vary: ["X-Cache-Diagnostic"] } },
  { name: "vtags requested but not allowed", query: { include: ["cache.vtags"] }, headers: {}, allow_vtags: false, expect: { items: false, vtags: false, bypass: false, vary: [] } },
  { name: "vtags requested and allowed, repeated include params", query: { include: ["total", "cache.vtags"] }, headers: {}, allow_vtags: true, expect: { items: false, vtags: true, bypass: false, vary: [] } },
  { name: "bypass on no-cache directive", query: {}, headers: { "cache-control": "max-age=0, No-Cache" }, allow_vtags: false, expect: { items: false, vtags: false, bypass: true, vary: ["Cache-Control"] } },
  { name: "no-cache must be a whole directive", query: {}, headers: { "cache-control": "no-cache-please" }, allow_vtags: false, expect: { items: false, vtags: false, bypass: false, vary: [] } },
];

writeFileSync(resolve(here, "cache.json"), JSON.stringify({
  _note: "Generated by fixtures/vectors/generate.mjs. Contract: docs/contract-0.3.md §4. Header names in 'headers' are lowercase; implementations must match header names case-insensitively.",
  aggregate, vtags: vtagVectors, diagnostics,
}, null, 2) + "\n");
console.log("wrote cursor.json and cache.json");
