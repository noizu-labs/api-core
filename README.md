# api-core

Noizu HTTP API envelope contract — types, builders, validators, and server adapters per [SPEC.md](SPEC.md).

**SPEC.md is the canonical contract** for all language packages in this repo. Implementations must conform to it; when code and SPEC.md disagree, SPEC.md wins.

## Packages

| Language | Package | Registry | Directory | Status |
|---|---|---|---|---|
| TypeScript | `@noizu/api-core` | npm | [`typescript/`](typescript/) | 0.1.0 |
| Go | `github.com/noizu-labs/api-core/go` | Go modules | [`go/`](go/) | 0.1.0 |
| Elixir | `noizu_api_core` | hex | [`elixir/`](elixir/) | 0.1.0 |

## Install

```sh
npm i @noizu/api-core          # TypeScript
go get github.com/noizu-labs/api-core/go
# Elixir (mix.exs): {:noizu_api_core, "~> 0.1.0"}
```

### Go: versions, tags and vendoring

The Go module lives in the `go/` subdirectory, so its release tags carry that
prefix: `go/v0.2.0` is consumed as version `v0.2.0`.

```sh
go get github.com/noizu-labs/api-core/go@v0.2.0
go mod vendor            # works out of the box: stdlib-only, zero transitive deps
go build -mod=vendor ./...
```

The module is public and served by `proxy.golang.org` / `sum.golang.org`, so no
`GOPRIVATE` setting or token is needed. Vendoring copies a single package
(`github.com/noizu-labs/api-core/go`) plus the repo LICENSE.

### Go: Swagger / OpenAPI with swaggo/swag

The Go types carry swag struct tags (`enums`, `example`, `format`,
`x-nullable`, `swaggertype`). They are plain struct tags: the module does not
import swag and stays stdlib-only. Annotate handlers in your app with the
generic `Typed[T]` so `data` is documented with your own type:

```go
// @Success 200 {object} apicore.Typed[User]
// @Success 200 {object} apicore.Typed[[]User]
// @Failure 404 {object} apicore.Envelope
```

Vendored consumers must tell swag to read `vendor/`:

```sh
swag init --parseDependency --parseVendor
```

Definitions are named after the import path
(`github_com_noizu-labs_api-core_go.Envelope`) because the package name
(`apicore`) differs from its directory (`go`). Embed `apicore.Resource` in
your resource structs and its `kind`/`ref`/`version` fields flatten into your
schema.

## Usage

### TypeScript

```ts
import { one, respond, parseEnvelope } from "@noizu/api-core";

const envelope = one({ kind: "widget", ref: "ref.widget.abc", version: "v1" });
respond(request, envelope);          // content-negotiated Response
const parsed = parseEnvelope(json);  // validate an inbound envelope
```

### Go

```go
import apicore "github.com/noizu-labs/api-core/go"

mux.Handle("/widgets", apicore.RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
    env, _ := apicore.One(map[string]any{"kind": "widget", "ref": "ref.widget.abc", "version": "v1"})
    apicore.Respond(w, r, &env)
})))
```

### Elixir

```elixir
plug NoizuApiCore.Plug.Request          # request identity (request id, traceparent)
plug :render

def render(conn, _opts) do
  envelope = NoizuApiCore.Build.success("widget", %{id: "abc"}, %NoizuApiCore.Meta{})
  NoizuApiCore.Plug.Render.render(conn, envelope)
end
```

## Demos

`demo/` holds a TypeScript, Go and Elixir server that each consume these libraries
and serve the same small `user` API. Contract: `demo/README.md`. Check any of them
with `demo/smoke.sh http://localhost:<port>`.
