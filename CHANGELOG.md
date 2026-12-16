# Changelog

## typescript

## 0.2.0 — 2026-12-17
- Ergonomics from the demo build: `empty()`, `notModifiedResponse()` + `etagMatches()`, `metaFromIdentity()` (+ exported `MetaOptions`; identity now stamps `receivedAt`), `EnvelopeInit.allow` for 405; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500). `Resource` drops its index signature — use `interface X extends Resource` (59 tests).

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, error-code catalog (generated) and validators; request-identity + net/http-style `respond()`/`parseEnvelope` server adapter; fixture-driven test suite (48 tests).

## go

## 0.2.0 — 2026-12-17 (tag `go/v0.2.0`)
- Ergonomics from the demo build: `Empty`, `WriteNotModified` + `ETagMatches`, `MetaFromRequest`/`WithLocale`, `WithAllow`; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500). Still stdlib-only. v0.1.0 consumers: pass `WithStatus(500)` if you relied on the old failure default.

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, generated error-code catalog and validators; net/http adapter — envelope writer, request-identity middleware, problem+json negotiation; fixture-driven test suite (42 tests).

## elixir

## 0.2.0 — 2026-12-17
- Ergonomics from the demo build: `:status` on `Build.one`/`success`, `Build.empty/1`, `Build.meta/2` (Request plug now records receive time), `Render.not_modified/2` + `NoizuApiCore.ETag.matches?/2`, render `:allow`; batch kind = sorted union of items with data (`batch<car,user>`, else `batch<any>`), list/batch accept a bare kind and wrap it, failure status defaults to the first error issue's status (was 500) (58 tests).

## 0.1.0 — 2026-12-16
- Initial implementation: envelope structs, builders, generated error-code catalog and validators; `NoizuApiCore.Plug` adapter — request identity + envelope render + problem+json negotiation; fixture-driven test suite (43 tests).

## demos

- 2026-12-16 — `demo/` added: TypeScript (4101), Go (4102) and Elixir (4103) servers consuming the libs by local path and serving one shared `user` API (`demo/README.md`); `demo/smoke.sh` contract test (93 checks) passes on all three run concurrently.
- 2026-12-17 — demos rewritten onto the 0.2.0 helpers (952 → 817 lines); CI `demos` job builds all three and runs `smoke.sh` against each.
