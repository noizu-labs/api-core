// index.ts — public API of @noizu/api-core.
import type { Outcome, Envelope, One, Many, Batch } from "./envelope.js";
import type { ErrorCategory, Severity, Arg, RefString, Problem } from "./problem.js";
import type { Resource } from "./resource.js";
import type { Page } from "./page.js";
import type { Meta, RequestMeta, CacheMeta } from "./meta.js";
import type { MetaOptions, IdentityMetaOptions } from "./build.js";
import type { BatchItem } from "./batch.js";

export const VERSION = "0.4.0";

// §15 reference types.
export type { Outcome, Envelope, One, Many, Batch };
export type { ErrorCategory, Severity, Arg, RefString, Problem };
export type { Resource };
export type { Page };
export type { Meta, RequestMeta, CacheMeta };
export type { BatchItem };
export type { MetaOptions, IdentityMetaOptions };
export type { CodeDef, ProblemCode } from "./codes.js";
export type { ValidationIssue, ValidationResult } from "./validate.js";
export type { Traceparent, RequestIdentity, ResolveIdentityOptions } from "./requestid.js";
export type { EnvelopeInit } from "./server.js";
export type { ParseResult } from "./client.js";

// Error-code catalog accessors.
export { CODES, lookup } from "./codes.js";
export { ERROR_CATEGORIES } from "./codes.js";

// Request identity (section 12.2).
export {
  generateRequestId,
  SHORT_ID_REGEX,
  isShortId,
  isTrustedFormat,
  sanitizeReason,
  sanitizeIdentifier,
  parseTraceparent,
  makeTraceparent,
  resolveRequestIdentity,
} from "./requestid.js";

// Server adapters (sections 9 and 14).
export { envelopeResponse, negotiateProblem, respond, notModifiedResponse, etagMatches } from "./server.js";

// Client adapters.
export { parseEnvelope, requestIdHeaders } from "./client.js";

// Builders.
export {
  one,
  empty,
  metaFromIdentity,
  wrapKind,
  list,
  batch,
  fromBatch,
  failure,
  problem,
  partialFailureProblem,
  makeMeta,
  makeRequestMeta,
  nowRfc3339,
  shortId,
} from "./build.js";

// Validators (+ post-validation narrowing helpers).
export {
  validateEnvelope,
  validateProblem,
  asBatchItem,
  asCacheMeta,
  asPage,
  asProblem,
  asRequestMeta,
} from "./validate.js";

// 0.3.0 — cursor codec, filter hash, page params, Link header (contract 1).
export { createCursorCodec, cursorProblem, filterHash, parsePageParams, pageParamsProblem, linkHeader } from "./cursor.js";
export type {
  Cursor, CursorScalar, CursorErrorCode, CursorDecodeResult, CursorCodec, CursorCodecOptions,
  QueryParams, PageParamsOptions, PageParamsResult,
} from "./cursor.js";

// 0.3.0 — outbound request-id propagation (contract 2.2). The AsyncLocalStorage
// half is in the separate "@noizu/api-core/node" entry.
export { propagationHeaders } from "./propagation.js";

// 0.3.0 — errors to issues (contract 3).
export { ApiError, registerError, problemFromError, failureFromError, fieldIssue } from "./errors.js";

// 0.3.0 — cache metadata (contract 4).
export {
  aggregateCache, itemCache, withItemCache, cacheDiagnostics,
  formatVtag, parseVtag, surrogateKeys, cdnTagHeader,
} from "./cache.js";
export type {
  CacheEntry, CacheStatus, CacheInvalidation, AggregateCacheOptions,
  CacheDiagnostics, CacheDiagnosticsOptions, Vtag, CdnTagHeader,
} from "./cache.js";

// 0.3.0 — observer hooks (contract 5).
export { addObserver } from "./observer.js";
export type { Observer, RequestEvent, RequestStartEvent, RequestStopEvent } from "./observer.js";

// 0.4.0 — fragment-aware caching (contract-0.4).
export { createCacheScope, NoCacheScopeError, jsonCodec } from "./fragcache.js";
export type {
  Tag, Fragment, Lookup, CacheContext, CacheStore, Invalidator, Purger, Versioned, Codec, CachePolicy,
  CacheRequest, CacheConfig, CacheScope, CreateCacheScopeOptions, RevalidateResult,
} from "./fragcache.js";
export { MemoryStore } from "./memorystore.js";
export type { MemoryStoreOptions } from "./memorystore.js";
