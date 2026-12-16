// SPEC.md section 15 — the reference type definitions, verbatim in shape.
import type { Page } from "./page.js";
import type { Meta } from "./meta.js";
import type { Problem } from "./problem.js";
import type { Resource } from "./resource.js";
import type { BatchItem } from "./batch.js";

/** The result of the request. See SPEC.md section 6. */
export type Outcome = "success" | "partial" | "failure";

/**
 * The top-level object of every JSON response body. D is the type of data.
 * See SPEC.md section 4.
 */
export interface Envelope<D> {
  outcome: Outcome;
  status: number;
  kind: string;
  data: D | null;
  pagination: Page | null;
  issues: Problem[];
  meta: Meta;
}

/** A response for one resource. Example: GET, POST, PUT or PATCH on /users/{id}. */
export type One<T extends Resource> = Envelope<T>;

/** A response for a list request. `data` is an array of resources. */
export type Many<T extends Resource> = Envelope<T[]>;

/**
 * A response for one request that operates on more than one resource.
 * Example: POST /users:batchCreate with 2 users. `data` has one BatchItem for
 * each request item, in the same order. Each item has its own outcome.
 * See SPEC.md section 10.
 */
export type Batch<T extends Resource> = Envelope<BatchItem<T>[]>;
