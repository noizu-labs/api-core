defmodule NoizuApiCore.Cache.Scope do
  @moduledoc """
  The per-request cache scope (contract 0.4 section 3): the
  `NoizuApiCore.Cache.Config`, the 0.3 diagnostics of the request, the request
  id, a `disabled` flag and the ordered list of recorded entries.

  The mutable parts live in an `Agent` linked to the process that created the
  scope, so recording is safe from concurrent tasks. `NoizuApiCore.Plug.Cache`
  creates one per request and stops it before the response is sent.
  """

  alias NoizuApiCore.Cache.Config

  defstruct [:config, :request_id, :agent, diagnostics: nil]

  @type t :: %__MODULE__{
          config: Config.t(),
          request_id: String.t(),
          agent: pid,
          diagnostics: map
        }

  @doc """
  Create a scope for `conn` (a `Plug.Conn`, or `nil` for no request) and start
  its agent, linked to the caller.
  """
  @spec new(Config.t(), Plug.Conn.t() | nil) :: t()
  def new(%Config{} = config, conn \\ nil) do
    {:ok, agent} = Agent.start_link(fn -> %{disabled: false, entries: []} end)
    request_id = request_id(conn)
    ctx = %{request_id: request_id, now: DateTime.utc_now()}

    diagnostics =
      case conn do
        %Plug.Conn{} ->
          NoizuApiCore.Cache.diagnostics(conn,
            allow_vtags: policy(config, :allow_vtags, conn, ctx, false),
            allow_bypass: policy(config, :allow_bypass, conn, ctx, true)
          )

        _ ->
          %{items: false, vtags: false, bypass: false, vary: []}
      end

    %__MODULE__{config: config, request_id: request_id, agent: agent, diagnostics: diagnostics}
  end

  @doc "Stop the scope's agent. Later calls on the scope behave like an empty, disabled scope."
  @spec stop(t()) :: :ok
  def stop(%__MODULE__{agent: agent}) do
    Agent.stop(agent)
    :ok
  catch
    :exit, _ -> :ok
  end

  @doc "Recorded entries, in order."
  @spec entries(t()) :: [map]
  def entries(%__MODULE__{agent: agent}) do
    agent |> Agent.get(&Enum.reverse(&1.entries))
  catch
    :exit, _ -> []
  end

  @doc "Append an entry (concurrency-safe)."
  @spec record(t(), map) :: :ok
  def record(%__MODULE__{agent: agent}, entry) do
    Agent.update(agent, &%{&1 | entries: [entry | &1.entries]})
  catch
    :exit, _ -> :ok
  end

  @doc "True once `disable/1` ran (or the scope was stopped)."
  @spec disabled?(t()) :: boolean
  def disabled?(%__MODULE__{agent: agent}) do
    Agent.get(agent, & &1.disabled)
  catch
    :exit, _ -> true
  end

  @doc "Later fetches compute and record nothing."
  @spec disable(t()) :: :ok
  def disable(%__MODULE__{agent: agent}) do
    Agent.update(agent, &%{&1 | disabled: true})
  catch
    :exit, _ -> :ok
  end

  @doc "The callback context for a configured target (`state` from the `{module, state}` form)."
  @spec ctx(t(), term) :: map
  def ctx(%__MODULE__{request_id: id}, state \\ nil),
    do: %{request_id: id, now: DateTime.utc_now(), state: state}

  @doc """
  Call `fun` on a configured target (a module or `{module, state}`) with
  `args` and the context appended. `nil` target returns `:not_wired`.
  """
  @spec call(term, atom, [term], t()) :: term
  def call(nil, _fun, _args, _scope), do: :not_wired

  def call({mod, state}, fun, args, scope) when is_atom(mod),
    do: apply(mod, fun, args ++ [ctx(scope, state)])

  def call(mod, fun, args, scope) when is_atom(mod),
    do: apply(mod, fun, args ++ [ctx(scope, nil)])

  @doc "True when the target exports `fun/arity` (arity counts the context)."
  @spec exports?(term, atom, non_neg_integer) :: boolean
  def exports?(nil, _fun, _arity), do: false
  def exports?({mod, _state}, fun, arity), do: exports?(mod, fun, arity)

  def exports?(mod, fun, arity) when is_atom(mod) do
    Code.ensure_loaded?(mod) and function_exported?(mod, fun, arity)
  end

  defp request_id(%Plug.Conn{assigns: %{api_core_request: %{id: id}}}) when is_binary(id), do: id

  defp request_id(_conn) do
    case NoizuApiCore.Context.get() do
      %{request_id: id} when is_binary(id) -> id
      _ -> "unknown"
    end
  end

  defp policy(%Config{policy: nil}, _fun, _conn, _ctx, default), do: default

  defp policy(%Config{policy: target}, fun, conn, ctx, _default) do
    {mod, state} = if is_tuple(target), do: target, else: {target, nil}
    apply(mod, fun, [conn, Map.put(ctx, :state, state)]) == true
  end
end
