# Changelog

## typescript

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, error-code catalog (generated) and validators; request-identity + net/http-style `respond()`/`parseEnvelope` server adapter; fixture-driven test suite (48 tests).

## go

## 0.1.0 — 2026-12-16
- Initial implementation: envelope types, builders, generated error-code catalog and validators; net/http adapter — envelope writer, request-identity middleware, problem+json negotiation; fixture-driven test suite (42 tests).

## elixir

## 0.1.0 — 2026-12-16
- Initial implementation: envelope structs, builders, generated error-code catalog and validators; `NoizuApiCore.Plug` adapter — request identity + envelope render + problem+json negotiation; fixture-driven test suite (43 tests).

## demos

- 2026-12-16 — `demo/` added: TypeScript (4101), Go (4102) and Elixir (4103) servers consuming the libs by local path and serving one shared `user` API (`demo/README.md`); `demo/smoke.sh` contract test (93 checks) passes on all three run concurrently.
