// Demo user API over node:http, bridged to the api-core library's fetch-style Request/Response.
import { createServer } from "node:http";
import type { IncomingMessage, ServerResponse } from "node:http";
import {
  one, list, empty, fromBatch, failure, problem, respond, envelopeResponse,
  resolveRequestIdentity, metaFromIdentity, notModifiedResponse, etagMatches, shortId,
  createCursorCodec, filterHash, parsePageParams, pageParamsProblem, cursorProblem,
} from "@noizu/api-core";
import type { Problem, BatchItem, Resource, MetaOptions } from "@noizu/api-core";

interface User extends Resource { id: string; name: string; email: string }

const users: User[] = [];
const newId = () => "u_" + shortId(8);
function mk(id: string, name: string, email: string): User {
  return { kind: "user", ref: `ref.user.${id}`, version: "1", id, name, email };
}
users.push(mk("u_8Hk2pQ1x", "Ada", "ada@example.com"), mk("u_3Lm9zR2y", "Grace", "grace@example.com"));

// Cursors are the library's signed c1. tokens (contract-0.3 section 1). The demo list has no
// filters, so the filter hash is the empty-params hash. k[0] is the page's start offset.
const CURSOR_KEY = process.env.API_CORE_DEMO_CURSOR_KEY ?? "api-core-demo-dev-key-0123456789abcdef-not-for-production";
const codec = createCursorCodec({ keys: [CURSOR_KEY] });
const FILTER_HASH = await filterHash({});

const mintCursor = (d: "next" | "prev", id: string, offset: number) =>
  codec.encode({ d, h: FILTER_HASH, id, k: [offset] });

type Handler = (req: Request, meta: MetaOptions, params: string[], body: string) => Response | Promise<Response>;

const meta = (req: Request): MetaOptions =>
  metaFromIdentity(
    resolveRequestIdentity(req.headers, { trusted: false, method: req.method, path: new URL(req.url).pathname }),
    { apiVersion: "2026-12-01" },
  );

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

const listUsers: Handler = async (req, m) => {
  const q = new URL(req.url).searchParams;
  const page = parsePageParams(q, { defaultLimit: 20, maxLimit: 100 });
  if (!page.ok) return fail(req, m, pageParamsProblem(page));
  const { limit } = page;
  let offset = 0;
  const token = page.after ?? page.before;
  if (token !== null) {
    const dir = page.after !== null ? "next" : "prev";
    const r = await codec.decode(token, { expectedHash: FILTER_HASH });
    const pos = r.ok && r.cursor.d === dir && Number.isInteger(r.cursor.k[0]) && (r.cursor.k[0] as number) >= 0 ? (r.cursor.k[0] as number) : null;
    if (!r.ok) return fail(req, m, cursorProblem(r.code, dir === "next" ? "after" : "before"));
    if (pos === null) return fail(req, m, cursorProblem("request.invalid_cursor", dir === "next" ? "after" : "before"));
    // after=<c> starts the page at the cursor; before=<c> ends it just before the cursor.
    offset = dir === "next" ? pos : Math.max(0, pos - limit);
  }
  const slice = users.slice(offset, offset + limit);
  const hasNext = offset + limit < users.length;
  const first = slice[0]?.id ?? "";
  const last = slice[slice.length - 1]?.id ?? "";
  const env = list(slice, {
    limit, has_next: hasNext, has_prev: offset > 0,
    next: hasNext ? await mintCursor("next", last, offset + limit) : null,
    prev: offset > 0 ? await mintCursor("prev", first, offset) : null,
    self: await mintCursor("next", first, offset),
  }, { kind: "user", meta: m });
  return respond(req, env, { linkBaseUrl: req.url });
};

const notFound = (req: Request, m: MetaOptions, msg = "resource not found") =>
  fail(req, m, problem("not_found.resource", { message: msg }));

const getUser: Handler = (req, m, [id]) => {
  const u = users.find((x) => x.id === id);
  if (!u) return notFound(req, m);
  if (etagMatches(req.headers.get("if-none-match"), u.version)) {
    return notModifiedResponse(u.version, { requestId: m.request?.id });
  }
  const env = one(u, { meta: m });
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
  const env = empty(m);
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

async function handle(req: Request, body: string): Promise<Response> {
  const m = meta(req);
  const path = new URL(req.url).pathname;
  for (const r of routes) {
    const match = r.re.exec(path);
    if (!match) continue;
    const h = r.methods[req.method];
    if (h) return await h(req, m, match.slice(1).map(decodeURIComponent), body);
    return respond(req, failure(problem("request.method_not_allowed", { message: `${req.method} not allowed` }), { meta: m }), {
      allow: Object.keys(r.methods),
    });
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
  try { res = await handle(req, body); } catch (e) {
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
