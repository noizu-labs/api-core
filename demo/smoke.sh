#!/usr/bin/env bash
# demo/smoke.sh — shared contract test for the api-core demo servers (see demo/README.md).
# Usage: demo/smoke.sh http://localhost:4101     Exit code = number of failed checks.
set -uo pipefail
BASE="${1:?usage: smoke.sh <base-url>}"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
RUN="$RANDOM$RANDOM"   # unique emails so the script is re-runnable against one server
PASS=0; FAIL=0; STATUS=""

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

section "list"
req GET /users ""
expect "status 200" "$STATUS" 200
expect "kind" "$(jqb .kind)" "list<user>"
expect "outcome" "$(jqb .outcome)" success
expect "seven top-level fields" "$(jqb '[keys[]]|sort|join(",")')" "data,issues,kind,meta,outcome,pagination,status"
expect "issues empty" "$(jqb '.issues|length')" 0
expect "seeded >= 2" "$(jqb '(.data|length) >= 2')" true
expect "first is a user" "$(jqb '.data[0].kind')" user
expect "meta.request.id 12 chars" "$(jqb '.meta.request.id|length')" 12
expect "X-Request-Id = meta.request.id" "$(hdr x-request-id)" "$(jqb .meta.request.id)"
expect "received_at RFC3339 UTC" "$(jqb '.meta.request.received_at|test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z$")')" true
expect "Content-Language" "$(hdr content-language)" en
expect "api_version" "$(jqb .meta.api_version)" 2026-12-01
expect "cache null" "$(jqb .meta.cache)" null

section "pagination"
req GET '/users?limit=1' ""
expect "limit=1" "$(jqb .pagination.limit)" 1
expect "has_next" "$(jqb .pagination.has_next)" true
expect "has_prev false on first page" "$(jqb .pagination.has_prev)" false
FIRST="$(jqb '.data[0].ref')"; NEXT="$(jqb .pagination.next)"
expect "next cursor c1." "${NEXT:0:3}" "c1."
expect "self is a cursor (SPEC 11.1)" "$(jqb '.pagination.self[0:3]')" "c1."
req GET "/users?limit=1&after=$NEXT" ""
expect "next page 200" "$STATUS" 200
expect "next page advances" "$([[ "$(jqb '.data[0].ref')" != "$FIRST" ]] && echo yes)" yes
expect "next page has_prev" "$(jqb .pagination.has_prev)" true
req GET '/users?after=garbage' ""
expect "bad cursor 400" "$STATUS" 400
expect "bad cursor code" "$(jqb '.issues[0].code')" request.invalid_cursor
req GET '/users?limit=0' ""
expect "bad limit 400" "$STATUS" 400
expect "bad limit code" "$(jqb '.issues[0].code')" request.malformed
expect "bad limit parameter" "$(jqb '.issues[0].parameter')" limit

section "one"
req GET /users/u_8Hk2pQ1x ""
expect "status 200" "$STATUS" 200
expect "kind" "$(jqb .kind)" user
expect "ref" "$(jqb .data.ref)" ref.user.u_8Hk2pQ1x
expect "ETag quoted version" "$(hdr etag)" "\"$(jqb .data.version)\""
expect "pagination null" "$(jqb .pagination)" null
req GET /users/u_8Hk2pQ1x "" -H "If-None-Match: \"1\""
expect "If-None-Match 304" "$STATUS" 304
expect "304 has no body" "$(wc -c < "$TMP/b" | tr -d ' ')" 0
req GET /users/u_missing00 ""
expect "missing 404" "$STATUS" 404
expect "kind error" "$(jqb .kind)" error
expect "outcome failure" "$(jqb .outcome)" failure
expect "data null" "$(jqb .data)" null
expect "code" "$(jqb '.issues[0].code')" not_found.resource
expect "severity" "$(jqb '.issues[0].severity')" error

section "create"
req POST /users "{\"name\":\"Linus\",\"email\":\"linus+$RUN@example.com\"}"
expect "status 201" "$STATUS" 201
expect "kind" "$(jqb .kind)" user
NEWID="$(jqb .data.id)"
expect "id shape" "$([[ "$NEWID" =~ ^u_[A-Za-z0-9]{8}$ ]] && echo ok)" ok
expect "Location" "$(hdr location)" "/users/$NEWID"
expect "ETag" "$(hdr etag)" '"1"'
req POST /users '{}'
expect "empty body 422" "$STATUS" 422
expect "two required issues" "$(jqb '[.issues[].code]|sort|join(",")')" "validation.required,validation.required"
expect "pointers" "$(jqb '[.issues[].pointer]|sort|join(",")')" "/email,/name"
expect "data null" "$(jqb .data)" null
LONG="$(printf 'x%.0s' {1..70})"
req POST /users "{\"name\":\"$LONG\",\"email\":\"long+$RUN@example.com\"}"
expect "too long 422" "$STATUS" 422
expect "too long code" "$(jqb '.issues[0].code')" validation.too_long
expect "too long args.max" "$(jqb '.issues[0].args.max')" 64
expect "too long pointer" "$(jqb '.issues[0].pointer')" /name
req POST /users '{"name":"Ada Two","email":"ada@example.com"}'
expect "duplicate 409" "$STATUS" 409
expect "duplicate code" "$(jqb '.issues[0].code')" conflict.duplicate
expect "duplicate args.field" "$(jqb '.issues[0].args.field')" email
expect "no PII echoed (SPEC 7.5)" "$(grep -c 'ada@example.com' "$TMP/b")" 0
req POST /users '{'
expect "malformed 400" "$STATUS" 400
expect "malformed code" "$(jqb '.issues[0].code')" request.malformed

section "batch"
req POST '/users:batchCreate' "{\"items\":[{\"name\":\"Barbara\",\"email\":\"barbara+$RUN@example.com\"},{\"name\":\"Ada Again\",\"email\":\"ada@example.com\"}]}"
expect "status 200" "$STATUS" 200
expect "outcome partial" "$(jqb .outcome)" partial
expect "kind" "$(jqb .kind)" "batch<user>"
expect "two items" "$(jqb '.data|length')" 2
expect "item0 success 201" "$(jqb '"\(.data[0].outcome) \(.data[0].status)"')" "success 201"
expect "item0 index" "$(jqb '.data[0].index')" 0
expect "item1 failure 409" "$(jqb '"\(.data[1].outcome) \(.data[1].status)"')" "failure 409"
expect "item1 code" "$(jqb '.data[1].issues[0].code')" conflict.duplicate
expect "item1 data null" "$(jqb '.data[1].data')" null
expect "top issue" "$(jqb '.issues[0].code')" batch.partial_failure
expect "counts" "$(jqb '"\(.issues[0].args.failed)/\(.issues[0].args.total)"')" "1/2"

section "delete"
req DELETE "/users/$NEWID" ""
expect "status 200" "$STATUS" 200
expect "kind empty" "$(jqb .kind)" empty
expect "data null" "$(jqb .data)" null
req DELETE "/users/$NEWID" ""
expect "second delete 404" "$STATUS" 404

section "dependency unavailable"
req GET /simulate/unavailable ""
expect "status 503" "$STATUS" 503
expect "Retry-After" "$(hdr retry-after)" 30
expect "code" "$(jqb '.issues[0].code')" dependency.unavailable
expect "retry_after_s" "$(jqb '.issues[0].retry_after_s')" 30
expect "retryable" "$(jqb '.issues[0].retryable')" true

section "problem+json negotiation (SPEC 14.3)"
req GET /users/u_missing00 "" -H 'Accept: application/problem+json'
CT="$(hdr content-type)"
expect "status 404" "$STATUS" 404
expect "content-type" "${CT%%;*}" application/problem+json
expect "code" "$(jqb .code)" not_found.resource
expect "detail = message" "$(jqb '.detail == .message')" true
expect "request_id = header" "$(jqb .request_id)" "$(hdr x-request-id)"
expect "no envelope" "$(jqb 'has("meta")')" false
req GET /users "" -H 'Accept: application/problem+json'
expect "success stays envelope" "$(jqb .outcome)" success

section "routing"
req GET /nope ""
expect "unknown path 404" "$STATUS" 404
expect "unknown path code" "$(jqb '.issues[0].code')" not_found.resource
req PATCH /users ""
expect "wrong method 405" "$STATUS" 405
expect "405 code" "$(jqb '.issues[0].code')" request.method_not_allowed
expect "Allow header present" "$([[ -n "$(hdr allow)" ]] && echo yes)" yes

section "request identity (SPEC 12.2)"
req GET /users "" -H 'X-Request-Id: AbCdEf123456'
expect "untrusted id -> parent_id" "$(jqb .meta.request.parent_id)" AbCdEf123456
expect "fresh id issued" "$([[ "$(jqb .meta.request.id)" != AbCdEf123456 ]] && echo yes)" yes
req GET /users "" -H 'X-Request-Id: bad id!'
expect "malformed id dropped" "$(jqb '.meta.request.parent_id // "absent"')" absent

printf '\n%s: %d passed, %d failed\n' "$BASE" "$PASS" "$FAIL"
exit "$FAIL"
