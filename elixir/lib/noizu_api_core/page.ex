defmodule NoizuApiCore.Page do
  @moduledoc """
  Cursor pagination data for list responses (SPEC.md section 11, section 15
  `Page`). `total` is optional: it is omitted from the JSON when `nil`.
  """

  @enforce_keys [:limit, :has_next, :has_prev, :next, :prev, :self]

  defstruct [:limit, :has_next, :has_prev, :next, :prev, :self, :total]

  @type t :: %__MODULE__{
          limit: pos_integer(),
          has_next: boolean(),
          has_prev: boolean(),
          next: String.t() | nil,
          prev: String.t() | nil,
          self: String.t(),
          total: non_neg_integer() | nil
        }

  @doc "Decode a Page from a string-keyed JSON map."
  @spec from_json(%{optional(String.t()) => term}) :: t()
  def from_json(%{} = json) do
    %__MODULE__{
      limit: json["limit"],
      has_next: json["has_next"],
      has_prev: json["has_prev"],
      next: json["next"],
      prev: json["prev"],
      self: json["self"],
      total: json["total"]
    }
  end
end

defimpl Jason.Encoder, for: NoizuApiCore.Page do
  def encode(%NoizuApiCore.Page{} = page, opts) do
    base = %{
      "limit" => page.limit,
      "has_next" => page.has_next,
      "has_prev" => page.has_prev,
      "next" => page.next,
      "prev" => page.prev,
      "self" => page.self
    }

    base =
      if page.total == nil do
        base
      else
        Map.put(base, "total", page.total)
      end

    Jason.Encoder.Map.encode(base, opts)
  end
end
