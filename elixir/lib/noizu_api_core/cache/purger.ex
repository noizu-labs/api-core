defmodule NoizuApiCore.Cache.Purger do
  @moduledoc "Purges CDN surrogate keys (contract 0.4 section 2). `ctx` as in `NoizuApiCore.Cache.Store`."

  @callback purge([String.t()], NoizuApiCore.Cache.Store.ctx()) :: :ok | {:error, term}
end
