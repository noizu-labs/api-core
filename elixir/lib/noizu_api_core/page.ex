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

  @doc """
  Parse the pagination query parameters (SPEC.md section 11.2, contract 0.3
  section 1.4). `query` maps names to a list of values or to a single string
  (Plug's `conn.query_params` works as is).

  opts: `:default_limit` (default 20) and `:max_limit` (default 100).

  Returns `{:ok, %{limit:, after:, before:}}` (absent ⇒ `nil`) or
  `{:error, "request.malformed"}`: a `limit` that is not plain ASCII digits
  or is below 1, or `after` and `before` together. A limit above the maximum
  is clamped.
  """
  @spec parse_params(map, keyword) ::
          {:ok, %{limit: pos_integer(), after: String.t() | nil, before: String.t() | nil}}
          | {:error, String.t()}
  def parse_params(query, opts \\ []) when is_map(query) do
    default = Keyword.get(opts, :default_limit, 20)
    max = Keyword.get(opts, :max_limit, 100)
    after_ = first(query, "after")
    before = first(query, "before")

    with false <- after_ != nil and before != nil,
         {:ok, limit} <- parse_limit(first(query, "limit"), default, max) do
      {:ok, %{limit: limit, after: after_, before: before}}
    else
      _ -> {:error, "request.malformed"}
    end
  end

  defp parse_limit(nil, default, _max), do: {:ok, default}

  defp parse_limit(raw, _default, max) do
    if Regex.match?(~r/\A[0-9]+\z/, raw) do
      case String.to_integer(raw) do
        n when n >= 1 -> {:ok, min(n, max)}
        _ -> :error
      end
    else
      :error
    end
  end

  defp first(query, name) do
    value = Map.get(query, name)

    case value do
      [first | _] when is_binary(first) -> first
      v when is_binary(v) -> v
      _ -> nil
    end
  end

  @doc """
  The RFC 8288 `Link` header value for `pagination` (SPEC.md section 11.4):
  `rel="next"` (`?after=<next>&limit=<limit>`) and/or `rel="prev"`
  (`?before=<prev>&limit=<limit>`), comma-space separated. Existing query
  parameters of `base_url` are kept; `after`, `before` and `limit` are
  replaced. Returns `nil` when there is neither a next nor a prev cursor.
  """
  @spec link_header(String.t(), t()) :: String.t() | nil
  def link_header(base_url, %__MODULE__{} = page) when is_binary(base_url) do
    links =
      [{"next", "after", page.next}, {"prev", "before", page.prev}]
      |> Enum.filter(fn {_rel, _param, cursor} -> is_binary(cursor) and cursor != "" end)
      |> Enum.map(fn {rel, param, cursor} ->
        "<" <> link_url(base_url, param, cursor, page.limit) <> ">; rel=\"" <> rel <> "\""
      end)

    if links == [], do: nil, else: Enum.join(links, ", ")
  end

  defp link_url(base_url, param, cursor, limit) do
    {path, fragment} =
      case String.split(base_url, "#", parts: 2) do
        [p, f] -> {p, "#" <> f}
        [p] -> {p, ""}
      end

    {path, query} =
      case String.split(path, "?", parts: 2) do
        [p, q] -> {p, q}
        [p] -> {p, ""}
      end

    kept =
      query
      |> URI.query_decoder()
      |> Enum.reject(fn {k, _v} -> k in ["after", "before", "limit"] end)

    path <> "?" <> URI.encode_query(kept ++ [{param, cursor}, {"limit", limit}]) <> fragment
  end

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
