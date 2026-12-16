// SPEC.md section 5 — resources and the CacheMeta attachment of section 13.3.
import type { CacheMeta } from "./meta.js";

/**
 * One domain object, for example a user or a car. See SPEC.md section 5.
 * Domain fields beyond the three required ones ride along as extra keys
 * (example: `name` in the section 16.1 golden).
 */
export interface Resource {
  /** The resource type in singular snake_case. Example: `user`, `car`, `robot`. */
  kind: string;
  /** The unique identifier, in the format `ref.{kind}.{key}`. See section 5.1. */
  ref: string;
  /** The resource version. It must match the `ETag` value. */
  version: string;
  /** Only with ?include=cache.items, list items only. See section 13.3. */
  _cache?: CacheMeta;
  /** Extra domain fields. All keys snake_case per section 3 rule 7. */
  [key: string]: unknown;
}
