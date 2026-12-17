# api-core demos

Three tiny servers — TypeScript, Go, Elixir — that consume the api-core libraries
(by local path, so they always run against this checkout) and serve the **same**
`user` API. `demo/smoke.sh` is the shared contract test: every demo must pass it.

| Demo | Dir | Port | Library dep |
|---|---|---|---|
| TypeScript | `demo/typescript` | 4101 | `"@noizu/api-core": "file:../../typescript"` |
| Go | `demo/go` | 4102 | `replace github.com/noizu-labs/api-core/go => ../../go` |
| Elixir | `demo/elixir` | 4103 | `{:noizu_api_core, path: "../../elixir"}` |

```sh
demo/smoke.sh http://localhost:4101   # exit code = number of failed checks
```

## Contract (identical in all three)

In-memory store, reset on restart. Seed users (version `"1"`):

| id | name | email |
|---|---|---|
| `u_8Hk2pQ1x` | Ada | ada@example.com |
| `u_3Lm9zR2y` | Grace | grace@example.com |

**User resource** (SPEC §5.1):
`{"kind":"user","ref":"ref.user.<id>","version":"<n>","id":"<id>","name":"…","email":"…"}`
— new ids are `u_` + 8 random base62 chars; `version` starts at `"1"`.

**Every response** goes through the library: request-identity middleware/plug
(no caller is trusted — an incoming well-formed `X-Request-Id` becomes
`meta.request.parent_id`, a malformed one is dropped), `meta.api_version`
`"2026-12-01"`, `meta.locale` `"en"`, `meta.cache` `null`, and the library's
respond/render with §14.3 problem+json negotiation.

| Method + path | Success | Failures |
|---|---|---|
| `GET /users?limit=&after=` | 200 `list<user>`, cursor pagination | 400 `request.invalid_cursor` (bad `after`); 400 `request.malformed` + `parameter:"limit"` (limit not 1..100) |
| `GET /users/{id}` | 200 `user` + `ETag: "<version>"`; 304 (no body) when `If-None-Match` matches | 404 `not_found.resource` |
| `POST /users` `{name,email}` | 201 `user` + `Location: /users/{id}` + `ETag` | 400 `request.malformed` (bad JSON); 422 `validation.required` (pointer `/name`, `/email` — one issue per missing field); 422 `validation.too_long` (name > 64, args `{field:"name", max:64}`, pointer `/name`); 409 `conflict.duplicate` (email taken — args `{field:"email"}`, **never echo the email**, SPEC §7.5) |
| `DELETE /users/{id}` | 200 kind `empty`, `data: null` | 404 `not_found.resource` |
| `POST /users:batchCreate` `{items:[{name,email},…]}` | 200 `batch<user>`; per item `{index,outcome,status,data,issues}`; item success status 201; envelope `partial` + top-level `batch.partial_failure` args `{failed,total}` when some fail; `failure` when all fail (SPEC §10) | 400 `request.malformed` (bad JSON / no `items` array) |
| `GET /simulate/unavailable` | — | 503 `dependency.unavailable`, `retry_after_s: 30`, `Retry-After: 30` |
| any other path | — | 404 `not_found.resource` |
| known path, wrong method | — | 405 `request.method_not_allowed` + `Allow` header |

**Cursors** (demo-grade — SPEC §11.3 wants HMAC signing; not done here):
`"c1." + base64url(JSON {"o": <offset>})`, list ordered by insertion. Anything
that doesn't decode to that shape → `request.invalid_cursor`. Default limit 20.

**Problems** are built with the library's catalog-backed constructor so
category/status/retryable/title come from `catalog/codes.json`; the demo only
supplies `message`, `args`, `pointer`/`parameter`.

## Cached endpoints (Go demo only, api-core 0.4 + Fragmented Keys)

| Endpoint | Behaviour |
| --- | --- |
| `GET /cached/users/{id}` | `apicore.Fetch` under fragment `{name: user, tags: [user:{id}], ttl: 60s}` through the `go/fragkeys` adapter. `meta.cache.status` is `miss` first and `hit` after; `Surrogate-Key: user:{id}`; `ETag` from `apicore.Revalidate`; 304 when `If-None-Match` matches. |
| `POST /cached/users/{id}:touch` | `apicore.Invalidate(user:{id})` bumps the Fragmented Keys tag version. 202 kind `empty`. The next GET is a `miss` with a new ETag. |

Storage is Fragmented Keys' in-memory handler, or Redis when `DEMO_REDIS_ADDR=host:port`.
Check it with `bash demo/cache-smoke.sh http://localhost:4102`, which also runs in CI.

