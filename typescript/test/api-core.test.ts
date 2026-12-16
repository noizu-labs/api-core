import { describe, it, expect } from "vitest";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  one,
  list,
  fromBatch,
  failure,
  problem,
  makeMeta,
  validateEnvelope,
  validateProblem,
  lookup,
  VERSION,
} from "../src/index.js";
import type { BatchItem, Page, Resource } from "../src/index.js";

const FIXTURES = fileURLToPath(new URL("../../fixtures/", import.meta.url));
const loadJson = (name: string): unknown =>
  JSON.parse(readFileSync(`${FIXTURES}${name}`, "utf8"));

const ENVELOPE_GOLDENS = [
  "batch-partial.json",
  "dependency-unavailable.json",
  "list-success.json",
  "validation-failure.json",
];
const PROBLEM_GOLDEN = "problem-json.json";

function expectConforming(value: unknown): void {
  const result = validateEnvelope(value);
  if (!result.ok) {
    throw new Error("expected a conforming envelope, got: " + JSON.stringify(result.errors));
  }
}

function user(overrides: Record<string, unknown> = {}): Resource {
  return { kind: "user", ref: "ref.user.u_1", version: "1", ...overrides };
}

function page(): Page {
  return { limit: 50, has_next: true, has_prev: false, next: "c1.next", prev: null, self: "c1.self" };
}

function okItem(): BatchItem<Resource> {
  return { index: 0, outcome: "success", status: 201, data: user(), issues: [] };
}

function failItem(status = 409): BatchItem<Resource> {
  return {
    index: 1,
    outcome: "failure",
    status,
    data: null,
    issues: [problem("conflict.duplicate", { args: { field: "email" }, pointer: "/1/email", index: 1 })],
  };
}

describe("golden fixtures (SPEC.md section 16, normative)", () => {
  for (const name of ENVELOPE_GOLDENS) {
    it(`round-trips ${name}`, () => {
      const parsed = loadJson(name);
      expectConforming(parsed);
      const reserialized = JSON.parse(JSON.stringify(parsed));
      expect(reserialized).toEqual(parsed);
    });
  }

  it("round-trips problem-json.json as a section 14.3 Problem (detail and request_id preserved)", () => {
    const parsed = loadJson(PROBLEM_GOLDEN) as Record<string, unknown>;
    const result = validateProblem(parsed);
    if (!result.ok) throw new Error(JSON.stringify(result.errors));
    const reserialized = JSON.parse(JSON.stringify(parsed));
    expect(reserialized).toEqual(parsed);
    expect(parsed.detail).toBe("name must be at most 64 characters");
    expect(parsed.request_id).toBe("9Tr3kLm1QaZx");
  });
});

describe("invalid fixtures (reject, with the manifest reason's section)", () => {
  const manifest = loadJson("invalid/manifest.json") as Record<string, { expect: string; reason: string }>;
  for (const [name, entry] of Object.entries(manifest)) {
    it(`rejects ${name}`, () => {
      expect(entry.expect).toBe("reject");
      const result = validateEnvelope(loadJson(`invalid/${name}`));
      expect(result.ok).toBe(false);
      if (!result.ok) {
        const hit = result.errors.some((e) => entry.reason.includes(e.section));
        if (!hit) throw new Error(JSON.stringify(result.errors));
        expect(hit).toBe(true);
      }
    });
  }
});

describe("builders", () => {
  it("derives envelope kind from inputs", () => {
    expect(one(user()).kind).toBe("user");
    expect(list([user()], page()).kind).toBe("list<user>");
    const car = { kind: "car", ref: "ref.car.c1", version: "2" };
    expect(list([user(), car], page()).kind).toBe("list<car,user>");
    expect(fromBatch([okItem(), failItem()]).kind).toBe("batch<user>");
  });

  it("failure() forces data null and throws on section 6 violations", () => {
    const p = problem("validation.too_long", { message: "name must be at most 64 characters", args: { field: "name", max: 64 } });
    const env = failure(p);
    expect(env.data).toBeNull();
    expect(env.outcome).toBe("failure");
    expect(env.status).toBe(422);
    const warningOnly = problem("rate_limit.exceeded", { severity: "warning" });
    expect(() => failure([warningOnly])).toThrow();
    expect(() => failure(p, { status: 200 })).toThrow();
  });

  it("batch rollup: partial appends batch.partial_failure with {failed, total} args", () => {
    const env = fromBatch([okItem(), failItem(), okItem()]);
    expect(env.outcome).toBe("partial");
    expect(env.status).toBe(200);
    const issue = env.issues[0];
    expect(issue?.code).toBe("batch.partial_failure");
    expect(issue?.args).toEqual({ failed: 1, total: 3 });
    expectConforming(env);
  });

  it("batch rollup: all success / shared failure status / 422 when statuses differ", () => {
    const okAll = fromBatch([okItem(), okItem()]);
    expect(okAll.outcome).toBe("success");
    const failSame = fromBatch([failItem(409), failItem(409)]);
    expect(failSame.outcome).toBe("failure");
    expect(failSame.status).toBe(409);
    expect(failSame.data).not.toBeNull();
    const failDiff = fromBatch([failItem(409), failItem(503)]);
    expect(failDiff.status).toBe(422);
    expectConforming(failSame);
    expectConforming(failDiff);
  });

  it("catalog defaults on problem()", () => {
    const p = problem("dependency.unavailable");
    expect(p.category).toBe("dependency");
    expect(p.status).toBe(503);
    expect(p.retryable).toBe(true);
    expect(p.severity).toBe("error");
    expect(p.title).toBe("Service temporarily unavailable");
    expect(p.template).toContain("seconds");
    expect(problem("validation.too_long", { message: "x", args: { field: "name" } }).status).toBe(422);
    expect(() => problem("no.such_code")).toThrow();
    expect(typeof lookup("rate_limit.exceeded")).toBe("object");
  });

  it("every builder output validates; meta defaults conform", () => {
    expectConforming(one(user()));
    expectConforming(list([user()], page()));
    expectConforming(one(user(), { outcome: "partial", issues: [problem("rate_limit.exceeded")] }));
    expectConforming(failure(problem("conflict.duplicate")));
    const meta = makeMeta();
    expect(meta.request.id).toHaveLength(12);
    expect(meta.request.received_at).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
    expect(meta.api_version).toBe("2026-12-01");
    expect(meta.locale).toBe("en");
  });
});

describe("package", () => {
  it("exposes version 0.1.0", () => {
    expect(VERSION).toBe("0.1.0");
  });
});
