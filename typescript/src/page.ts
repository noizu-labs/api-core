// SPEC.md section 11 — cursor pagination data for list responses.
export interface Page {
  /** The maximum number of items in this page. */
  limit: number;
  /** `true` if there are more items after this page. */
  has_next: boolean;
  /** `true` if there are items before this page. */
  has_prev: boolean;
  /** The cursor for the next page. */
  next: string | null;
  /** The cursor for the previous page. */
  prev: string | null;
  /** The cursor that gets this same page again. */
  self: string;
  /** Send it only if it is cheap or the client sends `?include=total`. */
  total?: number;
}
