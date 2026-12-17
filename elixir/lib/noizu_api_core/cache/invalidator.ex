defmodule NoizuApiCore.Cache.Invalidator do
  @moduledoc "Bumps tag versions (contract 0.4 section 2). `ctx` as in `NoizuApiCore.Cache.Store`."

  @callback invalidate([NoizuApiCore.Cache.Tag.t()], NoizuApiCore.Cache.Store.ctx()) ::
              :ok | {:error, term}
end
