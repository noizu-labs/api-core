// Demo user API over node:http, bridged to the api-core library's fetch-style Request/Response.
import { createServer } from "node:http";
import type { IncomingMessage, ServerResponse } from "node:http";
import {
  one, list, fromBatch, failure, problem, respond, envelopeResponse,
  resolveRequestIdentity, shortId, makeMeta,
} from "@noizu/api-core";
import type { Problem, BatchItem, Envelope, Resource, Meta } from "@noizu/api-core";

type MetaOptions = Parameters<typeof makeMeta>[0] & object;

type User = Resource & { kind: "user"; id: string; name: string; email: string };

const users: User[] = [];
const newId = () => "u_" + shortId(8);
function mk(id: string, name: string, email: string): User {
  return { kind: "user", ref: `ref.user.${id}`, version: "1", id, name, email };
}
users.push(mk("u_8Hk2pQ1x", "Ada", "ada@example.com"), mk("u_3Lm9zR2y", "Grace", "grace@example.com"));

const encodeCursor = (o: number) => "c1." + Buffer.from(JSON.stringify({ o })).toString("base64url");
function decodeCursor(c: string): number | null {
  if (!c.startsWith("c1.")) return null;
  try {
    const v = JSON.parse(Buffer.from(c.slice(3), "base64url").toString("utf8"));
    return v && typeof v === "object" && Number.isInteger(v.o) && v.o >= 0 ? v.o : null;
  } catch { return null; }
}

type Handler = (req: Request, meta: MetaOptions, params: string[], body: string) => Response;

function meta(req: Request): MetaOptions {
  const id = resolveRequestIdentity(req.headers, { trusted: false });
  return {
    request: {
      id: id.id, parent_id: id.parentId, trace_id: id.traceId,
      reason: id.reason, device_id: id.deviceId, session_id: id.sessionId,
    },
  };
}

const fail = (req: Request, m: MetaOptions, issues: Problem | Problem[]) =>
  respond(req, failure(issues, { meta: m }));

const parseJson = (body: string): unknown => { try { return JSON.parse(body); } catch { return undefined; } };
const isObj = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const malformed = (msg: string) => problem("request.malformed", { message: msg });

function validate(input: unknown, prefix = ""): Problem[] {
  const o = isObj(input) ? input : {};
  const out: Problem[] = [];
  for (const f of ["name", "email"]) {
    const v = o[f];
    if (typeof v !== "string" || v.trim() === "") {
      out.push(problem("validation.required", { message: `${f} is required`, args: { field: f }, pointer: `${prefix}/${f}` }));
    }
  }
  if (out.length === 0 && (o.name as string).length > 64) {
    out.push(problem("validation.too_long", { message: "name is too long", args: { field: "name", max: 64 }, pointer: `${prefix}/name` }));
  }
  if (out.length === 0 && users.some((u) => u.email === o.email)) {
    out.push(problem("conflict.duplicate", { message: "email is already taken", args: { field: "email" }, pointer: `${prefix}/email` }));
  }
  return out;
}

function create(input: unknown): { user?: User; issues: Problem[] } {
  const issues = validate(input);
  if (issues.length) return { issues };
  const o = input as { name: string; email: string };
  const u = mk(newId(), o.name, o.email);
  users.push(u);
  return { user: u, issues: [] };
}

const listUsers: Handler = (req, m) => {
  const q = new URL(req.url).searchParams;
  let limit = 20;
  if (q.has("limit")) {
    const raw = q.get("limit")!;
    limit = /^\d+$/.test(raw) ? Number(raw) : 0;
    if (limit < 1 || limit > 100) {
      return fail(req, m, problem("request.malformed", { message: "limit must be 1..100", parameter: "limit" }));
    }
  }
  let offset = 0;
  if (q.has("after")) {
    const o = decodeCursor(q.get("after")!);
    if (o === null) return fail(req, m, problem("request.invalid_cursor", { message: "invalid cursor", parameter: "after" }));
    offset = o;
  }
  const slice = users.slice(offset, offset + limit);
  const hasNext = offset + limit < users.length;
  const env = list(slice, {
    limit, has_next: hasNext, has_prev: offset > 0,
    next: hasNext ? encodeCursor(offset + limit) : null,
    prev: offset > 0 ? encodeCursor(Math.max(0, offset - limit)) : null,
    self: encodeCursor(offset),
  }, { kind: "list<user>", meta: m });
  return respond(req, env);
};

const notFound = (req: Request, m: MetaOptions, msg = "resource not found") =>
  fail(req, m, problem("not_found.resource", { message: msg }));

const getUser: Handler = (req, m, [id]) => {
  const u = users.find((x) => x.id === id);
  if (!u) return notFound(req, m);
  const env = one(u, { meta: m });
  const inm = req.headers.get("if-none-match");
  if (inm && inm.split(",").map((s) => s.trim()).some((t) => t === "*" || t === `"${u.version}"`)) {
    const headers = new Headers({ etag: `"${u.version}"`, "x-request-id": env.meta.request.id });
    return new Response(null, { status: 304, headers });
  }
  return respond(req, env);
};

const createUser: Handler = (req, m, _p, body) => {
  const parsed = parseJson(body);
  if (parsed === undefined) return fail(req, m, malformed("request body is not valid JSON"));
  const r = create(parsed);
  if (!r.user) return fail(req, m, r.issues);
  return respond(req, one(r.user, { status: 201, meta: m }), { location: `/users/${r.user.id}` });
};

const deleteUser: Handler = (req, m, [id]) => {
  const i = users.findIndex((x) => x.id === id);
  if (i < 0) return notFound(req, m);
  users.splice(i, 1);
  const env: Envelope<null> = {
    outcome: "success", status: 200, kind: "empty", data: null, pagination: null, issues: [],
    meta: makeMeta(m) as Meta,
  };
  return respond(req, env);
};

const batchCreate: Handler = (req, m, _p, body) => {
  const parsed = parseJson(body);
  if (!isObj(parsed) || !Array.isArray(parsed.items)) {
    return fail(req, m, malformed("body must be JSON with an items array"));
  }
  const items: BatchItem<User>[] = parsed.items.map((input, index) => {
    const r = create(input);
    if (r.user) return { index, outcome: "success", status: 201, data: r.user, issues: [] };
    const issues = r.issues.map((p) => ({ ...p, index }));
    return { index, outcome: "failure", status: issues[0].status, data: null, issues };
  });
  return respond(req, fromBatch(items, { meta: m }));
};

const unavailable: Handler = (req, m) =>
  fail(req, m, problem("dependency.unavailable", { message: "dependency unavailable", retry_after_s: 30 }));

interface Route { re: RegExp; methods: Record<string, Handler> }
const routes: Route[] = [
  { re: /^\/users$/, methods: { GET: listUsers, POST: createUser } },
  { re: /^\/users:batchCreate$/, methods: { POST: batchCreate } },
  { re: /^\/users\/([^/]+)$/, methods: { GET: getUser, DELETE: deleteUser } },
  { re: /^\/simulate\/unavailable$/, methods: { GET: unavailable } },
];

function handle(req: Request, body: string): Response {
  const m = meta(req);
  const path = new URL(req.url).pathname;
  for (const r of routes) {
    const match = r.re.exec(path);
    if (!match) continue;
    const h = r.methods[req.method];
    if (h) return h(req, m, match.slice(1).map(decodeURIComponent), body);
    const res = fail(req, m, problem("request.method_not_allowed", { message: `${req.method} not allowed` }));
    res.headers.set("allow", Object.keys(r.methods).join(", "));
    return res;
  }
  return notFound(req, m, "no such path");
}

async function bridge(inc: IncomingMessage, out: ServerResponse): Promise<void> {
  const chunks: Buffer[] = [];
  for await (const c of inc) chunks.push(c as Buffer);
  const body = Buffer.concat(chunks).toString("utf8");
  const headers = new Headers();
  for (const [k, v] of Object.entries(inc.headers)) {
    if (Array.isArray(v)) v.forEach((x) => headers.append(k, x)); else if (v !== undefined) headers.set(k, v);
  }
  const method = inc.method ?? "GET";
  const req = new Request(`http://${inc.headers.host ?? "localhost"}${inc.url ?? "/"}`, {
    method, headers, body: method === "GET" || method === "HEAD" || body === "" ? undefined : body,
  });
  let res: Response;
  try { res = handle(req, body); } catch (e) {
    console.error(e);
    res = envelopeResponse(failure(problem("request.malformed", { status: 500, message: "internal error" }), { status: 500 }));
  }
  const buf = Buffer.from(await res.arrayBuffer());
  const h: Record<string, string> = {};
  res.headers.forEach((v, k) => { h[k] = v; });
  out.writeHead(res.status, h);
  out.end(buf);
}

const port = Number(process.env.PORT ?? 4101);
createServer((i, o) => { void bridge(i, o); }).listen(port, () => console.log(`demo/typescript listening on :${port}`));
