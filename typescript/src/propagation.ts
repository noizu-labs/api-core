// propagation.ts — contract-0.3 section 2.2: outbound request-id propagation.
// Owns: propagationHeaders. The AsyncLocalStorage half lives in node.ts.
// Works with: requestid.ts only; no node:* imports.

import type { RequestIdentity } from "./requestid.js";
import { parseTraceparent, randomHex } from "./requestid.js";

/**
 * Headers for an outbound call made on behalf of `identity`:
 * `x-request-id` (ours) and a child `traceparent` (same trace id and flags,
 * fresh random span id). Nothing else is forwarded.
 */
export function propagationHeaders(identity: RequestIdentity): Record<string, string> {
  const parsed = parseTraceparent(identity.traceparent);
  const traceId = parsed?.traceId ?? identity.traceId;
  const flags = parsed?.flags ?? "01";
  return {
    "x-request-id": identity.id,
    traceparent: `00-${traceId}-${randomHex(8)}-${flags}`,
  };
}
