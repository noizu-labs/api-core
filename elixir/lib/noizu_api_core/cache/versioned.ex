defmodule NoizuApiCore.Cache.Versioned do
  @moduledoc """
  Optional capability of a store: the current vtags of a fragment, which
  enables `NoizuApiCore.Cache.revalidate/2` (contract 0.4 section 6).
  """

  @callback versions(NoizuApiCore.Cache.Fragment.t(), NoizuApiCore.Cache.Store.ctx()) ::
              {:ok, [String.t()]} | {:error, term}
end
