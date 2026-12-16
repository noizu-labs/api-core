// SPEC.md sections 7 and 8 — Problem objects, categories and typed args.

/** The first segment of a problem code. It maps to an HTTP status range. See section 8. */
export type ErrorCategory =
  | "request"
  | "validation"
  | "auth"
  | "permission"
  | "not_found"
  | "conflict"
  | "rate_limit"
  | "dependency"
  | "internal"
  | "batch";

/** Severity of one problem. Only `error` causes `partial` or `failure`. See section 7.1. */
export type Severity = "error" | "warning" | "notice" | "deprecation" | "trace";

/** A resource reference in the format `ref.{kind}.{key}`. See section 5.1. */
export type RefString = `ref.${string}`;

/**
 * One template arg value. The client formats typed values for its locale.
 * See section 7.4.
 */
export type Arg =
  | RefString
  | string
  | number
  | boolean
  | null
  | { t: "datetime" | "date" | "money" | "plural" | "ref" | "redacted"; v: unknown };

/**
 * One error or warning. It extends RFC 9457 with i18n fields.
 * See SPEC.md section 7.
 */
export interface Problem {
  /** A short code with the same value as `code`. See section 7.2. */
  type: string;
  /** The stable problem identifier. It is also the i18n message key. */
  code: string;
  /** The first segment of `code`. See section 8. */
  category: ErrorCategory;
  severity: Severity;
  /** The HTTP status for this problem. */
  status: number;
  /** A short, generic message for this code, in the response locale. */
  title: string;
  /** The full message for this instance, in the response locale. */
  message: string;
  /** The ICU MessageFormat source of `message`. */
  template?: string;
  /** Named, typed values for the template. `{}` if none. */
  args: Record<string, Arg>;
  /** A JSON Pointer to the request body field. Example: `/email`. */
  pointer?: string;
  /** The name of the query parameter or header that caused the problem. */
  parameter?: string;
  /** `true` if the same request can succeed later. */
  retryable: boolean;
  /** Seconds before the client can retry. */
  retry_after_s?: number;
  /** The batch item index that the problem applies to. */
  index?: number;
}
