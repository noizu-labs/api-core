defmodule NoizuApiCore.Cache.Config do
  @moduledoc """
  Cache configuration (contract 0.4 section 3). The zero value
  (`%Config{}`) is pass-through: no stores, so every fetch computes and
  records nothing.

    * `stores` - map of group to store (`""` is the default group)
    * `invalidator`, `purger`, `codec`, `policy` - each a module or
      `{module, state}`; `nil` means not wired (codec and policy then use
      their defaults)
  """

  defstruct stores: %{}, invalidator: nil, purger: nil, codec: nil, policy: nil

  @type target :: module | {module, term} | nil

  @type t :: %__MODULE__{
          stores: %{optional(String.t()) => target},
          invalidator: target,
          purger: target,
          codec: target,
          policy: target
        }
end
