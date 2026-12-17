# api-core and Fragmented Keys

Status as of 2026-12-18: api-core 0.4.0 (`go/v0.4.0`, `go/fragkeys/v0.1.0`), and
Fragmented Keys FK-SPEC 2.0.0-draft.3 under review.

## Short answer

api-core is **fragment-aware** but does not depend on any cache library. The
core defines what it needs from a cache: `Store`, `Invalidator`, `Purger`,
`Codec`, `Policy` and the optional `Versioned`. It runs the flow (bypass, get,
compute, put, record, report) and turns what happened into `meta.cache`,
`Surrogate-Key` and `Vary` on the response. Fragmented Keys plugs in through
an **optional adapter that ships with api-core**:
- Go: nested module `github.com/noizu-labs/api-core/go/fragkeys`, package
  `fkstore`;
- Elixir and TypeScript: adapters follow once the Fragmented Keys Elixir and
  Node implementations are published.

- Contract: `docs/contract-0.4.md`; vectors: `fixtures/vectors/cache-0.4.json`.
- Fragmented Keys standard: `spec/fk-spec-2.md` in
  `noizu-labs-fragmented-keys/fragmented-keys`, with its conformance suite
  (TCK) in `spec/tck/`.

## Who owns what

| Concern | Owner |
| --- | --- |
| Get-or-compute flow, fail-open, request scope, `meta.cache` aggregation, Surrogate-Key/Vary, overrides | api-core core |
| Built-in `MemoryStore`, for tests, demos and single-process apps | api-core core |
| Composite keys, tag versions, invalidation by version bump, storage handlers | Fragmented Keys |
| Mapping api-core fragments onto Fragmented Keys keys, plus the `<key>:meta` sidecar | the adapter (`go/fragkeys`) |
| CDN purge | the app (a `Purger` it wires in) |

## Using it (Go)

```go
cache := apicore.Cache{
	Stores:      map[string]apicore.Store{"": fkstore.New(handler)},
	Invalidator: fkstore.New(handler),
}
http.Handle("/", apicore.RequestIDMiddleware(apicore.CacheMiddleware(mux, cache)))

u, err := apicore.Fetch(ctx, apicore.Fragment{Name: "user", Tags: []apicore.Tag{{"user", id}}, TTL: time.Minute},
	func() (User, error) { return db.User(ctx, id) })
// … apicore.Respond fills meta.cache and Surrogate-Key from the scope.
apicore.Invalidate(ctx, apicore.Tag{"user", id}) // on mutation
```

Working example: `demo/go`, endpoints `/cached/users/{id}` and `:touch`.
`demo/cache-smoke.sh` checks miss → hit → 304 → invalidate → miss.

## Giving up control

Explicit options always win, with or without a scope:
- `WithCacheMeta`, `WithoutCacheMeta`, `WithoutSurrogateKeys`, or explicit
  `WithSurrogateKeys`/`WithCacheTag`;
- `WithoutCache(ctx)` and `CacheScope.Disable()`;
- a `ReadOnly()` store for caches another service owns;
- a custom `Codec`, e.g. pickle bytes shared with Django;
- `Policy` for bypass and vtag visibility.

Not installing `CacheMiddleware` turns the feature off, and the 0.3 builders
still work by hand.

## Fragmented Keys profiles

- **FK/1** (today's default in every implementation):
  - float versions;
  - insertion-order tags;
  - read-then-write increments.
  The adapter (`go/fragkeys` v0.1.0 on `fragmented-keys-go` v0.1.0) sorts tags
  itself. api-core accepts decimal vtags (`go/v0.3.2`) for FK/1 versions.
- **FK/2** (FK-SPEC 2.0, opt-in):
  - **Versions:** int64, `(ms − 2026-01-01Z) × 10`, seeded with SET NX and
    bumped by an atomic incr.
  - **Tags:** canonical sorted and deduplicated; percent-encoded; `fk2:`
    marker; an implicit epoch tag.
  - **Version-key TTLs:** a 21-day default, a per-kind table, and an override
    on increment.
  - **Metadata:** the sidecar; MD5 digest.
  - **Status:** the Go and Python implementations pass the TCK (100/100 on
    Redis) and interoperate on a shared Redis (Go↔Python 16/16). They wait on
    sign-off of the spec PR.

Once FK/2 is released, `go/fragkeys` moves to it:
- canonical order comes from Fragmented Keys;
- `Invalidate` uses the atomic increment;
- the sidecar format follows spec §16.

## Not in api-core

- Cache engines, or computing composite keys. Those belong to Fragmented Keys.
- CDN purge implementations. The app wires its own `Purger`.
