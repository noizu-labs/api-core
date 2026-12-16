// validate.ts — SPEC.md conformance validators for envelopes and problems.
// Owns: validateEnvelope / validateProblem + type-narrowing helpers (as*).
// Works with: problem.ts, batch.ts, meta.ts, page.ts type shapes only (no imports of build).
// Invariant: every rule cites its SPEC.md section in `section`; goldens (incl. §16.4 "id" quirk) pass.
// Refreshed: 2026-12-16 (api-core 0.1.0 TypeScript lane).

import type { Arg, ErrorCategory, Problem, Severity } from "./problem.js";
import type { BatchItem } from "./batch.js";
import type { CacheMeta, RequestMeta } from "./meta.js";
import type { Page } from "./page.js";

export interface ValidationIssue {
  /** Stable rule identifier, for example `outcome.status`. */
  rule: string;
  /** SPEC.md section the rule comes from, for example `6` or `7.5`. */
  section: string;
  message: string;
}

export type ValidationResult = { ok: true } | { ok: false; errors: ValidationIssue[] };

const OUTCOMES = new Set(["success", "partial", "failure"]);
const BATCH_OUTCOMES = new Set(["success", "failure"]);
const SEVERITIES: ReadonlySet<Severity> = new Set([
  "error",
  "warning",
  "notice",
  "deprecation",
  "trace",
]);
const CATEGORIES: ReadonlySet<ErrorCategory> = new Set([
  "request",
  "validation",
  "auth",
  "permission",
  "not_found",
  "conflict",
  "rate_limit",
  "dependency",
  "internal",
  "batch",
]);
const CACHE_STATUSES = new Set(["hit", "miss", "partial", "stale", "revalidated", "bypass"]);
const INVALIDATIONS = new Set(["ttl", "vtag", "manual", "write_through"]);

// RFC 3339 UTC: `2026-12-16T07:37:00Z`, fractional seconds allowed.
const RFC3339_UTC = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/;
// snake_case JSON keys, leading underscore allowed (`_cache`).
const SNAKE_CASE = /^[a-z_][a-z0-9_]*$/;

/**
 * Documented PII heuristic per SPEC.md section 7.5: a raw string that looks
 * like an email address, in problem `message`, `template` or anywhere inside
 * `args`. This is a heuristic, not a guarantee — it cannot catch names,
 * phones or free text the way a human reviewer can.
 */
// The lookbehind makes a match start only at the beginning of a run of
// local-part characters, so a long run without "@" is scanned once instead of
// once per start position (CodeQL js/polynomial-redos). Same matches as before.
const EMAIL_LIKE = /(?<![A-Za-z0-9._%+-])[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/;

type Err = (rule: string, section: string, message: string) => void;

const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

const isInt = (v: unknown): v is number => typeof v === "number" && Number.isInteger(v);

/** Scan a value recursively for email-like raw strings (documented heuristic). */
function containsEmailLike(value: unknown): boolean {
  if (typeof value === "string") return EMAIL_LIKE.test(value);
  if (Array.isArray(value)) return value.some(containsEmailLike);
  if (isObject(value)) return Object.values(value).some(containsEmailLike);
  return false;
}

function argsContainEmailLike(args: unknown): boolean {
  if (!isObject(args)) return false;
  return Object.values(args).some((arg: unknown) => {
    // Typed args ({t, v}): scan `v`; the tag itself is a fixed vocabulary word.
    if (isObject(arg) && "t" in arg) return containsEmailLike((arg as { v: unknown }).v);
    return containsEmailLike(arg as Arg);
  });
}

/** Problem-object checks shared by `issues[]` items and standalone §14.3 bodies. */
function checkProblem(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("problem.object", "7.1", `${path} must be a Problem object`);
    return;
  }
  const required: Array<[string, string]> = [
    ["type", "7.1"],
    ["code", "7.1"],
    ["category", "7.1"],
    ["severity", "7.1"],
    ["status", "7.1"],
    ["title", "7.1"],
    ["message", "7.1"],
    ["args", "7.1"],
    ["retryable", "7.1"],
  ];
  for (const [field, reqSection] of required) {
    if (!(field in value) || value[field] === undefined) {
      add("problem.field-present", reqSection, `${path} is missing required field "${field}"`);
    }
  }
  if (typeof value.code === "string" && typeof value.type === "string" && value.type !== value.code) {
    add("problem.type-code", "7.2", `${path}: "type" must have the same value as "code"`);
  }
  if (
    typeof value.category === "string" &&
    !CATEGORIES.has(value.category as ErrorCategory)
  ) {
    add("problem.category", "8", `${path}: category "${value.category}" is not a known ErrorCategory`);
  }
  if (typeof value.severity === "string" && !SEVERITIES.has(value.severity as Severity)) {
    add("problem.severity", "7.1", `${path}: severity "${value.severity}" is not in the severity enum`);
  }
  if ("status" in value && value.status !== undefined && !isInt(value.status)) {
    add("problem.status", "7.1", `${path}: status must be an integer`);
  }
  if ("args" in value && value.args !== undefined && !isObject(value.args)) {
    add("problem.args", "7.4", `${path}: args must be an object of named, typed values`);
  }
  if ("retryable" in value && value.retryable !== undefined && typeof value.retryable !== "boolean") {
    add("problem.retryable", "7.1", `${path}: retryable must be a boolean`);
  }
  // §7.5 PII heuristic over message, template and args.
  if (typeof value.message === "string" && EMAIL_LIKE.test(value.message)) {
    add("problem.pii", "7.5", `${path}: message contains an email-like raw string (personal data)`);
  }
  if (typeof value.template === "string" && EMAIL_LIKE.test(value.template)) {
    add("problem.pii", "7.5", `${path}: template contains an email-like raw string (personal data)`);
  }
  if ("args" in value && argsContainEmailLike(value.args)) {
    add("problem.pii", "7.5", `${path}: args contain an email-like raw string (personal data)`);
  }
}

const checkRfc3339 = (v: unknown): v is string =>
  typeof v === "string" && RFC3339_UTC.test(v);

function checkRequestMeta(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("meta.request", "4.2", `${path} must be an object`);
    return;
  }
  if (!("id" in value) || typeof value.id !== "string") {
    add("meta.request.id", "12.3", `${path}.id must be a string`);
  }
  if (!checkRfc3339(value.received_at)) {
    add("meta.request.received_at", "3", `${path}.received_at must be RFC 3339 UTC (example: 2026-12-16T07:37:00Z)`);
  }
  if (!isInt(value.duration_ms)) {
    add("meta.request.duration_ms", "12.3", `${path}.duration_ms must be an integer`);
  }
}

function checkCacheMeta(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("meta.cache", "4.2", `${path} must be an object or null`);
    return;
  }
  if (typeof value.status !== "string" || !CACHE_STATUSES.has(value.status)) {
    add("meta.cache.status", "13.1", `${path}.status must be hit|miss|partial|stale|revalidated|bypass`);
  }
  if (typeof value.layer !== "string") {
    add("meta.cache.layer", "13.1", `${path}.layer must be a string`);
  }
  if (!checkRfc3339(value.stored_at)) {
    add("meta.cache.stored_at", "3", `${path}.stored_at must be RFC 3339 UTC`);
  }
  if (value.expires_at !== null && value.expires_at !== undefined && !checkRfc3339(value.expires_at)) {
    add("meta.cache.expires_at", "3", `${path}.expires_at must be RFC 3339 UTC or null`);
  }
  if (value.ttl_s !== null && value.ttl_s !== undefined && !isInt(value.ttl_s)) {
    add("meta.cache.ttl_s", "13.1", `${path}.ttl_s must be an integer or null`);
  }
  if (!isInt(value.age_s)) {
    add("meta.cache.age_s", "13.1", `${path}.age_s must be an integer`);
  }
  if (
    !Array.isArray(value.invalidation) ||
    value.invalidation.some((m) => typeof m !== "string" || !INVALIDATIONS.has(m))
  ) {
    add("meta.cache.invalidation", "13.1", `${path}.invalidation must be an array of ttl|vtag|manual|write_through`);
  }
  if (typeof value.origin_request_id !== "string") {
    add("meta.cache.origin_request_id", "13.1", `${path}.origin_request_id must be a string`);
  }
}

function checkMeta(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("meta.object", "4.2", `${path} must be an object`);
    return;
  }
  checkRequestMeta(value.request, add, `${path}.request`);
  if ("cache" in value && value.cache !== null) checkCacheMeta(value.cache, add, `${path}.cache`);
  if (!("cache" in value)) {
    add("meta.cache-present", "4.2", `${path}.cache is required (null if no cache was used)`);
  }
  if (typeof value.api_version !== "string") {
    add("meta.api_version", "4.2", `${path}.api_version must be a string`);
  }
  if (typeof value.locale !== "string") {
    add("meta.locale", "4.2", `${path}.locale must be a string`);
  }
}

function checkPage(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("pagination.object", "11.1", `${path} must be an object`);
    return;
  }
  if (!isInt(value.limit)) add("pagination.limit", "11.1", `${path}.limit must be an integer`);
  if (typeof value.has_next !== "boolean") add("pagination.has_next", "11.1", `${path}.has_next must be a boolean`);
  if (typeof value.has_prev !== "boolean") add("pagination.has_prev", "11.1", `${path}.has_prev must be a boolean`);
  if (value.next !== null && typeof value.next !== "string") add("pagination.next", "11.1", `${path}.next must be a string or null`);
  if (value.prev !== null && typeof value.prev !== "string") add("pagination.prev", "11.1", `${path}.prev must be a string or null`);
  if (typeof value.self !== "string") add("pagination.self", "11.1", `${path}.self must be a string`);
  if ("total" in value && value.total !== undefined && !isInt(value.total)) {
    add("pagination.total", "11.1", `${path}.total must be an integer`);
  }
}

/**
 * Resource-object checks. All keys must be snake_case (section 3 rule 7);
 * `kind` and `version` are required (section 5.1); the identifier may be
 * `ref` or, matching the section 16.4 golden quirk, `id`.
 */
function checkResource(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("resource.object", "5.1", `${path} must be a resource object`);
    return;
  }
  for (const key of Object.keys(value)) {
    if (!SNAKE_CASE.test(key)) {
      add("resource.snake-case", "3", `${path}: resource key "${key}" is not snake_case`);
    }
  }
  if (!("kind" in value) || typeof value.kind !== "string") {
    add("resource.kind", "5.1", `${path} is missing required field "kind"`);
  }
  if (!("version" in value) || typeof value.version !== "string") {
    add("resource.version", "5.1", `${path} is missing required field "version"`);
  }
  if (!("ref" in value) && !("id" in value)) {
    add("resource.ref", "5.1", `${path} is missing its identifier ("ref"; goldens may use "id")`);
  }
  if ("_cache" in value) checkCacheMeta(value._cache, add, `${path}._cache`);
}

function checkBatchItem(value: unknown, add: Err, path: string): void {
  if (!isObject(value)) {
    add("batch.item", "10.1", `${path} must be a batch item object`);
    return;
  }
  if (!isInt(value.index)) add("batch.index", "10.1", `${path}.index must be an integer`);
  if (typeof value.outcome !== "string" || !BATCH_OUTCOMES.has(value.outcome)) {
    add("batch.outcome", "10.1", `${path}.outcome must be success or failure`);
  }
  if (!isInt(value.status)) add("batch.status", "10.1", `${path}.status must be an integer`);
  if (value.data === null || value.data === undefined) {
    // fine: null on failure, or absent
  } else if (value.outcome === "failure") {
    add("batch.data-null", "10.1", `${path}: data must be null on a failed batch item`);
  } else {
    checkResource(value.data, add, `${path}.data`);
  }
  if (!Array.isArray(value.issues)) {
    add("batch.issues", "10.1", `${path}.issues must be an array of Problem`);
  } else {
    value.issues.forEach((issue, i) => checkProblem(issue, add, `${path}.issues[${i}]`));
  }
}

/**
 * Validate one response envelope against SPEC.md sections 3–13.
 * Returns `{ ok: true }` or the list of rule violations with their sections.
 */
export function validateEnvelope(value: unknown): ValidationResult {
  const errors: ValidationIssue[] = [];
  const add: Err = (rule, section, message) => errors.push({ rule, section, message });

  if (!isObject(value)) {
    return { ok: false, errors: [{ rule: "envelope.object", section: "4", message: "envelope must be a JSON object" }] };
  }
  const env = value;

  // §4: all seven top-level fields present, no undefined.
  for (const field of ["outcome", "status", "kind", "data", "pagination", "issues", "meta"]) {
    if (!(field in env) || env[field] === undefined) {
      add("envelope.field-present", "4", `missing required top-level field "${field}" (section 3 rule 2: never omit a field)`);
    }
  }

  const outcome = typeof env.outcome === "string" ? env.outcome : undefined;
  const status = env.status;

  if (outcome !== undefined && !OUTCOMES.has(outcome)) {
    add("outcome.enum", "4", `outcome "${outcome}" must be success, partial or failure`);
  }
  if ("status" in env && env.status !== undefined && !isInt(status)) {
    add("status.integer", "4", `status must be an integer, got ${JSON.stringify(status)}`);
  }

  // §6: outcome/status consistency.
  if (outcome !== undefined && isInt(status)) {
    if (outcome === "success" && !((status >= 200 && status <= 299) || status === 304)) {
      add("outcome.status", "6", `outcome "success" requires a 2xx status or 304, got ${status}`);
    }
    if (outcome === "partial" && status !== 200) {
      add("outcome.status", "6", `outcome "partial" requires status 200, got ${status}`);
    }
    if (outcome === "failure" && !(status >= 400 && status <= 599)) {
      add("outcome.status", "6", `outcome "failure" requires a 4xx or 5xx status, got ${status}`);
    }
  }

  // §4.1: failure forces data null — except batch envelopes, whose §10.2
  // all-failed reading keeps the BatchItem[] results in data (cross-lane agreed).
  const kind = typeof env.kind === "string" ? env.kind : "";
  const isBatchKind = kind.startsWith("batch<");
  if (outcome === "failure" && !isBatchKind && "data" in env && env.data !== null) {
    add("failure.data-null", "4.1", `outcome "failure" requires data === null`);
  }

  // issues array and severity bookkeeping.
  let errorSeverityCount = 0;
  if ("issues" in env && env.issues !== undefined) {
    if (!Array.isArray(env.issues)) {
      add("issues.array", "4", "issues must be an array of Problem");
    } else {
      env.issues.forEach((issue, i) => {
        checkProblem(issue, add, `issues[${i}]`);
        if (isObject(issue) && issue.severity === "error") errorSeverityCount += 1;
      });
    }
  }
  if (outcome === "failure" && errorSeverityCount === 0 && !isBatchKind) {
    add("failure.error-issue", "6", `outcome "failure" requires at least one issue with severity "error"`);
  }
  if (outcome === "partial" && errorSeverityCount === 0) {
    add("partial.error-issue", "6", `outcome "partial" requires at least one issue with severity "error"`);
  }
  if (outcome === "success" && errorSeverityCount > 0) {
    add("success.no-error", "6", `outcome "success" must not carry issues with severity "error"`);
  }

  // data routing by envelope kind.
  const data = env.data;
  if (data !== null && data !== undefined) {
    if (kind.startsWith("batch<")) {
      if (!Array.isArray(data)) {
        add("batch.data-array", "10", `kind "${kind}" requires data to be an array of batch items`);
      } else {
        data.forEach((item, i) => checkBatchItem(item, add, `data[${i}]`));
      }
    } else if (kind.startsWith("list<")) {
      if (!Array.isArray(data)) {
        add("list.data-array", "4.1", `kind "${kind}" requires data to be an array`);
      } else {
        data.forEach((item, i) => checkResource(item, add, `data[${i}]`));
      }
    } else if (Array.isArray(data)) {
      data.forEach((item, i) => checkResource(item, add, `data[${i}]`));
    } else {
      checkResource(data, add, "data");
    }
  }

  // §11.1 pagination.
  if ("pagination" in env && env.pagination !== null && env.pagination !== undefined) {
    checkPage(env.pagination, add, "pagination");
  }

  // §4.2 / §12 / §13 meta.
  if ("meta" in env && env.meta !== undefined) {
    checkMeta(env.meta, add, "meta");
  }

  return errors.length > 0 ? { ok: false, errors } : { ok: true };
}

/**
 * Validate one standalone Problem object (the §14.3 `Accept:
 * application/problem+json` body). Extra RFC 9457 members (`detail`,
 * `request_id`) are allowed.
 */
export function validateProblem(value: unknown): ValidationResult {
  const errors: ValidationIssue[] = [];
  const add: Err = (rule, section, message) => errors.push({ rule, section, message });
  checkProblem(value, add, "problem");
  return errors.length > 0 ? { ok: false, errors } : { ok: true };
}

/** Narrow a validated request-meta value (post-validation convenience). */
export function asRequestMeta(value: unknown): RequestMeta | undefined {
  return validateEnvelope({ outcome: "success", status: 200, kind: "empty", data: null, pagination: null, issues: [], meta: { request: value as RequestMeta, cache: null, api_version: "x", locale: "en" } }).ok
    ? (value as RequestMeta)
    : undefined;
}

/** Narrow a validated cache-meta value (post-validation convenience). */
export function asCacheMeta(value: unknown): CacheMeta | undefined {
  return validateEnvelope({ outcome: "success", status: 200, kind: "empty", data: null, pagination: null, issues: [], meta: { request: { id: "x", received_at: "2026-01-01T00:00:00Z", duration_ms: 0 }, cache: value as CacheMeta, api_version: "x", locale: "en" } }).ok
    ? (value as CacheMeta)
    : undefined;
}

/** Narrow a validated page value (post-validation convenience). */
export function asPage(value: unknown): Page | undefined {
  const errors: ValidationIssue[] = [];
  checkPage(value, (rule, section, message) => errors.push({ rule, section, message }), "pagination");
  return errors.length === 0 ? (value as Page) : undefined;
}

/** Narrow a validated problem value (post-validation convenience). */
export function asProblem(value: unknown): Problem | undefined {
  return validateProblem(value).ok ? (value as Problem) : undefined;
}

/** Narrow a validated batch item value (post-validation convenience). */
export function asBatchItem<T>(value: unknown): BatchItem<T> | undefined {
  const errors: ValidationIssue[] = [];
  checkBatchItem(value, (rule, section, message) => errors.push({ rule, section, message }), "item");
  return errors.length === 0 ? (value as BatchItem<T>) : undefined;
}
