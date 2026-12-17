defmodule NoizuApiCore.Cache.MemoryStore do
  @moduledoc """
  In-process store for tests, demos and single-process apps (contract 0.4
  section 8). It is not Fragmented Keys. Implements `Store`, `Invalidator`
  and `Versioned`.

  Agent-backed. Use it as `{NoizuApiCore.Cache.MemoryStore, pid_or_name}`, or
  as the bare module when started with `name: NoizuApiCore.Cache.MemoryStore`.

  Tag versions start at 1 and `invalidate/2` adds 1. The key is the fragment
  name, `|`, then the sorted unique `entity:id@v<version>` joined with `,`.
  Expired entries are misses.
  """

  @behaviour NoizuApiCore.Cache.Store
  @behaviour NoizuApiCore.Cache.Invalidator
  @behaviour NoizuApiCore.Cache.Versioned

  alias NoizuApiCore.Cache.{Fragment, Tag}

  @doc "Start the store. opts: `:name`, `:now` (a zero-arity fun returning a `DateTime`)."
  @spec start_link(keyword) :: Agent.on_start()
  def start_link(opts \\ []) do
    now = Keyword.get(opts, :now, &DateTime.utc_now/0)
    agent_opts = Keyword.take(opts, [:name])
    Agent.start_link(fn -> %{versions: %{}, entries: %{}, now: now} end, agent_opts)
  end

  @doc false
  def child_spec(opts) do
    %{id: Keyword.get(opts, :name, __MODULE__), start: {__MODULE__, :start_link, [opts]}}
  end

  @impl NoizuApiCore.Cache.Store
  def get(%Fragment{} = fragment, ctx) do
    Agent.get_and_update(server(ctx), fn state ->
      now = state.now.()
      {key, vtags} = key(state, fragment)

      case state.entries[key] do
        nil ->
          {:miss, state}

        stored ->
          if expired?(stored, now) do
            {:miss, %{state | entries: Map.delete(state.entries, key)}}
          else
            {{:hit, stored.value, entry("hit", fragment, vtags, stored)}, state}
          end
      end
    end)
  end

  @impl NoizuApiCore.Cache.Store
  def put(%Fragment{} = fragment, value, ctx) when is_binary(value) do
    {:ok,
     Agent.get_and_update(server(ctx), fn state ->
       now = state.now.()
       {key, vtags} = key(state, fragment)

       stored = %{
         value: value,
         stored_at: now,
         expires_at: if(fragment.ttl > 0, do: DateTime.add(now, fragment.ttl, :second)),
         origin_request_id: Map.get(ctx, :request_id)
       }

       {entry("miss", fragment, vtags, stored),
        %{state | entries: Map.put(state.entries, key, stored)}}
     end)}
  end

  @impl NoizuApiCore.Cache.Invalidator
  def invalidate(tags, ctx) do
    keys = tags |> Enum.map(&(&1 |> Tag.cast() |> Tag.key())) |> Enum.uniq()

    Agent.update(server(ctx), fn state ->
      versions =
        Enum.reduce(keys, state.versions, fn k, acc -> Map.update(acc, k, 2, &(&1 + 1)) end)

      %{state | versions: versions}
    end)
  end

  @impl NoizuApiCore.Cache.Versioned
  def versions(%Fragment{} = fragment, ctx) do
    {:ok, Agent.get(server(ctx), fn state -> state |> key(fragment) |> elem(1) end)}
  end

  # -- internals -------------------------------------------------------------

  defp server(ctx), do: Map.get(ctx, :state) || __MODULE__

  defp key(state, %Fragment{name: name, tags: tags}) do
    vtags =
      tags
      |> Enum.map(&(&1 |> Tag.cast() |> Tag.key()))
      |> Enum.uniq()
      |> Enum.sort()
      |> Enum.map(&"#{&1}@v#{Map.get(state.versions, &1, 1)}")

    {name <> "|" <> Enum.join(vtags, ","), vtags}
  end

  defp entry(status, %Fragment{ttl: ttl, tags: tags}, vtags, stored) do
    %{
      status: status,
      layer: "memory",
      stored_at: iso(stored.stored_at),
      expires_at: stored.expires_at && iso(stored.expires_at),
      ttl_s: if(ttl > 0, do: ttl),
      invalidation: if(ttl > 0, do: ["ttl"], else: []) ++ if(tags != [], do: ["vtag"], else: []),
      origin_request_id: stored.origin_request_id,
      vtags: vtags
    }
  end

  defp iso(%DateTime{} = dt), do: dt |> DateTime.truncate(:second) |> DateTime.to_iso8601()

  defp expired?(%{expires_at: %DateTime{} = exp}, now), do: DateTime.compare(now, exp) != :lt
  defp expired?(_stored, _now), do: false
end
