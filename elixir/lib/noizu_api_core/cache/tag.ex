defmodule NoizuApiCore.Cache.Tag do
  @moduledoc """
  One dimension of a fragment (contract 0.4 section 1), e.g. `user:42`. It
  maps to a vtag `user:42@v...` and a surrogate key `user:42`.
  """

  @enforce_keys [:entity, :id]
  defstruct [:entity, :id]

  @type t :: %__MODULE__{entity: String.t(), id: String.t()}

  @doc "Build a tag; `id` may be an integer."
  @spec new(String.t() | atom, String.t() | integer) :: t()
  def new(entity, id), do: %__MODULE__{entity: to_string(entity), id: to_string(id)}

  @doc "Coerce a `%Tag{}`, `{entity, id}` or a map with `entity`/`id` keys."
  @spec cast(t() | {term, term} | map) :: t()
  def cast(%__MODULE__{} = tag), do: tag
  def cast({entity, id}), do: new(entity, id)

  def cast(%{} = map) do
    new(Map.get(map, :entity, Map.get(map, "entity")), Map.get(map, :id, Map.get(map, "id")))
  end

  @doc "The surrogate key, `entity:id`."
  @spec key(t()) :: String.t()
  def key(%__MODULE__{entity: entity, id: id}), do: entity <> ":" <> id
end
