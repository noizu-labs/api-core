#!/usr/bin/env bash
# demo/cache-smoke.sh — cache contract (api-core 0.4) for the Go demo only: the
# Fragmented Keys adapter behind GET /cached/users/{id} and POST /cached/users/{id}:touch.
# Usage: demo/cache-smoke.sh http://localhost:4102     Exit code = number of failed checks.
set -uo pipefail
BASE="${1:?usage: cache-smoke.sh <base-url>}"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
PASS=0; FAIL=0; STATUS=""
ID="u_8Hk2pQ1x"

# req METHOD PATH BODY [extra curl args...] -> $STATUS, body in $TMP/b, headers in $TMP/h
req() {
  local method="$1" path="$2" body="$3"; shift 3
  : > "$TMP/b"; : > "$TMP/h"   # curl leaves -o untouched on an empty body (e.g. 304)
  local args=(-s -X "$method" -o "$TMP/b" -D "$TMP/h" -w '%{http_code}')
  [[ -n "$body" ]] && args+=(-H 'Content-Type: application/json' --data-binary "$body")
  STATUS="$(curl "${args[@]}" "$@" "$BASE$path" || echo 000)"
}
hdr() { grep -i "^$1:" "$TMP/h" | head -1 | sed 's/^[^:]*:[[:space:]]*//' | tr -d '\r'; }
jqb() { jq -r "$1" "$TMP/b" 2>/dev/null; }
expect() { # name got want
  if [[ "$2" == "$3" ]]; then PASS=$((PASS+1)); printf '  PASS %s\n' "$1"
  else FAIL=$((FAIL+1)); printf '  FAIL %s — got [%s] want [%s]\n' "$1" "$2" "$3"; fi
}
section() { printf '\n== %s\n' "$1"; }

# Start from a known state: bump the tag so a previously cached entry cannot make the first GET a hit.
section "reset"
req POST "/cached/users/$ID:touch" ""
expect "touch 202" "$STATUS" 202

section "first GET (miss)"
req GET "/cached/users/$ID" ""
expect "status 200" "$STATUS" 200
expect "kind" "$(jqb .kind)" user
expect "meta.cache.status" "$(jqb .meta.cache.status)" miss
expect "meta.cache.layer set" "$([[ -n "$(jqb .meta.cache.layer)" && "$(jqb .meta.cache.layer)" != null ]] && echo yes)" yes
expect "Surrogate-Key" "$(hdr surrogate-key)" "user:$ID"
ETAG1="$(hdr etag)"
expect "ETag present" "$([[ -n "$ETAG1" ]] && echo yes)" yes

section "second GET (hit)"
req GET "/cached/users/$ID" ""
expect "status 200" "$STATUS" 200
expect "meta.cache.status" "$(jqb .meta.cache.status)" hit
expect "same ETag" "$(hdr etag)" "$ETAG1"
expect "invalidation lists vtag" "$(jqb '.meta.cache.invalidation|index("vtag") != null')" true

section "revalidate"
req GET "/cached/users/$ID" "" -H "If-None-Match: $ETAG1"
expect "304 Not Modified" "$STATUS" 304
expect "304 carries ETag" "$([[ -n "$(hdr etag)" ]] && echo yes)" yes

section "touch then re-read"
req POST "/cached/users/$ID:touch" ""
expect "touch 202" "$STATUS" 202
expect "touch kind" "$(jqb .kind)" empty
req GET "/cached/users/$ID" "" -H "If-None-Match: $ETAG1"
expect "old ETag no longer matches" "$STATUS" 200
expect "meta.cache.status" "$(jqb .meta.cache.status)" miss
expect "ETag changed" "$([[ -n "$(hdr etag)" && "$(hdr etag)" != "$ETAG1" ]] && echo yes)" yes

section "unknown user"
req GET "/cached/users/u_nope" ""
expect "404" "$STATUS" 404

printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
exit "$FAIL"
