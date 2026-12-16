defmodule NoizuApiCore.Resource do
  @moduledoc """
  One domain object (SPEC.md section 5, section 15 `Resource`).

  `kind`, `ref` and `version` are the contract fields; every other member of
  the JSON object is a domain field and lives in `extra`. On encode `extra`
  is merged back at the top level, so a resource round-trips unchanged —
  including bodies that carry an `id` instead of a `ref` (the section 16.4
  batch quirk).
  """

  @enforce_keys [:kind, :ref, :version]

  defstruct kind: nil, ref: nil, version: nil, extra: %{}

  @type t :: %__MODULE__{
          kind: String.t(),
          ref: String.t() | nil,
          version: String.t(),
          extra: %{optional(String.t()) => term}
        }

  @json_keys ~w(kind ref version)

  @doc "Decode a Resource from a string-keyed JSON map. Unknown members go to `extra`."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    {known, extra} = Map.split(json, @json_keys)

    %__MODULE__{
      kind: known["kind"],
      ref: known["ref"],
      version: known["version"],
      extra: extra
    }
  end
end

defimpl Jason.Encoder, for: NoizuApiCore.Resource do
  def encode(%NoizuApiCore.Resource{} = resource, opts) do
    base =
      resource.extra
      |> Map.merge(%{"kind" => resource.kind, "version" => resource.version})

    base =
      if resource.ref == nil do
        base
      else
        Map.put(base, "ref", resource.ref)
      end

    Jason.Encoder.Map.encode(base, opts)
  end
end
