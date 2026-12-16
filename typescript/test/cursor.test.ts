import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
  createCursorCodec, cursorProblem, filterHash, parsePageParams, pageParamsProblem, linkHeader,
  envelopeResponse, list, one,
} from "../src/index.js";
import type { Cursor, Resource } from "../src/index.js";

const vectors = JSON.parse(readFileSync(new URL("../../fixtures/vectors/cursor.json", import.meta.url), "utf8"));

describe("cursor vectors (contract 1)", () => {
  for (const v of vectors.filter_hash) {
    it(`filter_hash: ${v.name}`, async () => {
      expect(await filterHash(v.params)).toBe(v.hash);
    });
  }

  for (const v of vectors.encode) {
    it(`encode: ${v.name}`, async () => {
      const codec = createCursorCodec({ keys: [v.key] });
      expect(await codec.encode(v.cursor as Cursor)).toBe(v.token);
    });
  }

  for (const v of vectors.decode) {
    it(`decode: ${v.name}`, async () => {
      const codec = createCursorCodec({ keys: v.keys });
      const r = await codec.decode(v.token, v.expected_hash === null ? {} : { expectedHash: v.expected_hash });
      if (v.result === "ok") {
        expect(r).toEqual({ ok: true, cursor: v.cursor });
      } else {
        expect(r).toEqual({ ok: false, code: v.result });
      }
    });
  }

  for (const v of vectors.page_params) {
    it(`page_params: ${v.name}`, () => {
      const r = parsePageParams(v.query, { defaultLimit: v.opts.default_limit, maxLimit: v.opts.max_limit });
      if (v.error) {
        expect(r.ok).toBe(false);
        if (!r.ok) {
          expect(r.code).toBe(v.error);
          expect(pageParamsProblem(r).status).toBe(400);
        }
      } else {
        expect(r).toEqual({ ok: true, ...v.result });
      }
    });
  }
});

describe("cursor codec behaviour", () => {
  const key = "api-core-test-key-0123456789abcdef";
  it("rejects a signing key shorter than 32 bytes and an empty key list", () => {
    expect(() => createCursorCodec({ keys: ["short"] })).toThrow();
    expect(() => createCursorCodec({ keys: [] })).toThrow();
    expect(() => createCursorCodec({ keys: [new Uint8Array(31)] })).toThrow();
    expect(() => createCursorCodec({ keys: [new Uint8Array(32)] })).not.toThrow();
  });
  it("rejects floats and malformed cursors on encode", async () => {
    const codec = createCursorCodec({ keys: [key] });
    await expect(codec.encode({ d: "next", h: "h", id: "i", k: [1.5] })).rejects.toThrow();
    await expect(codec.encode({ d: "up" as "next", h: "h", id: "i", k: [] })).rejects.toThrow();
  });
  it("round-trips a pinned cursor and maps errors to catalog problems", async () => {
    const codec = createCursorCodec({ keys: [key] });
    const c: Cursor = { d: "prev", h: "abc", id: "x", k: ["é", null, true, 3], p: "x" };
    expect(await codec.decode(await codec.encode(c))).toEqual({ ok: true, cursor: c });
    expect(cursorProblem("request.invalid_cursor").status).toBe(400);
    expect(cursorProblem("request.cursor_mismatch").code).toBe("request.cursor_mismatch");
  });
  it("accepts a URLSearchParams and a single string value for filterHash", async () => {
    const a = await filterHash(new URLSearchParams("tag=b&tag=a&q=a%20b%26c&limit=5"));
    expect(a).toBe(await filterHash({ tag: ["b", "a"], q: "a b&c" }));
  });
});

describe("linkHeader (contract 1.5)", () => {
  it("emits next and prev, merging existing query parameters", () => {
    const h = linkHeader("https://api.example.com/users?status=active&after=old&limit=1", {
      limit: 25, next: "c1.n", prev: "c1.p",
    });
    expect(h).toBe(
      '<https://api.example.com/users?status=active&after=c1.n&limit=25>; rel="next", ' +
        '<https://api.example.com/users?status=active&before=c1.p&limit=25>; rel="prev"',
    );
  });
  it("supports relative bases and omits missing rels", () => {
    expect(linkHeader("/users", { limit: 5, next: "c1.n", prev: null })).toBe('</users?after=c1.n&limit=5>; rel="next"');
    expect(linkHeader("/users", { limit: 5, next: null, prev: null })).toBe("");
  });
  it("envelopeResponse emits Link only when asked", () => {
    const user: Resource & { id: string } = { kind: "user", ref: "ref.user.1", version: "1", id: "1" };
    const env = list([user], { limit: 1, has_next: true, has_prev: false, next: "c1.n", prev: null, self: "c1.s" }, { kind: "user" });
    expect(envelopeResponse(env).headers.get("link")).toBeNull();
    expect(envelopeResponse(env, { linkBaseUrl: "/users" }).headers.get("link")).toBe('</users?after=c1.n&limit=1>; rel="next"');
    const single = one(user);
    expect(envelopeResponse(single, { linkBaseUrl: "/users" }).headers.get("link")).toBeNull();
  });
});
