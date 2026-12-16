// build.ts — builders that make conforming envelopes the default.
// Owns: one/list/batch/fromBatch/failure/problem + meta factories + kind derivation.
// Works with: codes.ts (catalog defaults), validate.ts (conformance gate on every builder return).
// Invariant: every returned envelope passes validateEnvelope; a violation throws (§4/§6/§10).
// Refreshed: 2026-12-16 (api-core 0.1.0 TypeScript lane).

import type { Envelope, Outcome, One, Many, Batch } from "./envelope.js";
import type { Problem, ErrorCategory, Severity } from "./problem.js";
import type { Resource } from "./resource.js";
import type { Page } from "./page.js";
import type { Meta, RequestMeta, CacheMeta } from "./meta.js";
import type { BatchItem } from "./batch.js";
import type { RequestIdentity } from "./requestid.js";
import { lookup } from "./codes.js";
import { validateEnvelope } from "./validate.js";

const DEFAULT_API_VERSION = "2026-12-01";
const DEFAULT_LOCALE = "en";
const ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";

export interface MetaOptions {
  request?: Partial<RequestMeta>;
  cache?: CacheMeta | null;
  api_version?: string;
  locale?: string;
}

/** A short request ID (section 12): 12 base62 chars. */
export function shortId(length = 12): string {
  const bytes = new Uint8Array(length);
  globalThis.crypto.getRandomValues(bytes);
  let out = "";
  for (let i = 0; i < length; i++) out += ALPHABET[bytes[i] % ALPHABET.length];
  return out;
}

/** RFC 3339 UTC timestamp, second precision (section 3 rule 5). */
export function nowRfc3339(): string {
  return new Date().toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** Build a complete RequestMeta with conforming defaults. */
export function makeRequestMeta(opts: Partial<RequestMeta> = {}): RequestMeta {
  return {
    id: opts.id ?? shortId(),
    parent_id: opts.parent_id,
    trace_id: opts.trace_id,
    reason: opts.reason,
    device_id: opts.device_id,
    session_id: opts.session_id,
    received_at: opts.received_at ?? nowRfc3339(),
    duration_ms: opts.duration_ms ?? 0,
  };
}

/** Build a complete Meta with conforming default request/api_version/locale. */
export function makeMeta(opts: MetaOptions = {}): Meta {
  return {
    request: makeRequestMeta(opts.request ?? {}),
    cache: opts.cache ?? null,
    api_version: opts.api_version ?? DEFAULT_API_VERSION,
    locale: opts.locale ?? DEFAULT_LOCALE,
  };
}

export interface IdentityMetaOptions {
  /** Required: the API version that produced the response. */
  apiVersion: string;
  /** Defaults to "en". */
  locale?: string;
  /** When the request was received (RFC 3339 string, Date or epoch ms). Overrides identity.receivedAt; defaults to it, else now. */
  receivedAt?: string | Date | number;
}

/**
 * Build a full Meta from a resolved request identity. `duration_ms` is
 * computed at call time (now minus `opts.receivedAt ?? identity.receivedAt`; 0 when neither is set).
 */
export function metaFromIdentity(identity: RequestIdentity, opts: IdentityMetaOptions): MetaOptions {
  const now = Date.now();
  const src = opts.receivedAt ?? identity.receivedAt;
  const received = src === undefined ? now : new Date(src).getTime();
  return {
    request: {
      id: identity.id,
      parent_id: identity.parentId,
      trace_id: identity.traceId,
      reason: identity.reason,
      device_id: identity.deviceId,
      session_id: identity.sessionId,
      received_at: new Date(received).toISOString().replace(/\.\d{3}Z$/, "Z"),
      duration_ms: Math.max(0, now - received),
    },
    cache: null,
    api_version: opts.apiVersion,
    locale: opts.locale ?? DEFAULT_LOCALE,
  };
}

// ── kind derivation (§5.2; alphabetical, no spaces when mixed) ──────

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/** `list<kind>` / alphabetical `list<kind1,kind2>` / `list<any>` when empty. */
export function listKind(kinds: readonly string[]): string {
  const unique = [...new Set(kinds)];
  if (unique.length === 0) return "list<any>";
  if (unique.length === 1) return `list<${unique[0]}>`;
  return `list<${unique.sort().join(",")}>`;
}

/**
 * `batch<kind>` from every item with non-null data (nulls skipped): one
 * distinct kind -> `batch<kind>`; several -> alphabetical union, no spaces
 * (`batch<car,user>`); none -> `batch<any>`.
 */
export function batchKind(items: readonly { data: unknown }[]): string {
  const kinds = items
    .map((item) => (isObject(item.data) ? (item.data as { kind?: unknown }).kind : undefined))
    .filter((k): k is string => typeof k === "string");
  const unique = [...new Set(kinds)];
  if (unique.length === 0) return "batch<any>";
  return `batch<${unique.sort().join(",")}>`;
}

/**
 * Wrap a bare kind ("user") as `prefix<kind>`; an already-wrapped kind
 * ("list<user>", "list<any>") passes through unchanged.
 */
export function wrapKind(prefix: "list" | "batch", kind: string): string {
  return kind.startsWith(`${prefix}<`) && kind.endsWith(">") ? kind : `${prefix}<${kind}>`;
}

// ── problem builder ─────────────────────────────────────────────────

/** Build a Problem from catalog defaults for `code`, with overrides. */
export function problem(code: string, overrides: Partial<Problem> = {}): Problem {
  const def = lookup(code);
  if (!def) throw new Error(`unknown problem code "${code}" (not in catalog/codes.json)`);
  const p: Problem = {
    type: overrides.type ?? code,
    code,
    category: (overrides.category ?? def.category) as ErrorCategory,
    severity: (overrides.severity ?? "error") as Severity,
    status: overrides.status ?? def.defaultStatus,
    title: overrides.title ?? def.title,
    message: overrides.message ?? overrides.title ?? def.title,
    args: overrides.args ?? {},
    retryable: overrides.retryable ?? def.retryable ?? false,
  };
  const template = overrides.template ?? def.template;
  if (template !== null) p.template = template;
  if (overrides.pointer !== undefined) p.pointer = overrides.pointer;
  if (overrides.parameter !== undefined) p.parameter = overrides.parameter;
  if (overrides.retry_after_s !== undefined) p.retry_after_s = overrides.retry_after_s;
  if (overrides.index !== undefined) p.index = overrides.index;
  return p;
}

// ── envelope builders ───────────────────────────────────────────────

export interface WriteOptions {
  /** "success" (default) or "partial". Use failure() for failures. */
  outcome?: "success" | "partial";
  /** Override the derived status. */
  status?: number;
  /** Extra top-level issues. */
  issues?: Problem[];
  /** Meta overrides (request/cache/api_version/locale). */
  meta?: MetaOptions;
  /** Override the derived envelope kind. For list/batch a bare kind ("user") is wrapped as "list<user>" / "batch<user>". */
  kind?: string;
}

function assertConforming(env: Envelope<unknown>): void {
  const result = validateEnvelope(env);
  if (!result.ok) {
    throw new Error(
      "builder produced a non-conforming envelope: " +
        result.errors.map((e) => `[${e.rule} SS${e.section}] ${e.message}`).join("; "),
    );
  }
}

/** §9: a response for one resource. Kind derives as `<kind>` from the resource. */
export function one<T extends Resource>(resource: T, opts: WriteOptions = {}): One<T> {
  const env: Envelope<T> = {
    outcome: opts.outcome ?? "success",
    status: opts.status ?? 200,
    kind: opts.kind ?? resource.kind,
    data: resource,
    pagination: null,
    issues: opts.issues ?? [],
    meta: makeMeta(opts.meta),
  };
  assertConforming(env);
  return env;
}

/** §9: an empty success (DELETE): status 200, kind "empty", data null. */
export function empty(meta: MetaOptions = {}, opts: Omit<WriteOptions, "meta"> = {}): Envelope<null> {
  const env: Envelope<null> = {
    outcome: opts.outcome ?? "success",
    status: opts.status ?? 200,
    kind: opts.kind ?? "empty",
    data: null,
    pagination: null,
    issues: opts.issues ?? [],
    meta: makeMeta(meta),
  };
  assertConforming(env);
  return env;
}

/** §9: a list response. Kind derives as `list<kind>` (alphabetical when mixed). */
export function list<T extends Resource>(
  resources: T[],
  pagination: Page,
  opts: WriteOptions = {},
): Many<T> {
  const env: Envelope<T[]> = {
    outcome: opts.outcome ?? "success",
    status: opts.status ?? 200,
    kind: opts.kind !== undefined ? wrapKind("list", opts.kind) : listKind(resources.map((r) => r.kind)),
    data: resources,
    pagination,
    issues: opts.issues ?? [],
    meta: makeMeta(opts.meta),
  };
  assertConforming(env);
  return env;
}

/** §10: a batch response; delegates to the §10.2 rollup in fromBatch(). */
export function batch<T extends Resource>(items: BatchItem<T>[], opts: WriteOptions = {}): Batch<T> {
  return fromBatch(items, opts);
}

/** §10.3 batch.partial_failure problem: {failed, total} args, catalog defaults. */
export function partialFailureProblem(failed: number, total: number): Problem {
  return problem("batch.partial_failure", {
    status: 200,
    args: { failed, total },
    message: `${failed} of ${total} items failed`,
  });
}

/**
 * §10.2 outcome/status rollup. Partial appends batch.partial_failure with
 * {failed, total} args (§10.3). An all-failed batch gets the shared item
 * status, or 422 when statuses differ, and keeps the item results in `data`
 * (§10.2; no top-level problem is named for that case — matches the Elixir lane).
 */
export function fromBatch<T extends Resource>(
  items: BatchItem<T>[],
  opts: WriteOptions = {},
): Batch<T> {
  const total = items.length;
  const failed = items.filter((item) => item.outcome === "failure");
  let outcome: Outcome;
  let status: number;
  let issues: Problem[];
  if (failed.length === 0) {
    outcome = "success";
    status = opts.status ?? 200;
    issues = [...(opts.issues ?? [])];
  } else if (failed.length === total) {
    const statuses = new Set(items.map((item) => item.status));
    outcome = "failure";
    status = opts.status ?? (statuses.size === 1 ? items[0].status : 422);
    issues = [...(opts.issues ?? [])];
  } else {
    outcome = "partial";
    status = opts.status ?? 200;
    issues = [...(opts.issues ?? []), partialFailureProblem(failed.length, total)];
  }
  const env: Envelope<BatchItem<T>[]> = {
    outcome,
    status,
    kind: opts.kind !== undefined ? wrapKind("batch", opts.kind) : batchKind(items),
    data: items,
    pagination: null,
    issues,
    meta: makeMeta(opts.meta),
  };
  assertConforming(env);
  return env;
}

/**
 * Failure builder. Forces data null and kind "error". Throws on any §6
 * violation: no severity-error issue, a non-4xx/5xx status, or a pagination
 * argument (§4: pagination is null outside list responses).
 */
export function failure(
  issues: Problem | Problem[],
  opts: { status?: number; kind?: string; meta?: MetaOptions } = {},
): Envelope<null> {
  const items = Array.isArray(issues) ? issues : [issues];
  if (!items.some((p) => p.severity === "error")) {
    throw new Error('§6: a failure envelope requires at least one issue with severity "error".');
  }
  const firstError = items.find((p) => p.severity === "error") as Problem;
  const status = opts.status ?? firstError.status ?? 500;
  if (status < 400 || status > 599) {
    throw new Error(`§6: a failure envelope requires a 4xx/5xx status, got ${status}.`);
  }
  const env: Envelope<null> = {
    outcome: "failure",
    status,
    kind: opts.kind ?? "error",
    data: null,
    pagination: null,
    issues: [...items],
    meta: makeMeta(opts.meta),
  };
  assertConforming(env);
  return env;
}
