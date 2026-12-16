# API Response Format and Patterns

Specification · Simplified Technical English (ASD-STE100 style) · Dec 16, 2026 · @Keith Brings

## 1. Scope

All HTTP API responses that have a JSON body must use one envelope. The envelope is the same for success, partial success and failure.

This specification applies to:

- All public and internal REST endpoints.
- All responses with `Content-Type: application/json`.
- All error responses.

This specification uses Simplified Technical English (ASD-STE100) rules. Each sentence gives one instruction or one fact.

### 1.1 Conformance words

| Word | Meaning |
| --- | --- |
| must | The rule is mandatory. |
| must not | The action is prohibited. |
| should | Use the rule unless you have a documented reason. |
| can | The rule is optional. |

### 1.2 Standards used

- RFC 9110: HTTP semantics and status codes.
- RFC 9457: Problem Details for HTTP APIs. This replaces RFC 7807.
- RFC 9211: The `Cache-Status` header.
- RFC 8288: The `Link` header.
- RFC 7396: JSON Merge Patch.
- RFC 3339: Date and time format.
- W3C Trace Context: The `traceparent` header.
- ICU MessageFormat: Message templates.

## 2. Terms

| Term | Definition |
| --- | --- |
| Envelope | The top-level JSON object of every response body. |
| Resource | One domain object, for example a user or a car. |
| Kind | A string that identifies the type of a resource or envelope. |
| Outcome | The result of the request: `success`, `partial` or `failure`. |
| Problem | One error or warning object. Its format extends RFC 9457. |
| Code | A stable, dot-separated identifier for one type of problem. It is also the i18n message key. |
| Category | The first segment of a code. It maps to an HTTP status range. |
| Cursor | An opaque string that identifies a position in an ordered list. |
| Request ID | A short UUID that identifies one request in all logs. |
| Origin request ID | The request ID of the request that populated a cache entry. |
| Versioned tag (vtag) | A label in the format `<entity>:<id>@v<version>` that links a cache entry to its source data. |
| Batch | One request that operates on more than one resource. |

## 3. General rules

1. Use one envelope structure for all JSON responses.
2. Always include all top-level envelope fields. Do not omit a field. Use `null` or `[]` for an empty value.
3. The HTTP status code is the authority. The `status` field in the body must have the same value.
4. Set `outcome` from the result of the request. Do not calculate `outcome` from the HTTP status alone.
5. Write all timestamps in RFC 3339 format in UTC. Example: `2026-12-16T07:37:00Z`.
6. Write all identifiers as strings. Do not write identifiers as numbers.
7. Write all field names in `snake_case`.
8. Use `null` for a field that has no value. In a PATCH request body, an absent field means "do not change".
9. Do not put secrets, credentials or personal data in error `args`, vtags or headers.
10. Do not show internal system names to external clients. Example: send `dependency.unavailable`, not "postgres is down".

## 4. Envelope structure

Every JSON response body must be one envelope object with these seven fields.

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `outcome` | string | Yes | `success`, `partial` or `failure`. |
| `status` | integer | Yes | The HTTP status code. |
| `kind` | string | Yes | The envelope kind. See section 5. |
| `data` | object, array or null | Yes | One resource, an array of resources, or `null`. |
| `pagination` | object or null | Yes | Pagination data for list responses. `null` for other responses. |
| `issues` | array of Problem | Yes | All problems. Each has a `severity` of `error`, `warning`, `notice`, `deprecation` or `trace`. An error causes `failure` or `partial`. `[]` if there are none. Can hold other severities on `success`. |
| `meta` | object | Yes | Request, cache and version data. |

### 4.1 The data field

- For a request on one resource, `data` must be one resource object.
- For a list request, `data` must be an array. An empty list is `[]`.
- For a batch request, `data` must be an array of batch item results. See section 10.
- For a failure, `data` must be `null`.

### 4.2 The meta field

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `meta.request` | object | Yes | Request identity. See section 12. |
| `meta.cache` | object or null | Yes | Application cache data. See section 13. `null` if no cache was used. |
| `meta.api_version` | string | Yes | The API version that made the response. Example: `2026-12-01`. |
| `meta.locale` | string | Yes | The locale used to render messages. Example: `km-KH`. |

## 5. Resources and kind

Each resource object and each envelope must have a `kind` field. Clients use `kind` to deserialize polymorphic lists and to key caches.

### 5.1 Resource fields

Each resource object must have these fields:

| Field | Type | Value |
| --- | --- | --- |
| `kind` | string | The resource type in singular `snake_case`. Example: `user`, `car`, `robot`. |
| `ref` | string | The unique identifier of the resource, in the format `ref.{kind}.{key}`. The key can be a UUID, an integer, a tuple of refs or another value. Examples: `ref.user.4013242314`, `ref.group.{ref.organization.gnp,ref.section.r&d}`. Keep the `kind` field also. |
| `version` | string | The resource version. It must match the `ETag` value. |

### 5.2 Envelope kind values

| Response type | Envelope `kind` | Example |
| --- | --- | --- |
| One resource | `<kind>` | `user` |
| List | `list<kind>` | `list<user>` |
| Mixed list | `list<``kind1,kind2>` or `list<``any>` | `list<robot,user>`. Each item has its own `kind`. Write the kinds in alphabetical order with no spaces. Use `list<any>` only if the set of kinds is open. |
| Batch | `batch<kind>` | `batch<user>` |
| Async operation | `operation` | — |
| Failure | `error` | — |
| No resource (DELETE with 200) | `empty` | — |

## 6. Outcome and HTTP status

The `outcome` field tells the client if the request completed. The HTTP status tells the client the type of result.

| Outcome | When to use | HTTP status | `data` | `issues` |
| --- | --- | --- | --- | --- |
| `success` | The request completed fully. | 2xx or 304 | Resource, array or `null` | `[]` |
| `partial` | Some items completed and some items failed. Or some data sources failed. | 200 | The available results | One or more problems with severity `error` |
| `failure` | The request did not complete. | 4xx or 5xx | `null` | One or more problems with severity `error` |

### 6.1 Rules

1. Do not use status 207 Multi-Status. Use 200 with `outcome: partial`.
2. A `partial` response must identify each failed item or source in `issues`.
3. A `success` response can have items in `issues` with a severity other than `error`. These issues do not change the outcome.
4. A `failure` response must have at least one item in `issues` with severity `error`.
5. A response with status 204 or 304 has no body. Put request metadata in headers for these responses.

## 7. Problem objects and i18n

Each item in `issues` must be a Problem object. A Problem object extends RFC 9457 with i18n fields.

### 7.1 Problem fields

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `type` | string (URI reference) | Yes | A short code with the same value as `code`. Example: `validation.too_long`. It is a relative URI reference to the error catalog entry for this code. See section 7.2. |
| `code` | string | Yes | The stable problem identifier. It is also the i18n message key. Example: `validation.too_long`. |
| `category` | string | Yes | The first segment of `code`. See section 8. |
| `severity` | string | Yes | `error`, `warning`, `notice`, `deprecation` or `trace`. Only an error causes `partial` or `failure`. The other severities do not change the outcome. `warning`: the client should act on it. `notice`: information for the user. `deprecation`: a field, parameter or endpoint will be removed. Also send the `Deprecation` header. `trace`: debug data. Send it only to callers with a debug scope. |
| `status` | integer | Yes | The HTTP status for this problem. |
| `title` | string | Yes | A short, generic message for this code, in the response locale. |
| `message` | string | Yes | The full message for this instance, in the response locale. |
| `template` | string | No | The ICU MessageFormat source of `message`. |
| `args` | object | Yes | Named, typed values for the template. `{}` if none. |
| `pointer` | string | No | A JSON Pointer to the request body field. Example: `/email`. |
| `parameter` | string | No | The name of the query parameter or header that caused the problem. |
| `retryable` | boolean | Yes | `true` if the same request can succeed later. |
| `retry_after_s` | integer | No | Seconds before the client can retry. |
| `index` | integer | No | The batch item index that the problem applies to. |

### 7.2 Code format

- Write codes as `<category>.<specific_issue>` in `snake_case`.
- Do not change or reuse a code after release. Clients and translators use the code as a key.
- Add a new code for a new issue. Do not change the meaning of an existing code.
- Publish all codes in one error catalog. Example: `https://api.example.com/errors`. The catalog must show the code, category, status, title, template and args for each problem.
- The `type` field of each problem must be the short code, with the same value as `code`. Clients add it to the catalog base URL to get the entry. Example: `validation.too_long`.

### 7.3 Message rendering

1. Read the `Accept-Language` request header.
2. Select the best supported locale. If no locale matches, use `en`.
3. Render `title` and `message` in that locale.
4. Set the `Content-Language` response header to that locale.
5. Set `meta.locale` to that locale.

### 7.4 Templates and args

- Use ICU MessageFormat for templates. Do not use the gettext source-string-as-key model. ICU supports plurals, gender and select rules in one template.
- Use named args only. Do not use positional args.
- Send numbers as JSON numbers. The client formats them for its locale.
- Send dates, money and plurals as typed args, so that the client can format them:

```json
"args": {
  "field": "name",
  "max": 64,
  "deadline": { "t": "datetime", "v": "2026-12-31T00:00:00Z" },
  "price": { "t": "money", "v": { "amount": "12.50", "currency": "USD" } }
}
```

- A client can show `message` directly. A client can also look up `code` in its own catalog and render it with `args`.
- Do not put personal data in `args`. Problem objects are written to logs.

### 7.5 Personal data in problems

Personal data includes names, email addresses, phone numbers, postal addresses, government identifiers, payment data and free text that a user wrote. Problem objects must not contain personal data values.

1. Before you send a problem or write it to the logs, remove each personal data value from `message`, `template`, `args` and `args.debug`.
2. If the value is stored in a resource, replace it with a `ref` arg. The arg contains the `kind` and `id` of that resource. Do not send the value.
3. A client that must show the value must get the resource with a GET request. The normal permission rules apply to that request.
4. If the value is not stored in a resource, replace it with a `redacted` arg. Give the field name in a different arg.
5. Write the message without the value. Example: "A user with this email already exists", not the email address.
6. Do not use a personal data value as a resource `id`, a cache tag or a cursor sort key that a client can read.

```json
"args": {
  "field": "email",
  "owner": { "t": "ref", "v": { "kind": "user", "id": "u_8Hk2p" } },
  "value": { "t": "redacted", "v": null }
}
```

## 8. Error categories and status codes

Each problem category maps to one or more HTTP status codes. Use the most specific status in this table.

| Situation | HTTP status | Category | Example code | Retryable |
| --- | --- | --- | --- | --- |
| The JSON or query syntax is not valid. | 400 | `request` | `request.malformed` | No |
| A field value is not valid. | 422 | `validation` | `validation.required` | No |
| The credentials are missing or not valid. | 401 | `auth` | `auth.token_expired` | No |
| The caller is known but does not have permission. | 403 | `permission` | `permission.denied` | No |
| The resource does not exist, or the caller must not know that it exists. | 404 | `not_found` | `not_found.resource` | No |
| The HTTP method is not supported on this path. | 405 | `request` | `request.method_not_allowed` | No |
| The resource state does not allow the operation. | 409 | `conflict` | `conflict.invalid_state` | No |
| A unique value already exists. | 409 | `conflict` | `conflict.duplicate` | No |
| The resource was permanently deleted. | 410 | `not_found` | `not_found.gone` | No |
| The `If-Match` version is not current. | 412 | `conflict` | `conflict.version_mismatch` | No |
| The request has no `If-Match` header, but the endpoint requires it. | 428 | `request` | `request.precondition_required` | No |
| The media type is not supported. | 415 | `request` | `request.unsupported_media_type` | No |
| The caller sent too many requests. | 429 | `rate_limit` | `rate_limit.exceeded` | Yes |
| An internal invariant failed or an unknown error occurred. | 500 | `internal` | `internal.error` | Maybe |
| An upstream service sent a bad response. | 502 | `dependency` | `dependency.bad_response` | Yes |
| A database or dependency is not available. | 503 | `dependency` | `dependency.unavailable` | Yes |
| The service is in maintenance. | 503 | `internal` | `internal.maintenance` | Yes |
| An upstream service did not respond in time. | 504 | `dependency` | `dependency.timeout` | Yes |

### 8.1 Rules

1. Send `WWW-Authenticate` with each 401 response.
2. Send `Retry-After` with each 429 and 503 response. Set `retry_after_s` to the same value.
3. To hide a resource from a caller without permission, send 404, not 403.
4. For `conflict.invalid_state`, put the current state and the permitted states in `args`. Example: `{"state": "shipped", "allowed": ["pending", "paid"]}`.
5. Do not show internal component names to external callers. Write the specific cause in the logs with the request ID.
6. A caller with a debug scope can receive internal detail in `args.debug`.

## 9. HTTP method patterns

Each HTTP method has one success pattern. Use the status, headers and `data` value in this table.

| Method and use | Success status | Required headers | `data` | Envelope `kind` |
| --- | --- | --- | --- | --- |
| GET one resource | 200 | `ETag` | The resource | `<kind>` |
| GET one resource, not changed | 304 | `ETag` | No body | — |
| GET list | 200 | `Link` | Array of resources | `list<kind>` |
| POST create | 201 | `Location`, `ETag` | The new resource | `<kind>` |
| POST create, async | 202 | `Location` | The operation resource | `operation` |
| POST action | 200 or 202 | — | The changed resource or the operation | `<kind>` or `operation` |
| PUT replace | 200 | `ETag` | The resource | `<kind>` |
| PUT create at a known ID | 201 | `Location`, `ETag` | The resource | `<kind>` |
| PATCH | 200 | `ETag` | The resource | `<kind>` |
| DELETE | 200 | — | `null` | `empty` |
| HEAD | Same as GET | Same as GET | No body | — |
| OPTIONS | 204 | `Allow` | No body | — |

### 9.1 GET

- For a list with no results, send 200 and `data: []`. Do not send 404.
- If the request has `If-None-Match` and the version did not change, send 304.

### 9.2 POST

- The endpoint should accept an `Idempotency-Key` request header.
- If a request has an `Idempotency-Key` that was used before, send the stored response. Do not do the operation again.
- Write state transitions as actions on the resource. Example: `POST /orders/{id}:cancel`. Do not change state with a PATCH on a `status` field.
- For a long operation, send 202. The `Location` header must point to `/operations/{id}`. The operation resource has its own `outcome` field.

### 9.3 PUT and PATCH

- PUT replaces the full resource. PATCH changes only the fields in the request body.
- PATCH must accept `application/merge-patch+json` (RFC 7396).
- Write endpoints must accept the `If-Match` header with the resource `ETag`.
- If `If-Match` is not current, send 412.
- If the endpoint requires `If-Match` and the request does not have it, send 428.

### 9.4 DELETE

- Send 200 with the full envelope and `data: null`. This keeps `meta` in all responses.
- If a client must have no body, the client can send `Prefer: return=minimal`. Then send 204.
- If the resource does not exist, send 404. A repeated DELETE does not change state, so it is still idempotent.
- For a soft delete, `data` can contain the tombstone resource.

## 10. Batch and partial results

A batch response must contain one result item for each request item, in the same order.

### 10.1 Batch item fields

| Field | Type | Value |
| --- | --- | --- |
| `index` | integer | The position of the item in the request. The first item is 0. |
| `outcome` | string | `success` or `failure` for this item. |
| `status` | integer | The HTTP status that a single request for this item would get. |
| `data` | object or null | The resource, or `null` on failure. |
| `issues` | array of Problem | The problems for this item. `[]` on success. |

### 10.2 Envelope outcome for a batch

| Item results | Envelope `outcome` | Envelope status |
| --- | --- | --- |
| All items succeeded | `success` | 200 |
| Some items failed | `partial` | 200 |
| All items failed | `failure` | The shared status, or 422 if statuses are different |

### 10.3 Rules

1. For a `partial` batch, add one top-level problem with the code `batch.partial_failure`. Put the counts in `args`: `{"failed": 1, "total": 2}`.
2. If the batch is atomic, do not send `partial`. Roll back all items and send `failure`.
3. For a list that reads from more than one source, send `partial` if one source failed. Add one problem for each failed source. Do not show internal source names to external callers.

## 11. Pagination and cursors

All list endpoints must use cursor pagination. Do not use offset pagination on large or changing data sets.

### 11.1 Pagination fields

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `limit` | integer | Yes | The maximum number of items in this page. |
| `has_next` | boolean | Yes | `true` if there are more items after this page. |
| `has_prev` | boolean | Yes | `true` if there are items before this page. |
| `next` | string or null | Yes | The cursor for the next page. |
| `prev` | string or null | Yes | The cursor for the previous page. |
| `self` | string | Yes | The cursor that gets this same page again. |
| `total` | integer | No | The total item count. Send it only if it is cheap or the client sends `?include=total`. |

### 11.2 Request parameters

- `?limit=<n>`: the page size. Set a default and a maximum for each endpoint.
- `?after=<cursor>`: get the page after the cursor. Use the `next` value.
- `?before=<cursor>`: get the page before the cursor. Use the `prev` value.
- Do not send `after` and `before` in the same request. If a request has both, send 400.

### 11.3 Cursor rules

1. Cursors are opaque. Clients must not parse or build cursors.
2. A cursor must contain the sort key, the last item ID, the direction and a hash of the filter and sort parameters.
3. Sign each cursor with HMAC. If the signature is not valid, send 400 with `request.invalid_cursor`.
4. If the filter or sort parameters do not match the cursor hash, send 400 with `request.cursor_mismatch`. To change the filter or sort and keep one item in focus, use an anchor request. See 11.5.
5. Add a version prefix to the cursor. Example: `c1.`. This lets you change the cursor format later.
6. A cursor must stay valid when the response comes from cache.

### 11.4 Link header

Also send the cursors in the `Link` header (RFC 8288):

```
Link: <https://api.example.com/users?after=c1.eyJ...&limit=50>; rel="next",
      <https://api.example.com/users?before=c1.eyJ...&limit=50>; rel="prev"
```

### 11.5 Anchor requests

Use an anchor request when the client changes the filter or sort order and must keep one item in focus. An anchor request is not a standard list request. It returns a new page around the anchor item, with new cursors.

Example: the client shows 1980s cars sorted by price, with the Datsun 280ZX in focus. The client removes Datsun from the filter. The anchor request keeps the 280ZX on the page, or moves the focus to its nearest neighbor.

**Request parameters**

- `?anchor=<id>`: the ID of the item to keep in focus.
- `?anchor_mode=<mode>`: what to do if the anchor does not match the new filter. See the table below. Default: `neighbor`.
- `?anchor_side=<side>`: the neighbor to use if the anchor is not shown. `prev` or `next`. Default: `prev`.
- `?anchor_at=<position>`: the position of the focus item in the page. `start`, `center` or `end`. Default: `center`.
- Send the new filter, sort and `limit` parameters as usual. Do not send `after` or `before` with `anchor`.

| `anchor_mode` | Anchor matches the filter | Anchor does not match the filter |
| --- | --- | --- |
| `include` | Return the page around the anchor. | Add the anchor to the result with an OR clause. Return the page around it. Set `pinned` to `true`. |
| `neighbor` | Return the page around the anchor. | Use the anchor only to find its sort position. Do not show it and do not pin it. Get the items before and after that position. Set the focus to the nearest item on `anchor_side`. This is the default mode. |
| `reject` | Return the page around the anchor. | Send 422 with `request.anchor_excluded`. |

**Procedure**

1. Get the anchor item by ID. If it does not exist or the caller cannot see it, send 404.
2. Calculate the sort key of the anchor with the new sort order.
3. Get up to `limit` items before and after that sort key with the new filter. Use keyset (seek) queries. Do not use offsets.
4. If `anchor_mode` is `include` and the anchor does not match the filter, put the anchor at its sort position.
5. Make the `prev`, `next` and `self` cursors. Each cursor must contain the new filter hash, the sort key and, in include mode only, the pinned anchor ID.
6. Send the page with the `page.anchor` object.

**The page.anchor object**

| Field | Type | Value |
| --- | --- | --- |
| `id` | string | The requested anchor ID. |
| `focus_id` | string | The ID of the item in focus. This is the anchor ID or the neighbor ID. |
| `matches_filter` | boolean | `true` if the anchor matches the new filter. |
| `pinned` | boolean | `true` if the anchor was added with an OR clause. |
| `index` | integer | The position of the focus item in `data`. The first item is 0. |

**Rules**

- The sort key of the anchor is sufficient to find its neighbors. The anchor does not have to be in the filtered set.
- In include mode, cursors from an anchor response keep the pin. In neighbor mode, cursors do not contain the anchor. When the client pages forward or back, the pinned anchor stays at its sort position.
- If the client adds back a filter value that includes the anchor, `matches_filter` becomes `true` and `pinned` becomes `false`. The anchor goes back to its usual position.
- A wider or narrower filter can move the anchor many pages from its old position. This is correct. The response always opens on the focus item.
- In `page.anchor`, do not show items that the caller cannot see.

## 12. Request identity and tracing

Each request must have one request ID. All services must write this ID in all log lines for the request. The caller can supply the request ID in a header or a query parameter. If the caller does not supply it, the edge generates it when it receives the request, before any other processing.

### 12.1 Headers

| Header | Direction | Value |
| --- | --- | --- |
| `X-Request-Id` | Request and response | A short UUID. Example: `7Xq9mPz2KcB4`. |
| `X-Request-Reason` | Request | Free text that tells why the caller made the request. Example: `nightly-sync`. |
| `X-Request-Device` | Request | Optional. A device fingerprint or identifier from the caller. |
| `X-Request-Session` | Request | Optional. A session ID that links more than one request. |
| `traceparent` | Request and response | W3C Trace Context. OpenTelemetry uses it to join spans.[^1] |

### 12.2 Procedure at the system edge

1. Read `X-Request-Id` from the request.
2. If the caller is trusted and the value matches the short UUID format, keep the value.
3. If the caller is not trusted, keep the value as `parent_id`. Generate a new request ID.[^2]
4. If there is no value, generate a new request ID.
5. Read or create `traceparent`.
6. Send the request ID and `traceparent` to each downstream service.
7. Send the request ID in the `X-Request-Id` response header.

### 12.3 meta.request fields

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `id` | string | Yes | The request ID. |
| `parent_id` | string | No | The untrusted caller-supplied ID. |
| `trace_id` | string | No | The trace ID from `traceparent`. |
| `reason` | string | No | The sanitized `X-Request-Reason` value. |
| `device_id` | string | No | The sanitized `X-Request-Device` value. |
| `session_id` | string | No | The sanitized `X-Request-Session` value. |
| `received_at` | string | Yes | The time the edge received the request. |
| `duration_ms` | integer | Yes | The server processing time. |

### 12.4 Rules

- The `X-Request-Id` header is the authority for the current request. If an HTTP cache stores the body, the body `id` is the ID of the first request.
- Sanitize `X-Request-Reason` before you write it to logs or the response. Limit it to 128 characters.
- Do not use the request ID for authorization or security decisions.
- Do not use `X-Request-Device` or `X-Request-Session` for authorization or security decisions. Validate their format and limit them to 128 characters.

## 13. Cache metadata

The `meta.cache` field describes the application cache layer only. HTTP caches (CDN and proxies) must use the `Cache-Status` header (RFC 9211).

> **CAUTION:** If an HTTP cache stores a response body, the `meta.cache` and `meta.request` values in that body do not change. They show the state at the time of the first request. Always use the response headers for the current request.

### 13.1 meta.cache fields

| Field | Type | Required | Value |
| --- | --- | --- | --- |
| `status` | string | Yes | `hit`, `miss`, `partial`, `stale`, `revalidated` or `bypass`. `partial` is for lists only. See 13.3. |
| `layer` | string | Yes | The cache layer that sent the data. Example: `redis`, `ets`. |
| `stored_at` | string | Yes | The time the entry was written. |
| `expires_at` | string or null | Yes | The time the entry expires. `null` if only vtag invalidation applies. |
| `ttl_s` | integer or null | Yes | The time to live in seconds. `null` if no TTL applies. |
| `age_s` | integer | Yes | The entry age in seconds. |
| `invalidation` | array of string | Yes | The invalidation methods: `ttl`, `vtag`, `manual`, `write_through`. |
| `origin_request_id` | string | Yes | The request ID of the request that populated the entry. |
| `vtags` | array of string | No | The versioned tags. Example: `["user:42@v17", "org:7@v3"]`. |

### 13.2 Versioned tags (vtags)

- Write each tag as `<entity>:<id>@v<version>`.
- Send `vtags` only if the client sends `?include=cache.``vtags`.
- Send `vtags` only to callers with a debug or internal scope. Vtags show the internal data model.
- For a CDN, send the tags without versions in the `Surrogate-Key` or `Cache-Tag` header. This lets the CDN purge by tag.

### 13.3 Lists

- For a list, send one aggregate `meta.cache` object. Do not send cache data for each item.
- Set `expires_at` to the earliest expiry of all entries.
- Set `age_s` to the age of the oldest entry.
- Set `vtags` to the union of the vtags of all entries.
- If some entries were hits and some were misses, set `status` to `partial`.
- A client can request cache data for each item. It sends `?include=cache.items` or the `X-Cache-Diagnostic: items` request header.
- For this request, put a `_cache` object in each item of `data`. It has the same fields as `meta.cache`. Its `status` must not be `partial`.
- Keep the aggregate `meta.cache` object also. Do not send a separate list of cache data.
- For a request on one resource, send the cache data in `meta.cache` only. Do not add `_cache` to the resource. The envelope already describes one entry.

### 13.4 Request control

- A client can send `Cache-Control: no-cache` to get a fresh response. The server can ignore it for callers without permission.
- If the server did not use a cache, set `meta.cache.status` to `bypass`.

## 14. Other headers and conventions

| Header | When to send | Value |
| --- | --- | --- |
| `Content-Type` | All responses with a body | `application/json`. |
| `Content-Language` | All responses with messages | The locale of `title` and `message`. |
| `ETag` | Responses with one resource | The resource `version`, in quotes. |
| `Deprecation` | Deprecated endpoints or fields | The deprecation date. Also add a problem to `issues` with severity `deprecation`. |
| `Sunset` | Deprecated endpoints | The date the endpoint will stop. |
| `RateLimit-Policy`, `RateLimit` | All rate-limited endpoints | The limit and the remaining quota (IETF draft format). |
| `Retry-After` | 429 and 503 responses | Seconds before retry. |
| `Vary` | Responses that change with request headers | Example: `Accept-Language, Authorization`. |

### 14.1 Versioning

- Use a date-based API version. Example: `2026-12-01`.
- The client sends the version in the `Api-Version` request header.
- If there is no version header, use the version pinned to the API key.
- Send the version used in `meta.api_version`.

### 14.2 Field selection and expansion

- `?fields=id,name` returns only the listed fields. `kind`, `id` and `version` are always included.
- `?include=<a>,<b>` adds optional data. Examples: `total`, `cache.``items`, `cache.``vtags`, a related resource.

### 14.3 Content type for errors

Failure responses use `application/json` with the envelope. The envelope `issues` items are RFC 9457 Problem objects. Tools that require `application/problem+json`[^3] can read the first item of `issues`.

Send `application/problem+json` only when the client asks for it:

1. If the `Accept` request header contains `application/problem+json` and does not contain `application/json`, send a failure response as one Problem object. Do not send the envelope.
2. Send the first item of `issues` with severity `error`.
3. Add `detail` with the same value as `message`. RFC 9457 tools read `detail`.
4. Add `request_id` with the request ID. There is no `meta` in this response.
5. Always send success and partial responses as `application/json` with the envelope.
6. Add `Accept` to the `Vary` header.

Example: the failure in 16.2, with `Accept: application/problem+json`.

```
HTTP/1.1 422 Unprocessable Content
Content-Type: application/problem+json
Content-Language: en
X-Request-Id: 9Tr3kLm1QaZx
Vary: Accept, Accept-Language, Authorization
```

```json
{
  "type": "validation.too_long",
  "code": "validation.too_long",
  "category": "validation",
  "severity": "error",
  "status": 422,
  "title": "Invalid input",
  "detail": "name must be at most 64 characters",
  "message": "name must be at most 64 characters",
  "args": { "field": "name", "max": 64 },
  "pointer": "/name",
  "retryable": false,
  "request_id": "9Tr3kLm1QaZx"
}
```

## 15. Type definitions

These TypeScript types are the reference definition of the format. Other languages must produce the same JSON.

```typescript
// The result of the request. See section 6.
type Outcome = "success" | "partial" | "failure";

// The first segment of a problem code. It maps to an HTTP status range. See section 8.
type ErrorCategory =
  | "request" | "validation" | "auth" | "permission" | "not_found"
  | "conflict" | "rate_limit" | "dependency" | "internal" | "batch";

// The top-level object of every JSON response body. D is the type of data.
interface Envelope<D> {
  outcome: Outcome;
  status: number;
  kind: string;
  data: D | null;
  pagination: Page | null;
  issues: Problem[];
  meta: Meta;
}

// One: a response for one resource. Example: GET, POST, PUT or PATCH on /users/{id}.
// Many: a response for a list request. data is an array of resources.
// Batch: a response for one request that operates on more than one resource.
//   Example: POST /users:batchCreate with 2 users. data has one BatchItem for each
//   request item, in the same order. Each item has its own outcome. See section 10.
type One<T extends Resource>   = Envelope<T>;
type Many<T extends Resource>  = Envelope<T[]>;
type Batch<T extends Resource> = Envelope<BatchItem<T>[]>;

// One domain object, for example a user or a car. See section 5.
interface Resource {
  kind: string;
  ref: string;
  version: string;
  _cache?: CacheMeta;   // only with ?include=cache.items, list items only
}

// The result for one item of a batch request. index is its position in the request.
interface BatchItem<T> {
  index: number;
  outcome: "success" | "failure";
  status: number;
  data: T | null;
  issues: Problem[];
}

// One error or warning. It extends RFC 9457 with i18n fields. See section 7.
interface Problem {
  type: string;
  code: string;
  category: ErrorCategory;
  severity: "error" | "warning" | "notice" | "deprecation" | "trace";
  status: number;
  title: string;
  message: string;
  template?: string;
  args: Record<string, Arg>;
  pointer?: string;
  parameter?: string;
  retryable: boolean;
  retry_after_s?: number;
  index?: number;
}

// One template arg value. The client formats typed values for its locale. See 7.4.
// A resource reference in the format ref.{kind}.{key}. See 5.1.
type RefString = `ref.${string}`;

type Arg =
  | RefString | string | number | boolean | null
  | { t: "datetime" | "date" | "money" | "plural" | "ref" | "redacted"; v: unknown };

// Cursor pagination data for list responses. See section 11.
interface Page {
  limit: number;
  has_next: boolean;
  has_prev: boolean;
  next: string | null;
  prev: string | null;
  self: string;
  total?: number;
}

// Request, cache and version data. It is in all responses with a body.
interface Meta {
  request: RequestMeta;
  cache: CacheMeta | null;
  api_version: string;
  locale: string;
}

// Request identity for log collation and tracing. See section 12.
interface RequestMeta {
  id: string;
  parent_id?: string;
  trace_id?: string;
  reason?: string;
  device_id?: string;
  session_id?: string;
  received_at: string;
  duration_ms: number;
}

// Application cache data. For a list, it is one aggregate for all entries. See section 13.
interface CacheMeta {
  status: "hit" | "miss" | "partial" | "stale" | "revalidated" | "bypass";
  layer: string;
  stored_at: string;
  expires_at: string | null;
  ttl_s: number | null;
  age_s: number;
  invalidation: ("ttl" | "vtag" | "manual" | "write_through")[];
  origin_request_id: string;
  vtags?: string[];
}
```

## 16. Examples

### 16.1 List, success, from cache

`GET /users?limit=50` returns 200.

Response headers:

```
HTTP/1.1 200 OK
Content-Type: application/json
Content-Language: en
X-Request-Id: 7Xq9mPz2KcB4
traceparent: 00-<trace-id>-<span-id>-01
Link: <https://api.example.com/users?after=c1.eyJrIjoi...&limit=50>; rel="next"
Vary: Accept-Language, Authorization
```

Response body:

```json
{
  "outcome": "success",
  "status": 200,
  "kind": "list<user>",
  "data": [
    { "kind": "user", "ref": "ref.user.u_8Hk2p", "version": "17", "name": "Ada" }
  ],
  "pagination": {
    "limit": 50, "has_next": true, "has_prev": false,
    "next": "c1.eyJrIjoi...", "prev": null, "self": "c1.eyJzIjoi..."
  },
  "issues": [],
  "meta": {
    "request": { "id": "7Xq9mPz2KcB4", "received_at": "2026-12-16T07:37:00Z", "duration_ms": 12 },
    "cache": {
      "status": "hit", "layer": "redis",
      "stored_at": "2026-12-16T07:30:02Z", "expires_at": null, "ttl_s": null, "age_s": 418,
      "invalidation": ["vtag"], "origin_request_id": "4bLm8QwTz9Rd"
    },
    "api_version": "2026-12-01",
    "locale": "en"
  }
}
```

### 16.2 Validation failure

`PATCH /users/u_8Hk2p` returns 422.

Response headers:

```
HTTP/1.1 422 Unprocessable Content
Content-Type: application/json
Content-Language: en
X-Request-Id: 9Tr3kLm1QaZx
traceparent: 00-<trace-id>-<span-id>-01
Vary: Accept-Language, Authorization
```

Response body:

```json
{
  "outcome": "failure",
  "status": 422,
  "kind": "error",
  "data": null,
  "pagination": null,
  "issues": [
    {
      "type": "validation.too_long",
      "code": "validation.too_long",
      "category": "validation",
      "severity": "error",
      "status": 422,
      "title": "Invalid input",
      "message": "name must be at most 64 characters",
      "template": "{field} must be at most {max, number} characters",
      "args": { "field": "name", "max": 64 },
      "pointer": "/name",
      "retryable": false
    }
  ],
  "meta": {
    "request": { "id": "9Tr3kLm1QaZx", "received_at": "2026-12-16T07:38:10Z", "duration_ms": 4 },
    "cache": null,
    "api_version": "2026-12-01",
    "locale": "en"
  }
}
```

### 16.3 Dependency not available

`GET /users/u_8Hk2p` returns 503 with `Retry-After: 30`.

Response headers:

```
HTTP/1.1 503 Service Unavailable
Content-Type: application/json
Content-Language: en
Retry-After: 30
X-Request-Id: <request-id>
traceparent: 00-<trace-id>-<span-id>-01
Vary: Accept-Language, Authorization
```

Response body:

```json
{
  "outcome": "failure",
  "status": 503,
  "kind": "error",
  "data": null,
  "pagination": null,
  "issues": [
    {
      "type": "dependency.unavailable",
      "code": "dependency.unavailable",
      "category": "dependency",
      "severity": "error",
      "status": 503,
      "title": "Service temporarily unavailable",
      "message": "The service is temporarily unavailable. Try again in 30 seconds.",
      "template": "The service is temporarily unavailable. Try again in {seconds, plural, one {# second} other {# seconds}}.",
      "args": { "seconds": 30 },
      "retryable": true,
      "retry_after_s": 30
    }
  ],
  "meta": { "...": "..." }
}
```

### 16.4 Batch, partial

`POST /users:batchCreate` returns 200.

Response headers:

```
HTTP/1.1 200 OK
Content-Type: application/json
Content-Language: en
X-Request-Id: <request-id>
traceparent: 00-<trace-id>-<span-id>-01
Vary: Accept-Language, Authorization
```

Response body:

```json
{
  "outcome": "partial",
  "status": 200,
  "kind": "batch<user>",
  "data": [
    {
      "index": 0, "outcome": "success", "status": 201,
      "data": { "kind": "user", "id": "u_1aB2c", "version": "1" },
      "issues": []
    },
    {
      "index": 1, "outcome": "failure", "status": 409,
      "data": null,
      "issues": [
        {
          "type": "conflict.duplicate",
          "code": "conflict.duplicate", "category": "conflict", "severity": "error", "status": 409,
          "title": "Already exists",
          "message": "A user with this email already exists",
          "args": { "field": "email" }, "pointer": "/1/email",
          "retryable": false, "index": 1
        }
      ]
    }
  ],
  "pagination": null,
  "issues": [
    {
      "type": "batch.partial_failure",
      "code": "batch.partial_failure", "category": "batch", "severity": "error", "status": 200,
      "title": "Some items failed",
      "message": "1 of 2 items failed",
      "template": "{failed, number} of {total, number} items failed",
      "args": { "failed": 1, "total": 2 },
      "retryable": false
    }
  ],
  "meta": { "...": "..." }
}
```

### 16.5 Invalid state

`POST /orders/o_77Xk:cancel` returns 409.

```json
{
  "code": "conflict.invalid_state",
  "category": "conflict",
  "severity": "error",
  "status": 409,
  "title": "Operation not allowed",
  "message": "You cannot cancel an order with the status shipped",
  "template": "You cannot {action} an order with the status {state}",
  "args": { "action": "cancel", "state": "shipped", "allowed": ["pending", "paid"] },
  "retryable": false
}
```

This example shows only the Problem object. The envelope is the same as in 16.2.

## Appendix A. Request behavior toggles

A client can change some server behavior with request headers. This appendix lists all toggles in one place. The sections in the table give the full rules.

| Toggle | Request header | Query parameter | Who can use it | Section |
| --- | --- | --- | --- | --- |
| Bypass the application cache | `Cache-Control: no-cache` | — | All callers. The server can ignore it for callers without permission. | 13.4 |
| Cache data for each list item | `X-Cache-Diagnostic: items` | `?include=cache.items` | All callers | 13.3 |
| Cache vtags | — | `?include=cache.vtags` | Callers with a debug or internal scope | 13.2 |
| Failure as one Problem object | `Accept: application/problem+json`, without `application/json` | — | All callers | 14.3 |
| No body for DELETE | `Prefer: return=minimal` | — | All callers | 9.4 |
| Full request trace | `traceparent` with the sampled flag set (`-01`) | — | Trusted callers with a debug scope | A.2 |

### A.1 Rules

1. A toggle must not change the `outcome` or the HTTP status of a response.
2. If a caller does not have permission for a toggle, ignore the toggle. Do not send a failure.
3. If a toggle header changes the response body, add the header to `Vary`.

### A.2 Full request trace

Usually the tracing system records a random sample of spans. A full request trace records all spans of one request, in one root span.

1. The caller sets the sampled flag in the `traceparent` request header.
2. Accept the flag only from trusted callers with a debug scope. For other callers, use the usual sampling decision.
3. If you accept the flag, start one root span at the edge for the full request.
4. Send the sampled flag to each downstream service in `traceparent`. Each service must record all its spans for the request.
5. Send `traceparent` in the response with the same trace ID. Set `meta.request.trace_id` to that trace ID.

[^1]: The `traceparent` header is defined in the W3C Trace Context Recommendation, section 3.2: [W3C Trace Context](https://www.w3.org/TR/trace-context/). The OpenTelemetry default propagator uses these headers: [OpenTelemetry context propagation](https://opentelemetry.io/docs/concepts/context-propagation/).

[^2]: Security reason: an untrusted caller controls the value of its request ID. If the server uses that value as its own request ID, an attacker can reuse the ID of another request. Then the attacker's actions are mixed with that request in the logs and the audit trail. An attacker can also put newlines, control characters or very long strings in the ID to forge or break log lines. If idempotency or cache lookups use the request ID, an attacker can also collide with them. The server generates a new request ID, so each ID is unique and trusted. The caller value is kept in `parent_id` only for correlation. Validate its format before you write it to logs.

[^3]: `application/problem+json` is the media type for a Problem Details object. RFC 9457 defines it. A problem details object is a JSON object with five standard members: `type`, `status`, `title`, `detail` and `instance` (section 3.1). APIs can add their own members, as this specification does. The media type registration is in section 6. See [RFC 9457: Problem Details for HTTP APIs](https://www.rfc-editor.org/rfc/rfc9457.html).
