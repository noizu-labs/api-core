defmodule NoizuApiCore.Cache.Fragment do
  @moduledoc """
  What to cache, in api-core terms (contract 0.4 section 1). `ttl` is in
  seconds (`0` = the store default); `group` selects the store (`""` = the
  default store).
  """

  alias NoizuApiCore.Cache.Tag

  @enforce_keys [:name]
  defstruct name: nil, tags: [], ttl: 0, group: ""

  @type t :: %__MODULE__{
          name: String.t(),
          tags: [Tag.t()],
          ttl: non_neg_integer(),
          group: String.t()
        }

  @doc "Build a fragment. opts: `:tags` (tags or `{entity, id}`), `:ttl`, `:group`."
  @spec new(String.t(), keyword) :: t()
  def new(name, opts \\ []) do
    %__MODULE__{
      name: name,
      tags: opts |> Keyword.get(:tags, []) |> Enum.map(&Tag.cast/1),
      ttl: Keyword.get(opts, :ttl, 0),
      group: Keyword.get(opts, :group, "")
    }
  end
end
