// SPEC.md section 5 — resources and the CacheMeta attachment of section 13.3.
import type { CacheMeta } from "./meta.js";

/**
 * One domain object, for example a user or a car. See SPEC.md section 5.
 * Domain fields beyond the three required ones come from extending this
 * interface (`interface User extends Resource { name: string }`); there is no
 * index signature, and the builders are generic over `T extends Resource`.
 * All keys are snake_case per section 3 rule 7.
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
}
