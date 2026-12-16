// errors.ts — contract-0.3 section 3: errors to issues.
// Owns: ApiError, registerError, problemFromError, failureFromError, fieldIssue.
// Works with: build.ts (problem, failure) and the generated catalog.
// Invariant: the internal.error fallback NEVER copies the thrown value's
// message, name or stack into the Problem (it can leak internals).

import type { Envelope } from "./envelope.js";
import type { MetaOptions } from "./build.js";
import type { Arg, Problem } from "./problem.js";
import { failure, problem } from "./build.js";
import { lookup } from "./codes.js";

/** An error that carries a catalog Problem. Throw it, then failureFromError(e). */
export class ApiError extends Error {
  readonly problem: Problem;
  /** `new ApiError(problem)` or `new ApiError("not_found.resource", { message, args })`. */
  constructor(problemOrCode: Problem | string, overrides: Partial<Problem> = {}, options?: { cause?: unknown }) {
    const p = typeof problemOrCode === "string" ? problem(problemOrCode, overrides) : problemOrCode;
    super(p.message, options);
    this.name = "ApiError";
    this.problem = p;
  }
}

type ErrorPredicate = (e: unknown) => boolean;
type ErrorConstructor_ = abstract new (...args: never[]) => unknown;

interface Registration {
  match: ErrorPredicate;
  code: string;
}

const registry: Registration[] = [];

function isConstructor(f: unknown): f is ErrorConstructor_ {
  if (typeof f !== "function") return false;
  const fn = f as { prototype?: unknown };
  if (fn.prototype === undefined) return false; // arrow functions
  return (
    f === Error ||
    fn.prototype instanceof Error ||
    /^class[\s{]/.test(Function.prototype.toString.call(f))
  );
}

/**
 * Map an error to a catalog code. `target` is a predicate or an error class
 * (matched with `instanceof`). Checked in registration order. Returns an
 * unregister function. Throws when `code` is not in the catalog.
 */
export function registerError(target: ErrorPredicate | ErrorConstructor_, code: string): () => void {
  if (lookup(code) === undefined) throw new Error(`registerError: unknown problem code "${code}"`);
  const match: ErrorPredicate = isConstructor(target)
    ? (e) => e instanceof (target as unknown as new (...a: never[]) => unknown)
    : (target as ErrorPredicate);
  const entry: Registration = { match, code };
  registry.push(entry);
  return () => {
    const i = registry.indexOf(entry);
    if (i >= 0) registry.splice(i, 1);
  };
}

const isTimeout = (e: unknown): boolean =>
  typeof e === "object" && e !== null && (e as { name?: unknown }).name === "TimeoutError";

/**
 * The Problem for any thrown value. Order: ApiError, timeout (`TimeoutError`,
 * e.g. AbortSignal.timeout) => dependency.timeout, registered mappings,
 * else internal.error with the catalog text only.
 */
export function problemFromError(e: unknown): Problem {
  if (e instanceof ApiError) return e.problem;
  if (isTimeout(e)) return problem("dependency.timeout");
  for (const r of registry) {
    let hit = false;
    try {
      hit = r.match(e);
    } catch {
      hit = false;
    }
    if (hit) return problem(r.code);
  }
  return problem("internal.error");
}

/** failure() envelope for any thrown value (see problemFromError). */
export function failureFromError(
  e: unknown,
  opts: { status?: number; kind?: string; meta?: MetaOptions } = {},
): Envelope<null> {
  return failure(problemFromError(e), opts);
}

// ── field validation issues (contract 3.3) ──────────────────────────

const unescapePointer = (s: string): string => s.replace(/~1/g, "/").replace(/~0/g, "~");

/** Last segment of an RFC 6901 pointer, unescaped ("" for the root pointer). */
function lastSegment(pointer: string): string {
  const i = pointer.lastIndexOf("/");
  return unescapePointer(i < 0 ? pointer : pointer.slice(i + 1));
}

/** Render the simple `{name}` / `{name, number}` placeholders the validation templates use. */
function renderTemplate(template: string, args: Record<string, Arg>): string {
  return template.replace(/\{\s*(\w+)\s*(?:,[^}]*)?\}/g, (whole, name: string) => {
    const v = args[name];
    return v === undefined || v === null || typeof v === "object" ? whole : String(v);
  });
}

/**
 * One field-level issue: `code` from the validation table (or
 * conflict.duplicate), `pointer` = RFC 6901 pointer, `args.field` defaults to
 * the last pointer segment, `message` rendered from the catalog template.
 */
export function fieldIssue(pointer: string, code: string, args: Record<string, Arg> = {}): Problem {
  const def = lookup(code);
  if (def === undefined) throw new Error(`fieldIssue: unknown problem code "${code}"`);
  const merged: Record<string, Arg> = { field: lastSegment(pointer), ...args };
  const message = def.template ? renderTemplate(def.template, merged) : def.title;
  return problem(code, { pointer, args: merged, message });
}
