// SPEC.md section 10 — batch item results.
import type { Problem } from "./problem.js";

/**
 * The result for one item of a batch request. `index` is its position in the
 * request (the first item is 0). See SPEC.md section 10.1.
 */
export interface BatchItem<T> {
  index: number;
  outcome: "success" | "failure";
  /** The HTTP status that a single request for this item would get. */
  status: number;
  /** The resource, or `null` on failure. */
  data: T | null;
  /** The problems for this item. `[]` on success. */
  issues: Problem[];
}
