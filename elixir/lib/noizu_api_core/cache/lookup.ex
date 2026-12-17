defmodule NoizuApiCore.Cache.Lookup do
  @moduledoc "What a store returns on a hit: the encoded `value` and the cache `entry` map."

  @enforce_keys [:value, :entry]
  defstruct [:value, :entry]

  @type t :: %__MODULE__{value: binary, entry: map}
end
