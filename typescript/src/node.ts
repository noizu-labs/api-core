// node.ts — the @noizu/api-core/node entry (contract-0.3 section 2.1/2.2).
// Owns: runWithIdentity, currentIdentity, propagatingFetch.
// Works with: node:async_hooks. This is the ONLY module that imports node:*;
// it is a separate export path so edge/browser bundles of the main entry
// keep working.

import { AsyncLocalStorage } from "node:async_hooks";
import type { RequestIdentity } from "./requestid.js";
import { propagationHeaders } from "./propagation.js";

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
