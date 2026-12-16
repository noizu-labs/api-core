# api-core and Fragmented Keys

Status as of 2026-12-17 (api-core TypeScript/Elixir 0.3.0 on develop, Go `go/v0.3.1`;
fragmented-keys composite at `noizu-labs/fragmented-keys` `main` 0d714f2).

## Short answer

**No. api-core does not use the Fragmented Keys library, in Go or any other
language.** It does not compute cache keys, read or write a cache, or
invalidate anything. It only **reports** what the application's cache did,
in the `meta.cache` shape from SPEC §13.

Fragmented Keys is the layer that *does* the caching work: composite keys
and version-based invalidation. The two fit together, but nothing connects
them yet, and the Go port can't simply be imported today (see the gaps
section).

## Who does what

```mermaid
flowchart LR
  H[HTTP handler] -->|build key from tags| FK[fragmented-keys<br/>Key / KeyRing / tags]
  FK -->|version lookups, MGET| R[(Redis / memory)]
  H -->|get / set value under key| R
  H -->|one CacheEntry per fragment| AC[api-core<br/>AggregateCache / ItemCache]
  AC -->|meta.cache, _cache, Surrogate-Key| RESP[Envelope response]
```

| Concern | Owner |
| --- | --- |
| Composite cache key = MD5(`Name_Group:tTag:vVer…`) | fragmented-keys |
| Per-tag version store, `Increment` invalidation | fragmented-keys |
| Cache backends (memory, Redis, django-redis byte compat) | fragmented-keys |
| Reporting hit/miss/partial, age, expiry, TTL, invalidation methods | api-core (§13.1, §13.3) |
| `?include=cache.items` / `X-Cache-Diagnostic` / `cache.vtags` / `no-cache` bypass toggles | api-core (§13.2–13.4, App. A) |
| `Surrogate-Key` / `Cache-Tag` headers for CDN purge | api-core (§13.2) |
| Storing `stored_at` / `origin_request_id` next to a cached value | **nobody yet** (gap 4) |

## What api-core provides (all three languages)

- `CacheEntry` describes one cached fragment: `status`, `layer`, `stored_at`,
  `expires_at`, `ttl_s`, `invalidation`, `origin_request_id`, `vtags`.
- `AggregateCache(entries, {now, vtags})` turns those entries into the one
  §13.3 `meta.cache` object. Mixed hit/miss gives `partial`. It takes the
  earliest expiry, the oldest entry's age and origin request, and the union
  of vtags; vtags are shown only when asked and allowed.
- `ItemCache` / `WithItemCache` add a per-item `_cache` object for
  `?include=cache.items` or `X-Cache-Diagnostic: items`.
- `CacheDiagnostics(request)` reads the toggles and returns the `Vary` additions.
- `FormatVtag` / `ParseVtag` handle the `entity:id@v<version>` form, and
  `SurrogateKeys` / the render options turn vtags into a `Surrogate-Key`
  (space-separated) or `Cache-Tag` (comma-separated) header.
- Golden vectors: `fixtures/vectors/cache.json`. The contract is
  `docs/contract-0.3.md` §4.

The fragments in "fragmented" map one-to-one onto api-core's entries. A
response built from several cached pieces reports one `CacheEntry` per
piece. The aggregate then says whether the response was a full hit, a full
miss, or `partial`.

## What Fragmented Keys provides (Go port)

`Projects/fragmented-keys/go`, package `fragkeys`, plus `pyfloat`,
`pypickle` and `djangoredis` for byte-for-byte compatibility with the Django
service that shares the cache.

- `NewKey(name, tags...)`, `WithGroupID`, `Raw`, `String` (MD5 hex), and the
  `KeyRing` templates.
- Standard tags (versioned, mutable; versions are seeded from microtime as
  float64) and constant tags (pinned versions). `Increment` bumps a version,
  so every key built from that tag now hashes differently. Old entries are
  never deleted; they expire under their TTL.
- `CacheHandler` (`Get` / `Set` / `GetMulti`), with a memory handler and a
  Redis handler. Version lookups for one key take one round trip per handler.

## How the concepts map

| Fragmented Keys | api-core `CacheEntry` / `meta.cache` |
| --- | --- |
| Value found under the composite key | `status: "hit"` |
| Value absent, then computed and `Set` | `status: "miss"` (`stored_at` = now, `origin_request_id` = this request) |
| Handler group (`redis`, `memory`) | `layer` |
| TTL passed to `Set` | `ttl_s`, `expires_at` = stored_at + ttl, `invalidation` contains `"ttl"` |
| Any standard (non-constant) tag in the key | `invalidation` contains `"vtag"` |
| Tag `(tag, instance)` at version `v` | vtag `tag:instance@v<v>` |
| Tag base name (`User`) and instance (`42`) | `Surrogate-Key: User:42` |
| Several keys used for one response | several entries, then `AggregateCache` |

A version bump is the "vtag" invalidation in SPEC §13.1, so the two models
agree on what invalidation means. What doesn't line up yet is the encoding.

## Gaps that block using them together

1. **The Go module can't be fetched.** `go/go.mod` declares
   `module github.com/noizu-labs/fragmented-keys-go`, and that repository
   does not exist (GitHub 404). The upstream it came from,
   `noizu-labs-scaffolding/fragmented-keys-go`, has no tags. Inside the
   composite repo the module path would have to be
   `github.com/noizu-labs/fragmented-keys/go`, released with `go/vX.Y.Z`
   tags (the same scheme as api-core). Until one of those is fixed,
   consumers can only use it through a `replace` directive or a copied
   source tree, and the README's `go get` line fails.
2. **Version format.** Fragmented Keys versions are floats in CPython
   `repr` spelling (`1748000000000.0`, `5.0`). api-core's `ParseVtag`
   accepts only digits after `@v`, following the SPEC §13.2 example
   `user:42@v17`. Two options:
   - **(a) Recommended:** widen `ParseVtag` to `@v<digits>[.<digits>]`.
     SPEC §13.2 doesn't require integers, and the vtag is display and purge
     metadata, not the cache key.
   - **(b)** Render the version some other way just for the vtag. This
     loses precision and is easy to get wrong.

   Neither option touches the composite key itself, so Django compatibility
   is unaffected.
3. **Tag name and instance aren't exposed.** `Tag.Name()` returns
   `{tag}_{instance}{prefix}` (for example `User_42GNP`), and that can't be
   split back reliably. A vtag or Surrogate-Key needs `tag` and `instance`
   separately, which are unexported fields of `baseTag`. Fragmented Keys
   needs `TagName()` / `Instance()` accessors, or a `Vtag(ctx)` method.
4. **No per-entry metadata store.** §13.1 requires `stored_at` and
   `origin_request_id` for every entry, and Fragmented Keys stores only the
   value. Wrapping the value in an object would change the bytes and break
   the django-redis compatibility the Go port exists for. Store a small
   sidecar key instead (`<compositeKey>:meta` holding `{stored_at,
   origin_request_id, ttl_s}`), written in the same `Set` and read in the
   same `GetMulti` round trip. This is optional: without it the bridge can
   only report `stored_at` and age for misses.
5. **Dependency direction.** api-core Go is stdlib-only on go 1.23, which is
   what keeps it cheap to vendor. `fragkeys` needs go 1.25 and go-redis.
   api-core must not import `fragkeys`. Any bridge has to depend on both,
   so it belongs on the Fragmented Keys side, or in the app.

## Recommended integration

Put a small bridge package in the Fragmented Keys repo, for example
`fragmented-keys/go/apicache`. It would import `fragkeys` and
`github.com/noizu-labs/api-core/go`; api-core itself stays unchanged and
dependency-free. Sketch:

```go
// Entry describes one Get-or-compute against a fragmented key.
func Entry(ctx context.Context, k *fragkeys.Key, hit bool, layer string,
	meta *Meta /* from the sidecar, nil if absent */, ttl time.Duration,
	requestID string, now time.Time) (apicore.CacheEntry, error)

// Vtags returns "tag:instance@v<version>" for every standard tag in k.
func Vtags(ctx context.Context, k *fragkeys.Key) ([]string, error)

// GetOrSet runs the usual cache-aside flow and records the sidecar.
func GetOrSet(ctx context.Context, h fragkeys.CacheHandler, k *fragkeys.Key,
	ttl time.Duration, compute func() (string, error)) (val string, e apicore.CacheEntry, err error)
```

A handler then does:

```go
val, entry, err := apicache.GetOrSet(ctx, redisHandler, key, 10*time.Minute, load)
diag := apicore.CacheDiagnostics(r)
cacheMeta, _ := apicore.AggregateCache([]apicore.CacheEntry{entry},
	apicore.CacheOptions{Now: time.Now(), Vtags: diag.Vtags})
meta := apicore.MetaFromRequest(r, "2026-12-01")
meta.Cache = cacheMeta
env, _ := apicore.One(user, apicore.WithMeta(meta))
apicore.Respond(w, r, &env, apicore.WithSurrogateKeys(entry.Vtags))
```

The order of work, smallest first:

| # | Repo | Change |
| --- | --- | --- |
| 1 | fragmented-keys | Fix the Go module path (`github.com/noizu-labs/fragmented-keys/go`) and tag `go/v0.1.0`. Fix the README `go get` line. |
| 2 | fragmented-keys | Add `TagName()` / `Instance()` (or `Vtag(ctx)`) on tags. |
| 3 | api-core | Widen `ParseVtag` to accept a decimal version, update `cache.json` vectors and the contract §4.3, in all three languages. |
| 4 | fragmented-keys | `go/apicache` bridge with the optional sidecar metadata, and tests against api-core's golden cache vectors. |
| 5 | consumers | Adopt it in the service that shares the Django cache. |

The same bridge pattern applies to the Elixir (`fragmented_keys`) and
TypeScript ports. Their bridges import `noizu_api_core` and
`@noizu/api-core` the same way, and api-core never imports a cache library.

## Not planned in api-core

- Cache storage engines or a cache-aside helper. Those live with Fragmented
  Keys or the app, so api-core stays a format library.
- Computing composite keys. MD5 key derivation is the Fragmented Keys
  family's contract, kept identical across eight ports and Django.
