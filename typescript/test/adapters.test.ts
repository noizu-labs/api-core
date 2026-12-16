// adapters.test.ts — server/client/requestid adapters (SPEC.md sections 9, 12, 14).
// No network: Request/Response/Headers objects are constructed directly.
import { describe, it, expect } from "vitest";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import {
  generateRequestId,
  SHORT_ID_REGEX,
  isShortId,
  isTrustedFormat,
  sanitizeReason,
  sanitizeIdentifier,
  parseTraceparent,
  makeTraceparent,
  resolveRequestIdentity,
  envelopeResponse,
  negotiateProblem,
  respond,
  parseEnvelope,
  requestIdHeaders,
  one,
  problem,
  validateEnvelope,
  type Envelope,
} from "../src/index.js";
import type { Resource } from "../src/index.js";

const FIXTURES = fileURLToPath(new URL("../../fixtures/", import.meta.url));
const validationFailure = (): Envelope<null> =>
  JSON.parse(readFileSync(`${FIXTURES}validation-failure.json`, "utf8")) as Envelope<null>;

const user = (overrides: Record<string, unknown> = {}): Resource =>
  ({ kind: "user", ref: "ref.user.u_1", version: "7", ...overrides });

const SHORT = "7Xq9mPz2KcB4";

// ── requestid ────────────────────────────────────────────────────────

describe("generateRequestId / format checks", () => {
  it("makes 12 base62 characters", () => {
    const id = generateRequestId();
    expect(id).toHaveLength(12);
    expect(SHORT_ID_REGEX.test(id)).toBe(true);
  });

  it("isShortId and isTrustedFormat agree with the regex", () => {
    expect(isShortId(SHORT)).toBe(true);
    expect(isShortId("short")).toBe(false);
    expect(isShortId("with space!!")).toBe(false);
    expect(isShortId(42)).toBe(false);
    expect(isShortId(undefined)).toBe(false);
    expect(isTrustedFormat(SHORT)).toBe(true);
    expect(isTrustedFormat("toolongid1234")).toBe(false);
  });
});

describe("sanitize", () => {
  it("strips control characters", () => {
    expect(sanitizeReason("nightly\u0000-sync\n\u001b[31m")).toBe("nightly-sync[31m");
    expect(sanitizeIdentifier("dev\u007fice\u009f")).toBe("device");
  });

  it("truncates at 128 characters", () => {
    expect(sanitizeReason("a".repeat(300))).toHaveLength(128);
  });

  it("tolerates non-strings", () => {
    expect(sanitizeReason(undefined)).toBe("");
    expect(sanitizeIdentifier(undefined)).toBe("");
  });
});

describe("traceparent parse/create", () => {
  it("round-trips a fresh traceparent", () => {
    const tp = makeTraceparent();
    expect(tp).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/);
    const parsed = parseTraceparent(tp);
    expect(parsed).not.toBeNull();
    expect(makeTraceparent(parsed!.traceId, parsed!.spanId)).toBe(tp);
  });

  it("uses supplied ids when valid and regenerates when not", () => {
    const t = "4bf92f3577b34da6a3ce929d0e0e4736";
    const s = "00f067aa0ba902b7";
    expect(makeTraceparent(t, s)).toBe(`00-${t}-${s}-01`);
    expect(makeTraceparent("nope", s)).toMatch(/^00-[0-9a-f]{32}-00f067aa0ba902b7-01$/);
  });

  it("parses valid values (case-normalized) and rejects junk", () => {
    expect(parseTraceparent("00-4BF92F3577B34DA6A3CE929D0E0E4736-00F067AA0BA902B7-01")).toEqual({
      traceId: "4bf92f3577b34da6a3ce929d0e0e4736",
      spanId: "00f067aa0ba902b7",
      flags: "01",
    });
    expect(parseTraceparent("00-short-span-01")).toBeNull();
    expect(parseTraceparent("")).toBeNull();
    expect(parseTraceparent(undefined)).toBeNull();
    expect(parseTraceparent(null)).toBeNull();
  });
});

describe("resolveRequestIdentity (section 12.2)", () => {
  it("keeps a valid id from a trusted caller", () => {
    const id = resolveRequestIdentity({ "x-request-id": SHORT }, { trusted: true });
    expect(id.id).toBe(SHORT);
    expect(id.parentId).toBeUndefined();
  });

  it("demotes an untrusted caller id to parentId and generates fresh", () => {
    const a = resolveRequestIdentity({ "x-request-id": SHORT }, { trusted: false });
    expect(a.id).not.toBe(SHORT);
    expect(a.parentId).toBe(SHORT);
    expect(isShortId(a.id)).toBe(true);
  });

  it("drops a malformed caller id entirely (fn 2: validate before logging)", () => {
    const id = resolveRequestIdentity(
      { "x-request-id": "garbage;;;id" },
      { trusted: false },
    );
    expect(id.id).not.toBe("garbage;;;id");
    expect(id.parentId).toBeUndefined();
  });

  it("generates fresh when no id is present", () => {
    const id = resolveRequestIdentity({}, { trusted: true });
    expect(isShortId(id.id)).toBe(true);
    expect(id.parentId).toBeUndefined();
  });

  it("passes a valid traceparent through and creates one when absent", () => {
    const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01";
    const passed = resolveRequestIdentity({ traceparent: tp }, { trusted: true });
    expect(passed.traceparent).toBe(tp);
    expect(passed.traceId).toBe("4bf92f3577b34da6a3ce929d0e0e4736");

    const created = resolveRequestIdentity({}, { trusted: true });
    expect(created.traceparent).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/);
    expect(created.traceId).toHaveLength(32);
  });

  it("sanitizes reason/device/session", () => {
    const id = resolveRequestIdentity(
      {
        "x-request-reason": "nightly-sync",
        "x-request-device": "d".repeat(200),
        "x-request-session": "sess-1",
      },
      { trusted: true },
    );
    expect(id.reason).toBe("nightly-sync");
    expect(id.deviceId).toHaveLength(128);
    expect(id.sessionId).toBe("sess-1");
  });

  it("omits empty reason/device/session fields", () => {
    const id = resolveRequestIdentity({ "x-request-reason": "" }, { trusted: true });
    expect(id.reason).toBeUndefined();
    expect(id.deviceId).toBeUndefined();
    expect(id.sessionId).toBeUndefined();
  });
});

// ── server ───────────────────────────────────────────────────────────

describe("envelopeResponse headers", () => {
  it("emits the section 16.2 failure header set", () => {
    const res = envelopeResponse(validationFailure());
    expect(res.status).toBe(422);
    expect(res.headers.get("content-type")).toBe("application/json");
    expect(res.headers.get("content-language")).toBe("en");
    expect(res.headers.get("x-request-id")).toBe("9Tr3kLm1QaZx");
    expect(res.headers.get("vary")).toBe("Accept, Accept-Language, Authorization");
    expect(res.headers.get("etag")).toBeNull(); // data is null, not a resource
  });

  it("quotes the ETag from the resource version", () => {
    const res = envelopeResponse(one(user()));
    expect(res.status).toBe(200);
    expect(res.headers.get("etag")).toBe('"7"');
    expect(res.headers.get("content-type")).toBe("application/json");
  });

  it("derives Retry-After from the first issue with retry_after_s", () => {
    const env = validationFailure();
    env.issues[0].retry_after_s = 30;
    expect(envelopeResponse(env).headers.get("retry-after")).toBe("30");
  });

  it("derives Deprecation from a deprecation issue's args.date", () => {
    const env = one(user(), {
      issues: [problem("validation.too_long", {
        severity: "deprecation",
        status: 200,
        args: { field: "name", max: 64, date: "2027-01-01" },
      })],
    });
    expect(envelopeResponse(env).headers.get("deprecation")).toBe("2027-01-01");
  });

  it("lets init override location/retry-after/deprecation and merge headers", () => {
    const res = envelopeResponse(validationFailure(), {
      location: "/operations/op_1",
      retryAfter: 5,
      deprecation: "2028-06-01",
      headers: { "x-custom": "yes" },
    });
    expect(res.headers.get("location")).toBe("/operations/op_1");
    expect(res.headers.get("retry-after")).toBe("5");
    expect(res.headers.get("deprecation")).toBe("2028-06-01");
    expect(res.headers.get("x-custom")).toBe("yes");
  });
});

describe("negotiateProblem (section 14.3)", () => {
  it("returns a problem+json body for failure with problem+json-only accept", async () => {
    const res = negotiateProblem("application/problem+json", validationFailure());
    expect(res).not.toBeNull();
    expect(res!.status).toBe(422);
    expect(res!.headers.get("content-type")).toBe("application/problem+json");
    expect(res!.headers.get("content-language")).toBe("en");
    expect(res!.headers.get("x-request-id")).toBe("9Tr3kLm1QaZx");
    expect(res!.headers.get("vary")).toBe("Accept, Accept-Language, Authorization");
    const body = (await res!.json()) as Record<string, unknown>;
    expect(body["code"]).toBe("validation.too_long");
    expect(body["severity"]).toBe("error");
    expect(body["detail"]).toBe("name must be at most 64 characters");
    expect(body["message"]).toBe("name must be at most 64 characters");
    expect(body["request_id"]).toBe("9Tr3kLm1QaZx");
    expect(body["meta"]).toBeUndefined();
  });

  it("accepts a Request or Headers object", () => {
    const req = new Request("https://api.example.com/users/u_1", {
      headers: { accept: "application/problem+json" },
    });
    expect(negotiateProblem(req, validationFailure())).not.toBeNull();
    const headers = new Headers({ accept: "application/problem+json" });
    expect(negotiateProblem(headers, validationFailure())).not.toBeNull();
  });

  it("sends the envelope when both problem+json and json are accepted", () => {
    expect(
      negotiateProblem("application/json, application/problem+json", validationFailure()),
    ).toBeNull();
  });

  it("sends the envelope for a json-only failure", () => {
    expect(negotiateProblem("application/json", validationFailure())).toBeNull();
    expect(negotiateProblem("*/*", validationFailure())).toBeNull();
    expect(negotiateProblem(undefined, validationFailure())).toBeNull();
  });

  it("never negotiates success or partial (14.3 rule 5)", () => {
    const success = one(user());
    expect(negotiateProblem("application/problem+json", success)).toBeNull();
  });

  it("respond() dispatches: problem for negotiation, envelope otherwise", async () => {
    const problem = respond("application/problem+json", validationFailure());
    expect(problem.headers.get("content-type")).toBe("application/problem+json");

    const envelope = respond("application/json", validationFailure());
    expect(envelope.headers.get("content-type")).toBe("application/json");
    const body = (await envelope.json()) as Envelope<null>;
    expect(body.outcome).toBe("failure");
    expect(validateEnvelope(body).ok).toBe(true);
  });
});

// ── round-trip ───────────────────────────────────────────────────────

describe("respond -> parseEnvelope round-trip", () => {
  it("round-trips a section 16.2-style failure envelope", async () => {
    const env = validationFailure();
    const res = respond(new Request("https://api.example.com/users/u_1"), env);
    const parsed = await parseEnvelope<null>(res);
    expect(parsed.ok).toBe(true);
    if (parsed.ok) {
      expect(parsed.envelope).toEqual(env);
      expect(parsed.envelope.outcome).toBe("failure");
      expect(parsed.envelope.status).toBe(422);
      expect(parsed.response.headers.get("x-request-id")).toBe("9Tr3kLm1QaZx");
    }
  });

  it("round-trips a success envelope with a resource", async () => {
    const env = one(user({ name: "Keith" }));
    const res = respond("application/json", env);
    const parsed = await parseEnvelope<Resource>(res);
    expect(parsed.ok).toBe(true);
    if (parsed.ok) {
      expect(parsed.envelope.data?.version).toBe("7");
      expect(parsed.response.headers.get("etag")).toBe('"7"');
    }
  });

  it("reports non-JSON bodies without throwing", async () => {
    const res = new Response("<html>boom</html>", { status: 500 });
    const parsed = await parseEnvelope(res);
    expect(parsed.ok).toBe(false);
    if (!parsed.ok) expect(parsed.errors.length).toBeGreaterThan(0);
  });

  it("reports non-conforming JSON bodies without throwing", async () => {
    const res = new Response(JSON.stringify({ outcome: "success" }), { status: 200 });
    const parsed = await parseEnvelope(res);
    expect(parsed.ok).toBe(false);
    if (!parsed.ok) expect(parsed.errors.length).toBeGreaterThan(0);
  });
});

// ── client ───────────────────────────────────────────────────────────

describe("requestIdHeaders", () => {
  it("emits the section 12.1 outbound set", () => {
    const identity = resolveRequestIdentity(
      {
        "x-request-reason": "nightly-sync",
        "x-request-device": "fp-1",
        "x-request-session": "sess-9",
      },
      { trusted: true },
    );
    const headers = requestIdHeaders(identity);
    expect(headers["x-request-id"]).toBe(identity.id);
    expect(headers["traceparent"]).toBe(identity.traceparent);
    expect(headers["x-request-reason"]).toBe("nightly-sync");
    expect(headers["x-request-device"]).toBe("fp-1");
    expect(headers["x-request-session"]).toBe("sess-9");
    expect(Object.keys(headers)).toHaveLength(5);
  });

  it("omits absent reason/device/session", () => {
    const headers = requestIdHeaders(resolveRequestIdentity({}, { trusted: true }));
    expect(Object.keys(headers).sort()).toEqual(["traceparent", "x-request-id"]);
  });

  it("re-sanitizes before sending downstream", () => {
    const headers = requestIdHeaders({
      id: generateRequestId(),
      traceId: "a".repeat(32),
      traceparent: makeTraceparent(),
      reason: "bad\u0000reason",
      deviceId: "x".repeat(300),
    });
    expect(headers["x-request-reason"]).toBe("badreason");
    expect(headers["x-request-device"]).toHaveLength(128);
  });
});

// ── v0.2.0 ergonomics ──────────────────────────────────────────────
import {
  VERSION, empty, metaFromIdentity, notModifiedResponse, etagMatches, list, batch, failure, fromBatch,
  type MetaOptions,
} from "../src/index.js";

interface User extends Resource {
  name: string;
  email: string;
}
const mkUser = (id = "1", v = "3"): User => ({ kind: "user", ref: `ref.user.${id}`, version: v, name: "Ada", email: "a@x.io" });
const pg = { limit: 20, has_next: false, has_prev: false, next: null, prev: null, self: "c1.x" };

describe("v0.2.0 ergonomics", () => {
  it("VERSION is 0.2.0", () => expect(VERSION).toBe("0.2.0"));

  it("A: one accepts a status", () => {
    expect(one(mkUser(), { status: 201 }).status).toBe(201);
  });

  it("B: empty() is a 200 empty envelope", () => {
    const e = empty({});
    expect(e).toMatchObject({ outcome: "success", status: 200, kind: "empty", data: null, pagination: null, issues: [] });
  });

  it("C: notModifiedResponse and etagMatches", async () => {
    const r = notModifiedResponse("3", { requestId: "abc123def456" });
    expect(r.status).toBe(304);
    expect(r.headers.get("etag")).toBe('"3"');
    expect(r.headers.get("x-request-id")).toBe("abc123def456");
    expect(r.headers.get("vary")).toBe(envelopeResponse(one(mkUser())).headers.get("vary"));
    expect(r.headers.get("content-type")).toBeNull();
    expect(await r.text()).toBe("");
    expect(etagMatches('"3"', "3")).toBe(true);
    expect(etagMatches("*", "3")).toBe(true);
    expect(etagMatches('"1", W/"3"', "3")).toBe(true);
    expect(etagMatches('W/"3"', "3")).toBe(true);
    expect(etagMatches('"4"', "3")).toBe(false);
    expect(etagMatches(null, "3")).toBe(false);
  });

  it("D: metaFromIdentity maps identity to meta", () => {
    const id = resolveRequestIdentity(
      { "x-request-reason": "why", "x-request-device": "dev1", "x-request-session": "sess1" },
      { trusted: false },
    );
    const received = new Date(Date.now() - 50).toISOString();
    const m: MetaOptions = metaFromIdentity(id, { apiVersion: "2026-12-01", receivedAt: received });
    expect(m.request).toMatchObject({ id: id.id, trace_id: id.traceId, reason: "why", device_id: "dev1", session_id: "sess1" });
    expect(m.request?.received_at).toMatch(/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/);
    expect(m.request?.duration_ms).toBeGreaterThanOrEqual(40);
    expect(m.locale).toBe("en");
    expect(m.cache).toBeNull();
    expect(m.api_version).toBe("2026-12-01");
    expect(one(mkUser(), { meta: m }).meta.request.id).toBe(id.id);
  });

  it("E: bare kinds wrap, wrapped kinds pass through", () => {
    expect(list([mkUser()], pg, { kind: "user" }).kind).toBe("list<user>");
    expect(list([mkUser()], pg, { kind: "list<user>" }).kind).toBe("list<user>");
    expect(list([], pg, { kind: "list<any>" }).kind).toBe("list<any>");
    const items = [{ index: 0, outcome: "success" as const, status: 201, data: mkUser(), issues: [] }];
    expect(batch(items, { kind: "user" }).kind).toBe("batch<user>");
    expect(batch(items, { kind: "batch<user>" }).kind).toBe("batch<user>");
  });

  it("F: batch kind derives from all non-null items", () => {
    const bad = { index: 0, outcome: "failure" as const, status: 422, data: null, issues: [problem("validation.required", { args: { field: "name" } })] };
    const ok = { index: 1, outcome: "success" as const, status: 201, data: mkUser(), issues: [] };
    const car = { index: 2, outcome: "success" as const, status: 201, data: { kind: "car", ref: "ref.car.1", version: "1" }, issues: [] };
    expect(fromBatch([bad, ok]).kind).toBe("batch<user>");
    expect(fromBatch([car as never, ok]).kind).toBe("batch<car,user>");
    expect(fromBatch([bad, { ...bad, index: 1 }]).kind).toBe("batch<any>");
  });

  it("D2: identity.receivedAt is stamped and drives duration", async () => {
    const id = resolveRequestIdentity({}, { trusted: false });
    expect(id.receivedAt).toMatch(/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$/);
    await new Promise((r) => setTimeout(r, 25));
    const m = metaFromIdentity(id, { apiVersion: "v" });
    expect(m.request?.duration_ms).toBeGreaterThanOrEqual(20);
    const o = metaFromIdentity(id, { apiVersion: "v", receivedAt: new Date(Date.now() - 1000) });
    expect(o.request?.duration_ms).toBeGreaterThanOrEqual(1000);
  });

  it("G: failure status defaults to first error issue status", () => {
    const warn = problem("validation.required", { severity: "warning", status: 200 });
    const err = problem("not_found.resource");
    expect(failure([warn, err]).status).toBe(err.status);
  });

  it("H: allow option emits Allow header", () => {
    const env = failure(problem("request.method_not_allowed"));
    expect(envelopeResponse(env, { allow: ["GET", "POST"] }).headers.get("allow")).toBe("GET, POST");
    expect(respond(undefined, env, { allow: ["GET"] }).headers.get("allow")).toBe("GET");
  });

  it("interface-extended resources type-check in one/list/batch", () => {
    const u: User = mkUser();
    expect(one(u).data?.name).toBe("Ada");
    expect(list([u], pg).data?.[0].email).toBe("a@x.io");
    expect(batch<User>([{ index: 0, outcome: "success", status: 200, data: u, issues: [] }]).data?.[0].data?.name).toBe("Ada");
  });
});
