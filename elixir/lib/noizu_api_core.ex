defmodule NoizuApiCore do
  @moduledoc """
  One envelope for every JSON API response.

  The canonical contract is `SPEC.md` at the root of the api-core repository:
  every type, field and rule in this library implements that document, and
  SPEC.md section 15 (the TypeScript reference types) is the definition of the
  JSON this library produces and consumes.

  Modules:

  - `NoizuApiCore.Envelope` — the seven-field response envelope.
  - `NoizuApiCore.Resource` — one domain object (`kind`, `ref`, `version` plus domain fields).
  - `NoizuApiCore.Problem`, `NoizuApiCore.Page`, `NoizuApiCore.Meta`, `NoizuApiCore.BatchItem` — the parts.
  - `NoizuApiCore.Build` — builders with the section 6 and section 10 rules baked in.
  - `NoizuApiCore.Validate` — envelope validation (sections 3, 4, 6, 7).
  - `NoizuApiCore.Codes` — the generated error-code catalog (single source of truth:
    `catalog/codes.json`).
  """

  @version "0.1.0"

  @doc "The library version."
  @spec version() :: String.t()
  def version, do: @version
end
