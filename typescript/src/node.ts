// node.ts — the @noizu/api-core/node entry (contract-0.3 section 2.1/2.2, contract-0.4 section 3).
// Owns: runWithIdentity, currentIdentity, propagatingFetch, runWithCacheScope,
// currentCacheScope, fetchFragment, invalidateTags, and envelopeResponse/respond
// wrappers that fall back to currentCacheScope().
// Works with: node:async_hooks. This is the ONLY module that imports node:*;
// it is a separate export path so edge/browser bundles of the main entry
// keep working.

import { AsyncLocalStorage } from "node:async_hooks";
import type { RequestIdentity } from "./requestid.js";
import { propagationHeaders } from "./propagation.js";
import { NoCacheScopeError, type CacheScope, type Fragment, type Tag } from "./fragcache.js";
import { envelopeResponse as baseEnvelopeResponse, respond as baseRespond, type EnvelopeInit } from "./server.js";
import type { Envelope } from "./envelope.js";

const storage = new AsyncLocalStorage<RequestIdentity>();

/** Run `fn` with `identity` as the current request identity (also across awaits). */
export function runWithIdentity<T>(identity: RequestIdentity, fn: () => T): T {
  return storage.run(identity, fn);
}

/** The identity of the enclosing runWithIdentity call, or undefined. */
export function currentIdentity(): RequestIdentity | undefined {
  return storage.getStore();
}

type FetchFn = typeof globalThis.fetch;

/**
 * A fetch wrapper that adds `X-Request-Id` and a child `traceparent` when an
 * identity is in context. A header the caller already set is never overwritten.
 */
export function propagatingFetch(fetchImpl: FetchFn = globalThis.fetch): FetchFn {
  return (input, init) => {
    const identity = storage.getStore();
    if (identity === undefined) return fetchImpl(input, init);
    // Per fetch semantics init.headers replaces the Request's headers, so the
    // effective caller headers are init.headers when given, else the Request's.
    const base = init?.headers ?? (typeof input === "object" && input !== null && "headers" in input ? input.headers : undefined);
    const headers = new Headers(base);
    for (const [name, value] of Object.entries(propagationHeaders(identity))) {
      if (!headers.has(name)) headers.set(name, value);
    }
    return fetchImpl(input, { ...init, headers });
  };
}

// ── 0.4 cache scope (contract-0.4 section 3) ────────────────────────

const scopeStorage = new AsyncLocalStorage<CacheScope>();

/** Run `fn` with `scope` as the current cache scope (also across awaits). */
export function runWithCacheScope<T>(scope: CacheScope, fn: () => T): T {
  return scopeStorage.run(scope, fn);
}

/** The scope of the enclosing runWithCacheScope call, or undefined. */
export function currentCacheScope(): CacheScope | undefined {
  return scopeStorage.getStore();
}

/** `scope.fetch` on the current scope; with no scope it just calls `compute` (contract 4 step 1). */
export async function fetchFragment<T>(fragment: Fragment, compute: () => T | Promise<T>): Promise<T> {
  const scope = scopeStorage.getStore();
  return scope === undefined ? await compute() : scope.fetch(fragment, compute);
}

/** `scope.invalidate` on the current scope; rejects with NoCacheScopeError when there is none. */
export async function invalidateTags(...tags: Tag[]): Promise<void> {
  const scope = scopeStorage.getStore();
  if (scope === undefined) throw new NoCacheScopeError();
  await scope.invalidate(...tags);
}

/** `envelopeResponse` that falls back to `currentCacheScope()` when `init.cacheScope` is absent. */
export function envelopeResponse(envelope: Envelope<unknown>, init: EnvelopeInit = {}): Response {
  return baseEnvelopeResponse(envelope, withScope(init));
}

/** `respond` that falls back to `currentCacheScope()` when `init.cacheScope` is absent. */
export function respond(
  request: Parameters<typeof baseRespond>[0],
  envelope: Envelope<unknown>,
  init: EnvelopeInit = {},
): Response {
  return baseRespond(request, envelope, withScope(init));
}

function withScope(init: EnvelopeInit): EnvelopeInit {
  const scope = init.cacheScope ?? scopeStorage.getStore();
  return scope === undefined || init.cacheScope !== undefined ? init : { ...init, cacheScope: scope };
}
