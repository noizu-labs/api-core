defmodule NoizuApiCore.Plug.Cache do
  @moduledoc """
  Install the per-request cache scope (contract 0.4 section 3).

      plug NoizuApiCore.Plug.Request
      plug NoizuApiCore.Plug.Cache, cache: %NoizuApiCore.Cache.Config{stores: %{"" => store}}

  The scope is stored in `conn.private[:noizu_api_core_cache]` and in the
  process, so `NoizuApiCore.Cache.fetch/3` works without the conn. It is
  stopped and removed from the process right before the response is sent, so
  nothing leaks into the next request handled by the same process. Place it
  after `NoizuApiCore.Plug.Request` so the request id exists.

  Options: `:cache` - a `NoizuApiCore.Cache.Config` or `{mod, fun, args}`
  returning one (evaluated per request). Without it the scope is pass-through.
  """

  @behaviour Plug

  import Plug.Conn

  alias NoizuApiCore.Cache
  alias NoizuApiCore.Cache.{Config, Scope}

  @impl true
  def init(opts), do: opts

  @impl true
  def call(conn, opts) do
    # A scope left behind by an earlier request on this process is dropped.
    case Cache.scope() do
      %Scope{} = old ->
        Scope.stop(old)
        Cache.clear_scope()

      _ ->
        :ok
    end

    scope = Scope.new(config(Keyword.get(opts, :cache)), conn)
    Cache.put_scope(scope)

    conn
    |> put_private(Cache.conn_key(), scope)
    |> register_before_send(fn conn ->
      Scope.stop(scope)

      if Cache.scope() == scope, do: Cache.clear_scope()

      conn
    end)
  end

  defp config(nil), do: %Config{}
  defp config(%Config{} = config), do: config
  defp config({mod, fun, args}), do: apply(mod, fun, args)
end
