# fixtures/ — golden JSON bodies and negative cases

Source of record: `SPEC.md` at the repo root. Positive fixtures are
transcribed from the spec's section 16 (and section 14.3) example bodies.
Do not edit the transcribed content without a matching spec change.

## Positive fixtures (provenance)

| File | Spec section | Notes |
| --- | --- | --- |
| `list-success.json` | §16.1 "List, success, from cache" | Body verbatim from the spec, byte-for-byte. |
| `validation-failure.json` | §16.2 "Validation failure" | Body verbatim from the spec, byte-for-byte. |
| `dependency-unavailable.json` | §16.3 "Dependency not available" | Body verbatim EXCEPT `meta`, which the spec elides as `{"...": "..."}` — see "Meta completion" below. |
| `batch-partial.json` | §16.4 "Batch, partial" | Body verbatim EXCEPT `meta` (elided in the spec) — see below. Carries the spec's own `id` field on batch items — see "§16.4 id-vs-ref inconsistency". |
| `problem-json.json` | §14.3 "Content type for errors" | The single Problem object the spec shows for `Accept: application/problem+json` (the 16.2 failure rendered without the envelope). Body verbatim. |

## Meta completion (§16.3 and §16.4)

Sections 16.3 and 16.4 elide `meta` with `{"...": "..."}`. These fixtures
replace the elision with a COMPLETE `meta` conforming to §12.3
(`meta.request`: `id`, `received_at`, `duration_ms` are required) and §13.1
(`meta.cache`: all eight required fields present, `vtags` omitted as
optional and not shown in the examples).

- Request IDs: the §16.3 and §16.4 example headers show the placeholder
  `<request-id>` rather than a concrete short UUID. The fixtures use
  generated conforming short UUIDs in the style of §12.1's example
  (`7Xq9mPz2KcB4`): `8Rk2mVx7QpLw` (§16.3) and `3Yt8nWq5RbCm` (§16.4).
  They are fixtures, not spec text.
- Cache values are plausible, not spec-quoted: both examples are
  non-cacheable operations (a failed dependency call and a batch write),
  so `status` is `bypass` per §13.4; `invalidation` is `[]` and
  `expires_at`/`ttl_s` are `null` because no entry applies.

## §16.4 id-vs-ref inconsistency (observed, NOT fixed)

Section 5.1 requires every resource object to carry `ref` (format
`ref.{kind}.{key}`) alongside `kind`, and §15's `Resource` interface has
`ref` as a required member. The §16.4 batch items instead carry
`"id": "u_1aB2c"` — not a `ref.{kind}.{key}` value and not a `ref` field.
The spec's own examples are normative, so the fixture preserves `id`
verbatim from §16.4. This is a §16.4-vs-§5.1 inconsistency in the spec
itself; resolving it (which field wins) is a spec change, not a fixture
change.

## invalid/ — negative cases

Each file in `invalid/` is a minimal envelope that violates exactly one
stated invariant. `manifest.json` maps each filename to
`{expect: "reject", reason}` where `reason` names the violated invariant
with its spec section:

- `missing-field.json` — envelope omits the required top-level `issues`
  field (§4, §3 rule 2).
- `outcome-status-mismatch.json` — `outcome: "failure"` with status 200
  (§6 outcome/status table).
- `pii-in-args.json` — a raw email value in `args` and `message`
  (§7.5, §3 rule 9).

Consumers are expected to run their validator over every fixture and
assert: positive fixtures pass, each `invalid/` fixture is rejected with
a reason matching its manifest entry.
