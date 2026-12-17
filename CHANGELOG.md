# Changelog

## typescript

## 0.4.0 — 2026-12-18
- Published: `@noizu/api-core@0.4.0` to npm on 2026-12-18.
- Fragment-aware caching (docs/contract-0.4.md): `createCacheScope` with `fetch`/`invalidate`/`revalidate`/`entries`/`disable`; `CacheStore`/`Invalidator`/`Purger`/`Versioned`/`Codec`/`CachePolicy`; `MemoryStore`; pure-TS MD5 for the revalidate ETag (main entry stays free of `node:` imports); render options `cacheScope`/`cacheMeta`/`noCacheMeta`/`noSurrogateKeys`, where explicit options apply without a scope; `/node` `runWithCacheScope`/`fetchFragment`/`invalidateTags` (199 tests) (#15, #16, epic.cache-0.4).

## Unreleased
- vtag versions may be decimal (Fragmented Keys float versions): `parseVtag` accepts `[0-9]+(\.[0-9]+)?` after the last `@v` (no sign/exponent/leading or trailing dot); new `versionText` is the exact text, `version` stays the integer for integer versions and is `Number(text)` for decimals; `formatVtag` also accepts a grammar-valid version string (rendered verbatim, else TypeError). `surrogateKeys` strips decimal versions too. Shared vectors extended.


## 0.3.0 — 2026-12-17
- Signed cursor codec (`createCursorCodec`, Web Crypto, async; `filterHash`, `parsePageParams`, `linkHeader`), `ApiError`/`problemFromError`/`failureFromError`/`registerError`/`fieldIssue`, cache metadata (`aggregateCache`, `itemCache`, `withItemCache`, `cacheDiagnostics`, vtags, Surrogate-Key/Cache-Tag), `addObserver`, `propagationHeaders`, new `@noizu/api-core/node` entry (`runWithIdentity`, `currentIdentity`, `propagatingFetch`); linear-time email PII heuristic (CodeQL); dev deps on vitest 4.1.12 (npm audit 0) (134 tests) (#9, #10).

## 0.2.0 — 2026-12-17
- Ergonomics from the demo build: `empty()`, `notModifiedResponse()` + `etagMatches()`, `metaFromIdentity()` (+ exported `MetaOptions`; identity now stamps `receivedAt`), `EnvelopeInit.allow` for 405; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500). `Resource` drops its index signature — use `interface X extends Resource` (59 tests).

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, error-code catalog (generated) and validators; request-identity + net/http-style `respond()`/`parseEnvelope` server adapter; fixture-driven test suite (48 tests).

## go

## go/fragkeys 0.2.0 — 2026-12-18 (tag `go/fragkeys/v0.2.0`)
- Adapter moved to FK/2 (fragmented-keys-go v0.2.0, `fk2`/`fk2redis`). **Breaking:** `fkstore.New` takes `fk2.Handler`. `Invalidate` is an atomic increment; the sidecar follows spec §16; a hit costs 2 round trips (was 2+N); tag order comes from FK/2. New `Config` and `IncrementTTL` options. The epoch tag is left out of entry vtags and Surrogate-Key but still feeds `Versions`, so the ETag changes on an epoch bump. No `replace`; requires core v0.4.0.

## 0.4.0 — 2026-12-18 (tag `go/v0.4.0`)
- Fragment-aware caching: `Fetch[T]`/`Invalidate`/`Revalidate` over pluggable `Store`/`Invalidator`/`Purger`/`Codec`/`Policy`/`Versioned`, a per-request `CacheScope` plus `CacheMiddleware`, `WithoutCache`, `MemoryStore`, and automatic `meta.cache`/`Surrogate-Key`/`Vary` on render with the `WithCacheMeta`/`WithoutCacheMeta`/`WithoutSurrogateKeys` overrides. The lookup type is `CacheLookup` (0.3 already exports `func Lookup`). Still stdlib-only (#17).

## go/fragkeys 0.1.0 — 2026-12-18 (tag `go/fragkeys/v0.1.0`)
- New optional nested module `github.com/noizu-labs/api-core/go/fragkeys` (package `fkstore`): a Fragmented Keys (fragmented-keys-go v0.1.0, FK/1) `Store`/`Invalidator`/`Versioned` adapter with a `<key>:meta` sidecar and the `ReadOnly`/`NoSidecar`/`Now`/`Prefix` options. Tags are sorted canonically by the adapter until FK/2 does it. The core module does not depend on it.

## Unreleased
- vtag versions may be decimal (Fragmented Keys float versions): `ParseVtag` accepts `[0-9]+(\.[0-9]+)?` after the last `@v` (no sign/exponent/leading or trailing dot); new `Vtag.VersionText` is the exact text, `Version` stays the integer for integer versions and is 0 for decimals; new `FormatVtagText(entity, id, versionText)` renders a grammar-valid version verbatim (`FormatVtag` unchanged). `SurrogateKeys` strips decimal versions too. Shared vectors extended.


## 0.3.1 — 2026-12-17 (tag `go/v0.3.1`)
- swag (swaggo) struct tags on the envelope, problem, meta, page, batch and resource types: inline enums for outcome/severity/category/cache status/invalidation, `x-nullable` on `data`/`pagination`/`meta.cache`/`expires_at`/`ttl_s`/`next`/`prev`, `swaggertype:"object"` for problem `args`, examples throughout. No import of swag; verified with `swag init --parseDependency --parseVendor` (v1.16.4) on a vendored consumer using `Typed[User]` / `Typed[[]User]`. README section added.

## 0.3.0 — 2026-12-17 (tag `go/v0.3.0`)
- Cursor codec (`NewCursorCodec`, `FilterHash`, `ParsePageParams`, `LinkHeader`/`WithLinkHeader`), generics `Typed[T]`/`Decode[T]`/`DecodeResponse[T]`, `NewTransport` (forwards X-Request-Id + child traceparent), `LogAttrs`, `Error`/`ProblemFromError`/`RegisterError`/`FailureFromError`/`FieldIssue`, cache metadata (`AggregateCache`, `CacheDiagnostics`, vtags, `WithSurrogateKeys`/`WithCacheTag`), `Observer` + `SlogObserver` via `Options.Observer`. Additive, still stdlib-only (#9, #11).

## 0.2.0 — 2026-12-17 (tag `go/v0.2.0`)
- Ergonomics from the demo build: `Empty`, `WriteNotModified` + `ETagMatches`, `MetaFromRequest`/`WithLocale`, `WithAllow`; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500). Still stdlib-only. v0.1.0 consumers: pass `WithStatus(500)` if you relied on the old failure default.

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, generated error-code catalog and validators; net/http adapter — envelope writer, request-identity middleware, problem+json negotiation; fixture-driven test suite (42 tests).

## elixir

## 0.4.0 — 2026-12-18
- Published: `noizu_api_core` 0.4.0 to Hex (package only, no docs) on 2026-12-18.
- Fragment-aware caching: `NoizuApiCore.Cache.fetch/invalidate/revalidate`; `Cache.Config`/`Scope`/`Tag`/`Fragment`/`Lookup`; the `Store`/`Invalidator`/`Purger`/`Codec`/`Policy`/`Versioned` behaviours; `Cache.MemoryStore`; `Plug.Cache`; and the `Plug.Render` options `cache_meta:`/`no_cache_meta:`/`no_surrogate_keys:`. No new deps (143 tests) (#19).

## Unreleased
- vtag versions may be decimal (Fragmented Keys float versions): `parse_vtag` accepts `[0-9]+(\.[0-9]+)?` after the last `@v` (no sign/exponent/leading or trailing dot); new `version_text` is the exact text, `version` stays the integer for integer versions and is a float for decimals; `format_vtag` also accepts a grammar-valid version string (rendered verbatim, else ArgumentError). `surrogate_keys` strips decimal versions too. Shared vectors extended.


## 0.3.0 — 2026-12-17
- `Cursor` codec + `filter_hash`, `Page.parse_params/2` + `link_header/2`, `Context` (process identity + Logger metadata), `Client.propagation_headers`/`attach` (Req, optional)/`decode`, `Error`, `Changeset.to_issues`/`failure` (Ecto, optional), `Controller.render_envelope` + `FallbackController`, `Cache` helpers (aggregate, item cache, diagnostics, vtags, Surrogate-Key/Cache-Tag), `:telemetry` request start/stop; new dep `telemetry`, optional `req`/`ecto` (95 tests) (#9, #12).

## 0.2.0 — 2026-12-17
- Ergonomics from the demo build: `:status` on `Build.one`/`success`, `Build.empty/1`, `Build.meta/2` (Request plug now records receive time), `Render.not_modified/2` + `NoizuApiCore.ETag.matches?/2`, render `:allow`; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500) (58 tests).

## 0.1.0 — 2026-12-16
- Initial implementation: envelope structs, builders, generated error-code catalog and validators; `NoizuApiCore.Plug` adapter — request identity + envelope render + problem+json negotiation; fixture-driven test suite (43 tests).

## demos

- 2026-12-16 — `demo/` added: TypeScript (4101), Go (4102) and Elixir (4103) servers consuming the libs by local path and serving one shared `user` API (`demo/README.md`); `demo/smoke.sh` contract test (93 checks) passes on all three run concurrently.
- 2026-12-17 — demos rewritten onto the 0.2.0 helpers (952 → 817 lines); CI `demos` job builds all three and runs `smoke.sh` against each.
- 2026-12-17 — demos moved onto the 0.3.0 signed cursor codec (`API_CORE_DEMO_CURSOR_KEY`) and `parsePageParams`; smoke 93/0 on all three (#10, #11, #12).
- 2026-12-18 — `demo/go` gains `GET /cached/users/{id}` (Fetch + Revalidate 304) and `POST /cached/users/{id}:touch` (Invalidate) on the Fragmented Keys adapter. It uses Redis when `DEMO_REDIS_ADDR` is set, else memory. `demo/cache-smoke.sh` (19 checks) now runs in CI.
