// client.ts — caller-side helpers for consuming the envelope format.
// Owns: parseEnvelope (validated Response reading) and requestIdHeaders
// (the section 12.1 outbound header set).
// Works with: standard fetch globals only — no node:* imports.
// Invariant: parseEnvelope NEVER throws on a non-JSON or non-conforming
// body; it always reports via {ok: false, errors}.

import type { Envelope } from "./envelope.js";
import type { ValidationIssue } from "./validate.js";
import { validateEnvelope } from "./validate.js";
import {
  sanitizeReason,
  sanitizeIdentifier,
  type RequestIdentity,
} from "./requestid.js";

/** The result of parseEnvelope. */
export type ParseResult<T> =
  | { ok: true; envelope: Envelope<T>; response: Response }
  | { ok: false; errors: ValidationIssue[]; response: Response };

/**
 * Read a Response body as an envelope and validate it (sections 4/15).
 * Returns {ok: true, envelope, response} or {ok: false, errors, response}.
 * Never throws on non-JSON, network-free constructed responses, or
 * non-conforming bodies — parse and conformance problems surface as errors.
 */
export async function parseEnvelope<T>(res: Response): Promise<ParseResult<T>> {
  let text: string;
  try {
    text = await res.text();
  } catch (err) {
    return {
      ok: false,
      errors: [
        { rule: "body.read", section: "4", message: `could not read response body: ${String(err)}` },
      ],
      response: res,
    };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (err) {
    return {
      ok: false,
      errors: [
        { rule: "body.json", section: "4", message: `response body is not JSON: ${String(err)}` },
      ],
      response: res,
    };
  }

  const result = validateEnvelope(parsed);
  if (!result.ok) return { ok: false, errors: result.errors, response: res };
  return { ok: true, envelope: parsed as Envelope<T>, response: res };
}

/**
 * The outbound header set for a resolved request identity (section 12.1/12.2
 * step 6): `x-request-id`, `traceparent`, plus `x-request-reason` /
 * `x-request-device` / `x-request-session` when present (re-sanitized —
 * these strings can be logged by every downstream service).
 */
export function requestIdHeaders(identity: RequestIdentity): Record<string, string> {
  const headers: Record<string, string> = {
    "x-request-id": identity.id,
    traceparent: identity.traceparent,
  };
  const reason = sanitizeReason(identity.reason);
  const device = sanitizeIdentifier(identity.deviceId);
  const session = sanitizeIdentifier(identity.sessionId);
  if (reason !== "") headers["x-request-reason"] = reason;
  if (device !== "") headers["x-request-device"] = device;
  if (session !== "") headers["x-request-session"] = session;
  return headers;
}
