defmodule NoizuApiCore.Cache.Policy do
  @moduledoc """
  Gates what a client may ask for (contract 0.4 section 2). Defaults when no
  policy is configured: `allow_bypass` true, `allow_vtags` false
  (SPEC.md 13.2). `ctx` as in `NoizuApiCore.Cache.Store`; the request is the
  `Plug.Conn`.
  """

  @callback allow_bypass(Plug.Conn.t(), NoizuApiCore.Cache.Store.ctx()) :: boolean
  @callback allow_vtags(Plug.Conn.t(), NoizuApiCore.Cache.Store.ctx()) :: boolean
end
