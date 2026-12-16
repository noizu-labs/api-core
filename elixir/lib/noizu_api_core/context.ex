defmodule NoizuApiCore.Context do
  @moduledoc """
  The request identity, reachable from code that does not hold the
  `Plug.Conn` (contract 0.3 section 2.1).

  `NoizuApiCore.Plug.Request` calls `put/1` with
  `%{request_id:, parent_id:, trace_id:, traceparent:}` once it has resolved
  the identity. The value lives in the process dictionary of the process
  handling the request, so it is visible to every function called from that
  process. Spawned tasks do not inherit it: pass `get/0` to them and call
  `put/1` there.
  """

  @key :noizu_api_core_context

  @type identity :: %{
          optional(:request_id) => String.t() | nil,
          optional(:parent_id) => String.t() | nil,
          optional(:trace_id) => String.t() | nil,
          optional(:traceparent) => String.t() | nil
        }

  @doc "Store `identity` in the current process. Returns `:ok`."
  @spec put(identity()) :: :ok
  def put(%{} = identity) do
    Process.put(@key, identity)
    :ok
  end

  @doc "The identity stored in the current process, or `nil`."
  @spec get() :: identity() | nil
  def get, do: Process.get(@key)

  @doc "Remove the identity from the current process."
  @spec clear() :: :ok
  def clear do
    Process.delete(@key)
    :ok
  end
end
