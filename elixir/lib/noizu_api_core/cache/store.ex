defmodule NoizuApiCore.Cache.Store do
  @moduledoc """
  A cache store (contract 0.4 section 2). A store owns keys and bytes;
  api-core owns the flow.

  A store is configured as a module or `{module, state}`. The callbacks
  always receive `ctx`, a map with `:request_id`, `:now` (a `DateTime`) and
  `:state` (the `state` of the `{module, state}` form, else `nil`).

  An entry is the 0.3 entry map (see `NoizuApiCore.Cache`): `status`,
  `layer`, `stored_at`, `expires_at`, `ttl_s`, `invalidation`,
  `origin_request_id`, `vtags`.
  """

  alias NoizuApiCore.Cache.{Fragment, Lookup}

  @type ctx :: %{
          required(:request_id) => String.t(),
          required(:now) => DateTime.t(),
          optional(:state) => term
        }

  @callback get(Fragment.t(), ctx) ::
              {:hit, binary, map} | {:hit, Lookup.t()} | :miss | {:error, term}
  @callback put(Fragment.t(), binary, ctx) :: {:ok, map} | {:error, term}
end
