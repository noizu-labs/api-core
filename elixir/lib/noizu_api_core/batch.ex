defmodule NoizuApiCore.BatchItem do
  @moduledoc """
  The result for one item of a batch request (SPEC.md section 10.1,
  section 15 `BatchItem`). `index` is its position in the request; the first
  item is 0. All five fields always encode.
  """

  @derive {Jason.Encoder, []}

  @enforce_keys [:index, :outcome, :status, :data, :issues]

  defstruct [:index, :outcome, :status, :data, :issues]

  @type outcome :: :success | :failure

  @type t :: %__MODULE__{
          index: non_neg_integer(),
          outcome: outcome() | String.t(),
          status: pos_integer(),
          data: NoizuApiCore.Resource.t() | nil,
          issues: [NoizuApiCore.Problem.t()]
        }

  @outcomes ~w(success failure)

  @doc "Decode a BatchItem from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      index: json["index"],
      outcome: atomize(json["outcome"]),
      status: json["status"],
      data: decode_data(json["data"]),
      issues: decode_issues(json["issues"])
    }
  end

  defp decode_data(nil), do: nil
  defp decode_data(%{} = data), do: NoizuApiCore.Resource.from_json(data)
  defp decode_data(other), do: other

  defp decode_issues(issues),
    do: issues |> List.wrap() |> Enum.map(&NoizuApiCore.Problem.from_json/1)

  defp atomize(o) when o in @outcomes, do: String.to_atom(o)
  defp atomize(o), do: o
end
