defmodule NoizuApiCore.Envelope do
  @moduledoc """
  The top-level object of every JSON response body (SPEC.md section 4,
  section 15 `Envelope`). All seven fields always encode; an empty value is
  `null` or `[]` (SPEC.md section 3 rule 2).

  `from_json/1` picks the data decoder from `kind`: `batch<...>` decodes
  batch items, `list<...>` and a single object decode resources, `null`
  stays `nil`.
  """

  @derive {Jason.Encoder, []}

  @enforce_keys [:outcome, :status, :kind, :data, :pagination, :issues, :meta]

  defstruct [:outcome, :status, :kind, :data, :pagination, :issues, :meta]

  @type outcome :: :success | :partial | :failure

  @type t :: %__MODULE__{
          outcome: outcome() | String.t(),
          status: pos_integer(),
          kind: String.t(),
          data: term,
          pagination: NoizuApiCore.Page.t() | nil,
          issues: [NoizuApiCore.Problem.t()],
          meta: NoizuApiCore.Meta.t()
        }

  @outcomes ~w(success partial failure)

  @doc "Decode an Envelope from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      outcome: atomize(json["outcome"]),
      status: json["status"],
      kind: json["kind"],
      data: decode_data(json["data"], json["kind"]),
      pagination: decode_page(json["pagination"]),
      issues: decode_issues(json["issues"]),
      meta: NoizuApiCore.Meta.from_json(json["meta"] || %{})
    }
  end

  defp decode_data(nil, _kind), do: nil
  defp decode_data(items, kind) when is_list(items), do: Enum.map(items, &decode_one(&1, kind))
  defp decode_data(item, kind) when is_map(item), do: decode_one(item, kind)
  defp decode_data(other, _kind), do: other

  defp decode_one(item, "batch" <> _), do: NoizuApiCore.BatchItem.from_json(item)
  defp decode_one(item, _kind), do: NoizuApiCore.Resource.from_json(item)

  defp decode_page(nil), do: nil
  defp decode_page(%{} = page), do: NoizuApiCore.Page.from_json(page)
  defp decode_page(other), do: other

  defp decode_issues(issues),
    do: issues |> List.wrap() |> Enum.map(&NoizuApiCore.Problem.from_json/1)

  defp atomize(o) when o in @outcomes, do: String.to_atom(o)
  defp atomize(o), do: o
end
