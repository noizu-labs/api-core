// index.ts — public API of @noizu/api-core.
import type { Outcome, Envelope, One, Many, Batch } from "./envelope.js";
import type { ErrorCategory, Severity, Arg, RefString, Problem } from "./problem.js";
import type { Resource } from "./resource.js";
import type { Page } from "./page.js";
import type { Meta, RequestMeta, CacheMeta } from "./meta.js";
import type { BatchItem } from "./batch.js";

export const VERSION = "0.1.0";

// §15 reference types.
export type { Outcome, Envelope, One, Many, Batch };
export type { ErrorCategory, Severity, Arg, RefString, Problem };
export type { Resource };
export type { Page };
export type { Meta, RequestMeta, CacheMeta };
export type { BatchItem };
export type { CodeDef, ProblemCode } from "./codes.js";
export type { ValidationIssue, ValidationResult } from "./validate.js";

// Error-code catalog accessors.
export { CODES, lookup } from "./codes.js";
export { ERROR_CATEGORIES } from "./codes.js";

// Builders.
export {
  one,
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
