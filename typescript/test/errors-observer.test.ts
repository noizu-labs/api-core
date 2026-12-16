import { afterEach, describe, expect, it } from "vitest";
import {
  ApiError, registerError, problemFromError, failureFromError, fieldIssue, addObserver, resolveRequestIdentity,
  respond, envelopeResponse, failure, problem, one, propagationHeaders, parseTraceparent, validateEnvelope,
} from "../src/index.js";
import type { RequestEvent, Resource } from "../src/index.js";
import { runWithIdentity, currentIdentity, propagatingFetch } from "../src/node.js";

describe("errors (contract 3.2)", () => {
  it("ApiError carries its problem", () => {
    const e = new ApiError("not_found.resource", { message: "no user" });
    expect(e).toBeInstanceOf(Error);
    expect(problemFromError(e).code).toBe("not_found.resource");
    expect(problemFromError(e).message).toBe("no user");
    expect(problemFromError(new ApiError(problem("conflict.duplicate"))).code).toBe("conflict.duplicate");
  });
  it("falls back to internal.error without leaking the message", () => {
    const p = problemFromError(new Error("db password=hunter2 at /srv/x"));
    expect(p.code).toBe("internal.error");
    expect(JSON.stringify(p)).not.toContain("hunter2");
    expect(problemFromError("a string")).toMatchObject({ code: "internal.error", status: 500 });
    expect(problemFromError(null).code).toBe("internal.error");
  });
  it("maps TimeoutError to dependency.timeout", () => {
    expect(problemFromError(new DOMException("t", "TimeoutError")).code).toBe("dependency.timeout");
  });
  it("registerError: class and predicate, registration order, unregister", () => {
    class NotFoundThing extends Error {}
    const un1 = registerError(NotFoundThing, "not_found.resource");
    const un2 = registerError((e) => typeof e === "object" && e !== null && (e as { tag?: string }).tag === "dup", "conflict.duplicate");
    expect(problemFromError(new NotFoundThing("x")).code).toBe("not_found.resource");
    expect(problemFromError({ tag: "dup" }).code).toBe("conflict.duplicate");
    un1();
    expect(problemFromError(new NotFoundThing("x")).code).toBe("internal.error");
    un2();
    expect(problemFromError({ tag: "dup" }).code).toBe("internal.error");
    expect(() => registerError(Error, "nope.nope")).toThrow();
  });
  it("failureFromError builds a conforming failure envelope", () => {
    const env = failureFromError(new ApiError("not_found.resource"));
    expect(env.status).toBe(404);
    expect(validateEnvelope(env).ok).toBe(true);
    expect(failureFromError(new Error("boom")).status).toBe(500);
  });
});

describe("fieldIssue (contract 3.3)", () => {
  it("defaults args.field to the last pointer segment and renders the template", () => {
    const p = fieldIssue("/items/2/sku", "validation.too_long", { max: 8 });
    expect(p).toMatchObject({ code: "validation.too_long", pointer: "/items/2/sku", status: 422, args: { field: "sku", max: 8 } });
    expect(p.message).toBe("sku must be at most 8 characters");
    expect(fieldIssue("/name", "validation.required").args.field).toBe("name");
    expect(fieldIssue("/a~1b", "validation.invalid").args.field).toBe("a/b");
    expect(fieldIssue("/email", "conflict.duplicate").status).toBe(409);
    expect(() => fieldIssue("/x", "bogus.code")).toThrow();
  });
  it("is usable in a failure envelope", () => {
    expect(validateEnvelope(failure([fieldIssue("/name", "validation.required")])).ok).toBe(true);
  });
});

describe("observer (contract 5)", () => {
  const unsubs: Array<() => void> = [];
  afterEach(() => { while (unsubs.length) unsubs.pop()!(); });

  it("fires start from resolveRequestIdentity and stop once from respond/envelopeResponse", () => {
    const events: RequestEvent[] = [];
    unsubs.push(addObserver((e) => { events.push(e); }));
    const identity = resolveRequestIdentity({ "x-request-id": "AAAAAAAAAAAA" }, { trusted: false, method: "GET", path: "/users" });
    const env = failure(problem("not_found.resource"), {
      meta: { request: { id: identity.id, parent_id: identity.parentId, trace_id: identity.traceId, received_at: "2026-12-17T12:00:00Z" } },
    });
    respond(undefined, env);
    envelopeResponse(env); // second render of the same request: no second stop
    expect(events.map((e) => e.event)).toEqual(["start", "stop"]);
    const [start, stop] = events;
    expect(start).toMatchObject({ request_id: identity.id, parent_id: "AAAAAAAAAAAA", method: "GET", path: "/users" });
    expect(stop).toMatchObject({
      event: "stop", request_id: identity.id, method: "GET", path: "/users",
      status: 404, outcome: "failure", kind: "error", codes: ["not_found.resource"],
    });
    expect((stop as { duration_ms: number }).duration_ms).toBeGreaterThanOrEqual(0);
  });
  it("fires stop through the problem+json path with a Request for fallback fields", () => {
    const events: RequestEvent[] = [];
    unsubs.push(addObserver((e) => { events.push(e); }));
    const req = new Request("http://x.test/things?a=1", { method: "POST", headers: { accept: "application/problem+json" } });
    const res = respond(req, failure(problem("request.malformed")));
    expect(res.headers.get("content-type")).toBe("application/problem+json");
    expect(events).toHaveLength(1);
    expect(events[0]).toMatchObject({ event: "stop", method: "POST", path: "/things", codes: ["request.malformed"] });
  });
  it("swallows throwing and rejecting observers and supports unsubscribe", async () => {
    const seen: string[] = [];
    unsubs.push(addObserver(() => { throw new Error("boom"); }));
    unsubs.push(addObserver(async () => { throw new Error("async boom"); }));
    const off = addObserver((e) => { seen.push(e.event); });
    const u: Resource = { kind: "user", ref: "ref.user.1", version: "1" };
    expect(() => resolveRequestIdentity({}, { trusted: false })).not.toThrow();
    expect(() => respond(undefined, one(u))).not.toThrow();
    off();
    resolveRequestIdentity({}, { trusted: false });
    await new Promise((r) => setTimeout(r, 0));
    expect(seen).toEqual(["start", "stop"]);
  });
});

describe("propagation (contract 2.2)", () => {
  const identity = resolveRequestIdentity(
    { traceparent: "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-00" },
    { trusted: false },
  );
  it("propagationHeaders: our id, same trace and flags, new span", () => {
    const h = propagationHeaders(identity);
    expect(Object.keys(h).sort()).toEqual(["traceparent", "x-request-id"]);
    expect(h["x-request-id"]).toBe(identity.id);
    const tp = parseTraceparent(h.traceparent)!;
    expect(tp.traceId).toBe("0af7651916cd43dd8448eb211c80319c");
    expect(tp.flags).toBe("00");
    expect(tp.spanId).not.toBe("b7ad6b7169203331");
  });

  it("runWithIdentity / currentIdentity survive awaits and unwind", async () => {
    expect(currentIdentity()).toBeUndefined();
    await runWithIdentity(identity, async () => {
      await new Promise((r) => setTimeout(r, 1));
      expect(currentIdentity()).toBe(identity);
    });
    expect(currentIdentity()).toBeUndefined();
  });

  it("propagatingFetch adds headers in context, never overwrites, passes through outside", async () => {
    const calls: Headers[] = [];
    const fake = (async (_i: unknown, init?: { headers?: Headers }) => {
      calls.push(new Headers(init?.headers));
      return new Response("ok");
    }) as unknown as typeof fetch;
    const pf = propagatingFetch(fake);
    await pf("http://x.test/");
    expect(calls[0].get("x-request-id")).toBeNull();
    await runWithIdentity(identity, () => pf("http://x.test/", { headers: { "x-extra": "1" } }));
    expect(calls[1].get("x-request-id")).toBe(identity.id);
    expect(calls[1].get("traceparent")).toMatch(/^00-0af7651916cd43dd8448eb211c80319c-[0-9a-f]{16}-00$/);
    expect(calls[1].get("x-extra")).toBe("1");
    await runWithIdentity(identity, () => pf("http://x.test/", { headers: { "X-Request-Id": "mine", traceparent: "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01" } }));
    expect(calls[2].get("x-request-id")).toBe("mine");
    expect(calls[2].get("traceparent")).toBe("00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01");
    // a Request input contributes its own headers to the "already set" check
    await runWithIdentity(identity, () => pf(new Request("http://x.test/", { headers: { "x-request-id": "fromreq" } })));
    expect(calls[3].get("x-request-id")).toBe("fromreq");
  });
});
