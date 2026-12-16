// SPEC.md sections 12 and 13 — request identity, tracing and cache metadata.

/** Request identity for log collation and tracing. See section 12. */
export interface RequestMeta {
  /** The request ID. */
  id: string;
  /** The untrusted caller-supplied ID. */
  parent_id?: string;
  /** The trace ID from `traceparent`. */
  trace_id?: string;
  /** The sanitized `X-Request-Reason` value. */
  reason?: string;
  /** The sanitized `X-Request-Device` value. */
  device_id?: string;
  /** The sanitized `X-Request-Session` value. */
  session_id?: string;
  /** The time the edge received the request. RFC 3339 UTC. */
  received_at: string;
  /** The server processing time. */
  duration_ms: number;
}

/** Application cache data. For a list, it is one aggregate for all entries. See section 13. */
export interface CacheMeta {
  status: "hit" | "miss" | "partial" | "stale" | "revalidated" | "bypass";
  /** The cache layer that sent the data. Example: `redis`, `ets`. */
  layer: string;
  /** The time the entry was written. RFC 3339 UTC. */
  stored_at: string;
  /** The time the entry expires. `null` if only vtag invalidation applies. */
  expires_at: string | null;
  /** The time to live in seconds. `null` if no TTL applies. */
  ttl_s: number | null;
  /** The entry age in seconds. */
  age_s: number;
  /** The invalidation methods. */
  invalidation: ("ttl" | "vtag" | "manual" | "write_through")[];
  /** The request ID of the request that populated the entry. */
  origin_request_id: string;
  /** The versioned tags. Send only to debug/internal scope callers. See section 13.2. */
  vtags?: string[];
}

/** Request, cache and version data. It is in all responses with a body. See section 4.2. */
export interface Meta {
  request: RequestMeta;
  /** `null` if no cache was used. */
  cache: CacheMeta | null;
  /** The API version that made the response. Example: `2026-12-01`. */
  api_version: string;
  /** The locale used to render messages. Example: `km-KH`. */
  locale: string;
}
